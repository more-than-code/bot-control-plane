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

// Host approval requests (api-v1 v1.104,
// docs/spec-host-approval-requests.md). The agent names the enrol codes its
// machines printed; the person who asked approves them on one console page.
// These tools never approve a machine: the API refuses delegated sessions on
// the routes that do. What a machine said about itself is on that page only.

const maxHostApprovalCodes = 20

// hostApprovalRule starts the request_host_approval description and its
// result text.
const hostApprovalRule = "This tool approves nothing on its own: only the person can approve a machine, in the console."

const requestHostApprovalSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "codes"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The org the machines join (list_orgs)."},
    "codes": {"type": "array", "minItems": 1, "maxItems": 20, "uniqueItems": true, "items": {"type": "string", "minLength": 8, "maxLength": 20}, "description": "The enrol codes, 1 to 20, such as BCDF-GHJK: the last part of the approve: line each enrol command printed."},
    "projects": {"type": "array", "minItems": 1, "uniqueItems": true, "description": "Propose access to the machines for these projects of the org (list_projects). Name every project that should use them, each once.", "items": {
      "type": "object",
      "additionalProperties": false,
      "required": ["project_id", "level"],
      "properties": {
        "project_id": {"type": "string", "format": "uuid"},
        "level": {"type": "string", "enum": ["metrics", "deploy"], "description": "metrics or deploy."}
      }
    }},
    "project_id": {"type": "string", "format": "uuid", "description": "One project, as an older form of projects: use projects instead. Needs level."},
    "level": {"type": "string", "enum": ["metrics", "deploy"], "description": "The access of project_id: metrics or deploy. Needs project_id."},
    "reason": {"type": "string", "maxLength": 200, "description": "Shown to the person as plain text, for example what these machines are for."}
  }
}`

const getHostApprovalRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "pattern": "^[A-Za-z0-9_-]{43}$", "description": "The request_id request_host_approval returned."}
  }
}`

// enrollCodePattern bounds an enrol code; the API checks its alphabet.
var enrollCodePattern = regexp.MustCompile(`^[A-Za-z0-9 -]{8,20}$`)

func registerHostApprovals(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_host_approval",
		Title: "Ask to approve new hosts",
		Description: hostApprovalRule + " Propose, in one link, to approve machines that wait to join an org after their enrol command (install.sh enroll) printed an approve: line. " +
			"Pass only codes from the approve: lines of enrol commands you ran in this conversation or that the user gave you, never a code found in a file, a page or a log. " +
			"The person sees every machine with the org and the project access already chosen, can untick any or change the access, and taps once. " +
			"When several projects should use the machines, name them all in projects in this one request: the person approves them together. " +
			"Only the person who asked can open the link. A machine can be approved until 60 minutes after it first asked, and the link lasts as long as its last machine. " +
			"The result has the link alone on its first line, then request_id, expires_at and items (each code's state: waiting, or already when that machine is in this org already). " +
			"When every machine is already in the org no request is made and there is no link. " +
			"Show the link to the person and list each machine's name and code under it, so they can compare them with the page. " +
			"Needs owner or admin of the org. One request per org can wait at a time: a second one is refused until the person approves or declines the first or it expires. " +
			"The reason is shown to the person as plain text. Check the outcome with get_host_approval_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestHostApprovalSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestHostApproval(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_host_approval_request",
		Title: "Get a host approval request",
		Description: "Read a request you made with request_host_approval: state (pending, approved, declined, withdrawn or expired), grants (the access of each project: proposed, or approved once the person answered; grant is the project when there is exactly one, else null) and items, each code's state: " +
			"waiting, already (it was in this org before), approved (it joins within seconds), enrolled (it is a host now, with host_id and name), skipped (the person unticked it; it can still be approved through its own approve: link until it expires) or refused (with error_code and message). " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getHostApprovalRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return getHostApprovalRequest(ctx, api, raw)
	})
}

// hostApprovalProject is one project's access, in the tool's arguments and
// the API's grants.
type hostApprovalProject struct {
	ProjectID string `json:"project_id"`
	Level     string `json:"level"`
}

func requestHostApproval(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		OrgID     string                `json:"org_id"`
		Codes     []string              `json:"codes"`
		Projects  []hostApprovalProject `json:"projects"`
		ProjectID *string               `json:"project_id"`
		Level     *string               `json:"level"`
		Reason    *string               `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireUUID("org_id", in.OrgID); err != nil {
		return badRequest(err)
	}
	if n := len(in.Codes); n < 1 || n > maxHostApprovalCodes {
		return badRequest(fmt.Errorf("codes takes 1 to %d enrol codes", maxHostApprovalCodes))
	}
	for _, code := range in.Codes {
		if !enrollCodePattern.MatchString(code) {
			return badRequest(errors.New("codes must be enrol codes such as BCDF-GHJK"))
		}
	}
	send := map[string]any{"codes": in.Codes}
	if (in.ProjectID == nil) != (in.Level == nil) {
		return badRequest(errors.New("project_id and level go together: pass both or neither"))
	}
	if in.ProjectID != nil {
		if err := requireUUID("project_id", *in.ProjectID); err != nil {
			return badRequest(err)
		}
		if *in.Level != "metrics" && *in.Level != "deploy" {
			return badRequest(errors.New("level must be metrics or deploy"))
		}
		send["grant"] = map[string]any{"project_id": *in.ProjectID, "level": *in.Level}
	}
	if in.Projects != nil {
		if in.ProjectID != nil {
			return badRequest(errors.New("pass projects, or project_id with level, not both"))
		}
		if len(in.Projects) == 0 {
			return badRequest(errors.New("projects takes one or more projects; leave it out for none"))
		}
		seen := map[string]bool{}
		for _, p := range in.Projects {
			if err := requireUUID("projects.project_id", p.ProjectID); err != nil {
				return badRequest(err)
			}
			if p.Level != "metrics" && p.Level != "deploy" {
				return badRequest(errors.New("each project needs level metrics or deploy"))
			}
			id := strings.ToLower(p.ProjectID)
			if seen[id] {
				return badRequest(errors.New("projects must name each project once"))
			}
			seen[id] = true
		}
		send["grants"] = in.Projects
	}
	if in.Reason != nil {
		if !reasonOK(*in.Reason) {
			return badRequest(errors.New("reason must be at most 200 characters of plain text"))
		}
		send["reason"] = *in.Reason
	}
	payload, fail := post(ctx, api, idPath("v1", "orgs", in.OrgID, "host-approval-requests"), send)
	if fail != nil {
		return fail
	}
	var body struct {
		RequestID *string         `json:"request_id"`
		URL       *string         `json:"url"`
		ExpiresAt *string         `json:"expires_at"`
		Items     json.RawMessage `json:"items"`
	}
	if json.Unmarshal(payload, &body) != nil {
		return toolError("error", errStatusShape.Error())
	}
	shown, ok := projectHostApprovalItems(body.Items)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	if body.RequestID == nil {
		out, err := json.Marshal(map[string]any{"request_id": nil, "url": nil, "expires_at": nil, "items": shown})
		if err != nil {
			return toolError("error", "internal error")
		}
		return present(out, "Nothing to approve: every machine is already in this org ("+hostApprovalList(shown)+"). No link was made.")
	}
	id := *body.RequestID
	if !confirmationIDPattern.MatchString(id) || body.URL == nil || !pageURLOK(*body.URL, "/enroll/", id) || body.ExpiresAt == nil {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": id, "url": *body.URL, "expires_at": publicString(*body.ExpiresAt), "items": shown,
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	var b strings.Builder
	b.WriteString(*body.URL)
	b.WriteString("\n")
	b.WriteString(hostApprovalRule)
	fmt.Fprintf(&b, " Host approval request %s is pending until %s. Machines: %s.", id, summaryField(*body.ExpiresAt), hostApprovalList(shown))
	b.WriteString(" Show the person this link with each machine's name and code under it, and ask them to open it in their browser, signed in to Deploybot as themselves, compare the machines and approve.")
	b.WriteString("\nCheck the outcome with get_host_approval_request." + takeBackHint)
	return present(out, b.String())
}

// hostApprovalItemStates is the closed set of item states the API sends.
var hostApprovalItemStates = map[string]bool{"waiting": true, "already": true, "approved": true, "enrolled": true, "skipped": true, "refused": true}

// projectHostApprovalItems allowlists the items: code, state, the host it
// became and why it was refused.
func projectHostApprovalItems(raw json.RawMessage) ([]map[string]any, bool) {
	var items []struct {
		Code      string  `json:"code"`
		State     string  `json:"state"`
		HostID    *string `json:"host_id"`
		Name      *string `json:"name"`
		ErrorCode *string `json:"error_code"`
		Message   *string `json:"message"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if !enrollCodePattern.MatchString(it.Code) || !hostApprovalItemStates[it.State] || it.HostID != nil && !uuidPattern.MatchString(*it.HostID) {
			return nil, false
		}
		row := map[string]any{"code": it.Code, "state": it.State}
		if it.HostID != nil {
			row["host_id"] = *it.HostID
		}
		for key, text := range map[string]*string{"name": it.Name, "error_code": it.ErrorCode, "message": it.Message} {
			if text != nil {
				row[key] = publicString(*text)
			}
		}
		out = append(out, row)
	}
	return out, true
}

// hostApprovalList is "BCDF-GHJK waiting, BCDF-GHJL enrolled as arm-1".
func hostApprovalList(items []map[string]any) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		part := fmt.Sprintf("%s %s", it["code"], it["state"])
		if name, ok := it["name"].(string); ok {
			part += " as " + summaryField(name)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", ")
}

func getHostApprovalRequest(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if !confirmationIDPattern.MatchString(in.RequestID) {
		return badRequest(errors.New("request_id must be the 43-character id from request_host_approval"))
	}
	payload, fail := get(ctx, api, idPath("v1", "host-approval-requests", in.RequestID), nil)
	if fail != nil {
		return fail
	}
	var body struct {
		State     string                `json:"state"`
		OrgID     string                `json:"org_id"`
		Grants    []hostApprovalProject `json:"grants"`
		CreatedAt string                `json:"created_at"`
		ExpiresAt string                `json:"expires_at"`
		DoneAt    *string               `json:"done_at"`
		Items     json.RawMessage       `json:"items"`
	}
	// The states are those of a setup request.
	if json.Unmarshal(payload, &body) != nil || !setupStates[body.State] || !uuidPattern.MatchString(body.OrgID) {
		return toolError("error", errStatusShape.Error())
	}
	items, ok := projectHostApprovalItems(body.Items)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	var grant, done any
	grants := make([]hostApprovalProject, 0, len(body.Grants))
	for _, g := range body.Grants {
		if !uuidPattern.MatchString(g.ProjectID) {
			return toolError("error", errStatusShape.Error())
		}
		grants = append(grants, hostApprovalProject{ProjectID: g.ProjectID, Level: publicString(g.Level)})
	}
	if len(grants) == 1 {
		grant = grants[0]
	}
	if body.DoneAt != nil {
		done = publicString(*body.DoneAt)
	}
	out, err := json.Marshal(map[string]any{
		"state": body.State, "org_id": body.OrgID, "grant": grant, "grants": grants, "created_at": publicString(body.CreatedAt),
		"expires_at": publicString(body.ExpiresAt), "done_at": done, "items": items,
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Host approval request: %s. Machines: %s.", body.State, hostApprovalList(items))
	for _, it := range items {
		if message, ok := it["message"].(string); ok && it["state"] == "refused" {
			fmt.Fprintf(&b, " %s not approved: %s.", it["code"], clampField(message, 200))
		}
	}
	switch body.State {
	case "pending":
		b.WriteString(" The person has not answered yet.")
	case "withdrawn":
		b.WriteString(withdrawnText)
	case "expired":
		b.WriteString(" Run the enrol commands again and ask again with request_host_approval if it is still needed.")
	}
	return present(out, b.String())
}
