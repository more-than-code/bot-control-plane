package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Unlock requests (api-v1 v1.103, docs/spec-protected-projects.md): a
// protected project refuses an agent's changes with project_protected until
// the person approves an unlock for its connection. No tool turns protection
// on or off, approves an unlock or ends one.

const unlockRule = "This tool changes nothing on its own: only the person can approve the unlock, in the console, with their passkey."

const requestUnlockSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "reason"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid", "description": "The protected project (list_projects)."},
    "reason": {"type": "string", "minLength": 1, "maxLength": 200, "description": "What you will change and why, for example Release v0.2.64. Shown to the person as plain text."}
  }
}`

const getUnlockRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "pattern": "^[A-Za-z0-9_-]{43}$", "description": "The request_id request_unlock returned."}
  }
}`

func registerUnlockRequests(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_unlock",
		Title: "Ask to unlock a protected project",
		Description: unlockRule + " Ask to change a protected project (protected in list_projects). " +
			"On such a project, and on a host it deploys to, every tool that changes something is refused with project_protected until the person approves; reading works as usual, and so do the tools that only make a link for the person. " +
			"Ask once for the whole piece of work, not per change: an approved unlock lets this connection change that one project for 30 minutes, with the permissions it already has, and cannot be extended. " +
			"Ask only when the person wants the change now. The link is valid for one hour and only the person who asked can open it. " +
			"The result has the link alone on its first line, then request_id, code and expires_at. Post the link and the code together: the person approves only when the page shows the same code. " +
			"Needs a role that may change the project. Check the outcome with get_unlock_request, then repeat the refused call. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestUnlockSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestUnlock(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_unlock_request",
		Title: "Get an unlock request",
		Description: "Read an unlock request you made with request_unlock: state (pending, approved, declined, withdrawn, expired, or ended when the unlock is over) and, once approved, until: the time the unlock ends. " +
			"The person can end it earlier. Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getUnlockRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return getUnlockRequest(ctx, api, raw)
	})
}

var (
	unlockStates      = map[string]bool{"pending": true, "approved": true, "declined": true, "withdrawn": true, "expired": true, "ended": true}
	unlockCodePattern = regexp.MustCompile(`^[A-Z0-9-]{4,12}$`)
)

func requestUnlock(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		ProjectID string `json:"project_id"`
		Reason    string `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireUUID("project_id", in.ProjectID); err != nil {
		return badRequest(err)
	}
	if strings.TrimSpace(in.Reason) == "" || !reasonOK(in.Reason) {
		return badRequest(errors.New("reason must be 1 to 200 characters of plain text"))
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "unlock-requests"), map[string]any{"reason": in.Reason})
	if fail != nil {
		return fail
	}
	var body struct {
		RequestID string `json:"request_id"`
		URL       string `json:"url"`
		Code      string `json:"code"`
		ExpiresAt string `json:"expires_at"`
	}
	if json.Unmarshal(payload, &body) != nil || !confirmationIDPattern.MatchString(body.RequestID) ||
		!pageURLOK(body.URL, "/unlock/", body.RequestID) || !unlockCodePattern.MatchString(body.Code) || body.ExpiresAt == "" {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": body.RequestID, "url": body.URL, "code": body.Code, "expires_at": publicString(body.ExpiresAt),
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(out, fmt.Sprintf("%s\nCode: %s\n%s Unlock request %s is pending until %s. "+
		"Post the link and the code together and ask the person to open the link, signed in to Deploybot as themselves, and to approve only when the page shows the same code.\n"+
		"Check the outcome with get_unlock_request."+takeBackHint, body.URL, body.Code, unlockRule, body.RequestID, summaryField(body.ExpiresAt)))
}

func getUnlockRequest(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if !confirmationIDPattern.MatchString(in.RequestID) {
		return badRequest(errors.New("request_id must be the 43-character id from request_unlock"))
	}
	payload, fail := get(ctx, api, idPath("v1", "unlock-requests", in.RequestID), nil)
	if fail != nil {
		return fail
	}
	var body struct {
		State     string  `json:"state"`
		ProjectID string  `json:"project_id"`
		CreatedAt string  `json:"created_at"`
		ExpiresAt string  `json:"expires_at"`
		Until     *string `json:"until"`
		EndedAt   *string `json:"ended_at"`
	}
	if json.Unmarshal(payload, &body) != nil || !unlockStates[body.State] || !uuidPattern.MatchString(body.ProjectID) ||
		(body.State == "approved" && body.Until == nil) {
		return toolError("error", errStatusShape.Error())
	}
	row := map[string]any{
		"state": body.State, "project_id": body.ProjectID, "created_at": publicString(body.CreatedAt),
		"expires_at": publicString(body.ExpiresAt), "until": nil, "ended_at": nil,
	}
	if body.Until != nil {
		row["until"] = publicString(*body.Until)
	}
	if body.EndedAt != nil {
		row["ended_at"] = publicString(*body.EndedAt)
	}
	out, err := json.Marshal(row)
	if err != nil {
		return toolError("error", "internal error")
	}
	text := "Unlock request: " + body.State + "."
	switch body.State {
	case "pending":
		text += " The person has not answered yet."
	case "approved":
		text += " This connection may change the project until " + summaryField(*body.Until) + "."
	case "declined":
		text += " Do not ask again unless the person wants the change."
	case "withdrawn":
		text += withdrawnText
	case "expired", "ended":
		text += " Ask again with request_unlock if the work is not finished."
	}
	return present(out, text)
}
