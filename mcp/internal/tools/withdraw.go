package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Taking back a link (api-v1 v1.148, docs/spec-withdraw-requests.md): one tool
// for every kind of request that a person answers behind a one-time link.

// takeBackHint ends every answer that carries such a link.
const takeBackHint = " If the link was a mistake or is no longer needed, take it back with withdraw_request."

// withdrawnText is what a reading tool says about a withdrawn request. Another
// AI app of the person may have taken it back, so it does not say who did.
const withdrawnText = " An AI agent of this person took the link back before it was answered. The person did not refuse it."

const withdrawRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "pattern": "^[A-Za-z0-9_-]{43}$", "description": "The request_id that came with the link. It is also the last part of the link."}
  }
}`

// withdrawReaders is the tool that reads each type of request.
var withdrawReaders = map[string]string{
	"value":         "get_env_value_request",
	"file":          "get_file_request",
	"connect":       "get_registry_connect_request",
	"copy":          "get_env_copy_request",
	"database":      "get_database_request",
	"restore":       "get_database_request",
	"move":          "get_database_request",
	"volume_copy":   "get_volume_copy_request",
	"setup":         "get_setup_request",
	"removal":       "get_removal_request",
	"host_approval": "get_host_approval_request",
	"unlock":        "get_unlock_request",
	"sql_access":    "get_sql_request",
	"sql_change":    "get_sql_request",
	"host_session":  "get_host_session",
	"host_command":  "get_host_command",
}

func registerWithdrawRequest(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "withdraw_request",
		Title: "Take back a link",
		Description: "Take back, cancel or invalidate a link you gave the person, when it was a mistake or is no longer needed: any link that came with a request_id, for a value, a file, a registry login, a copy, a setup, a database, a volume, a removal, new hosts, an unlock, SQL, a host session or a host command. " +
			"It works at once and needs no confirm: nobody can answer the link any more, and its page says that the agent took it back. " +
			"It never undoes or stops what the person already approved, filled in or connected; that is refused with conflict. " +
			"Returns type and state: withdrawn, or declined or expired when the link was already closed. To ask again, make a new link with the same tool as before. " +
			"Only links made for this person can be taken back. Changes stored API data. Does not contact any host.",
		Annotations: mutatingAnnotations(false),
		InputSchema: json.RawMessage(withdrawRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return withdrawRequest(ctx, api, raw)
	})
}

func withdrawRequest(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if !confirmationIDPattern.MatchString(in.RequestID) {
		return badRequest(errors.New("request_id must be the 43-character id that came with the link; it is also the last part of the link"))
	}
	var body struct {
		Type  string `json:"type"`
		State string `json:"state"`
	}
	_, payload, fail, refused := callStatusErr(ctx, api, http.MethodPost, idPath("v1", "requests", in.RequestID, "withdraw"), nil, nil)
	if fail != nil {
		// An answered request says of which type it is.
		if refused != nil && refused.Code == "conflict" && json.Unmarshal(refused.Payload, &body) == nil && withdrawReaders[body.Type] != "" {
			return toolError("conflict", "the person already answered this request, so there is nothing to take back. Read what came of it with "+withdrawReaders[body.Type])
		}
		return fail
	}
	if json.Unmarshal(payload, &body) != nil || withdrawReaders[body.Type] == "" {
		return toolError("error", errStatusShape.Error())
	}
	var text string
	switch body.State {
	case "withdrawn":
		text = "The link is taken back. Nobody can answer it any more, and its page says so. Tell the person they can ignore it."
	case "declined":
		text = "The person had already declined this link, so it is closed."
	case "expired":
		text = "This link had already expired, or a newer one replaced it, so it is closed."
	default:
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(body)
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(out, text)
}
