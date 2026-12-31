package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Removal requests (api-v1 v1.101, docs/spec-removal-requests.md). The agent
// names hosts that are gone for good; the person who asked approves the
// removal on one console page. These tools never revoke or remove a host: the
// API refuses delegated sessions on the routes that do.

const maxRemovalHosts = 20

// removalRule starts the request_removal description and its result text.
const removalRule = "This tool removes nothing on its own: only the person can approve a removal, in the console."

const requestRemovalSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["org_id", "host_ids"],
  "properties": {
    "org_id": {"type": "string", "format": "uuid", "description": "The org that owns the hosts (list_orgs)."},
    "host_ids": {"type": "array", "minItems": 1, "maxItems": 20, "uniqueItems": true, "items": {"type": "string", "format": "uuid"}, "description": "The hosts to propose, 1 to 20 (list_hosts with org_id)."},
    "reason": {"type": "string", "maxLength": 200, "description": "Shown to the person as plain text, for example why these hosts are gone."}
  }
}`

const getRemovalRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "pattern": "^[A-Za-z0-9_-]{43}$", "description": "The request_id request_removal returned."}
  }
}`

func registerRemovalRequests(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_removal",
		Title: "Ask to remove hosts",
		Description: removalRule + " Propose, in one link, to remove hosts that are gone for good, for example deleted test machines: a removal revokes the host's credential and takes it off the lists. " +
			"Only hosts that are offline and hold no database with backups can be proposed; a host that is online, was connected in the last two minutes or has such a database is refused by name, and then no request is made. " +
			"A host that is only asleep or switched off looks the same as a dead one, so propose only hosts the person has said are gone. " +
			"Deploybot makes a link valid for 24 hours that only the person who asked can open; they see every host with what it was last used for, can untick any, and tap once. " +
			"The result has the link alone on its first line, then request_id, expires_at and items (each host's state: proposed, or already when it is already removed). " +
			"When every host is already removed no request is made and there is no link. Show the link to the person. " +
			"Needs owner or admin of the org. Asking again in the same org replaces your earlier link. " +
			"The reason is shown to the person as plain text. Check the outcome with get_removal_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestRemovalSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestRemoval(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_removal_request",
		Title: "Get a removal request",
		Description: "Read a removal request you made with request_removal: state (pending, approved, declined, withdrawn or expired) and items, each host's name and state: " +
			"proposed, already (it was removed before), done (removed), skipped (the person unticked it) or refused (with error_code and message; it is still there). " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getRemovalRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return getRemovalRequest(ctx, api, raw)
	})
}

func requestRemoval(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		OrgID   string   `json:"org_id"`
		HostIDs []string `json:"host_ids"`
		Reason  *string  `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireUUID("org_id", in.OrgID); err != nil {
		return badRequest(err)
	}
	if n := len(in.HostIDs); n < 1 || n > maxRemovalHosts {
		return badRequest(fmt.Errorf("host_ids takes 1 to %d hosts", maxRemovalHosts))
	}
	items := make([]map[string]any, 0, len(in.HostIDs))
	for _, id := range in.HostIDs {
		if err := requireUUID("host_ids", id); err != nil {
			return badRequest(err)
		}
		items = append(items, map[string]any{"kind": "host", "id": id})
	}
	send := map[string]any{"items": items}
	if in.Reason != nil {
		if !reasonOK(*in.Reason) {
			return badRequest(errors.New("reason must be at most 200 characters of plain text"))
		}
		send["reason"] = *in.Reason
	}
	payload, fail := post(ctx, api, idPath("v1", "orgs", in.OrgID, "removal-requests"), send)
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
	shown, ok := projectRemovalItems(body.Items)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	if body.RequestID == nil {
		out, err := json.Marshal(map[string]any{"request_id": nil, "url": nil, "expires_at": nil, "items": shown})
		if err != nil {
			return toolError("error", "internal error")
		}
		return present(out, "Nothing to remove: every host is already removed ("+removalList(shown)+"). No link was made.")
	}
	id := *body.RequestID
	if !confirmationIDPattern.MatchString(id) || body.URL == nil || !pageURLOK(*body.URL, "/remove/", id) || body.ExpiresAt == nil {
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
	b.WriteString(removalRule)
	fmt.Fprintf(&b, " Removal request %s is pending until %s. Hosts: %s.", id, summaryField(*body.ExpiresAt), removalList(shown))
	b.WriteString(" Show the person this link and ask them to open it in their browser, signed in to Deploybot as themselves, check the hosts and approve.")
	b.WriteString("\nCheck the outcome with get_removal_request." + takeBackHint)
	return present(out, b.String())
}

// removalItemStates is the closed set of item states the API sends.
var removalItemStates = map[string]bool{"proposed": true, "already": true, "done": true, "skipped": true, "refused": true}

// projectRemovalItems allowlists the items: id, name, state and refusal.
func projectRemovalItems(raw json.RawMessage) ([]map[string]any, bool) {
	var items []struct {
		Kind      string  `json:"kind"`
		ID        string  `json:"id"`
		Name      string  `json:"name"`
		State     string  `json:"state"`
		ErrorCode *string `json:"error_code"`
		Message   *string `json:"message"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return nil, false
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if it.Kind != "host" || !uuidPattern.MatchString(it.ID) || !removalItemStates[it.State] {
			return nil, false
		}
		row := map[string]any{"kind": it.Kind, "id": it.ID, "name": publicString(it.Name), "state": it.State}
		if it.ErrorCode != nil {
			row["error_code"] = publicString(*it.ErrorCode)
		}
		if it.Message != nil {
			row["message"] = publicString(*it.Message)
		}
		out = append(out, row)
	}
	return out, true
}

// removalList is "deploybot-alma proposed, old-vps already".
func removalList(items []map[string]any) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s %s", summaryField(it["name"].(string)), it["state"]))
	}
	return strings.Join(parts, ", ")
}

func getRemovalRequest(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if !confirmationIDPattern.MatchString(in.RequestID) {
		return badRequest(errors.New("request_id must be the 43-character id from request_removal"))
	}
	payload, fail := get(ctx, api, idPath("v1", "removal-requests", in.RequestID), nil)
	if fail != nil {
		return fail
	}
	var body struct {
		State     string          `json:"state"`
		OrgID     string          `json:"org_id"`
		CreatedAt string          `json:"created_at"`
		ExpiresAt string          `json:"expires_at"`
		DoneAt    *string         `json:"done_at"`
		Items     json.RawMessage `json:"items"`
	}
	// The states are those of a setup request.
	if json.Unmarshal(payload, &body) != nil || !setupStates[body.State] || !uuidPattern.MatchString(body.OrgID) {
		return toolError("error", errStatusShape.Error())
	}
	items, ok := projectRemovalItems(body.Items)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	var done any
	if body.DoneAt != nil {
		done = publicString(*body.DoneAt)
	}
	out, err := json.Marshal(map[string]any{
		"state": body.State, "org_id": body.OrgID, "created_at": publicString(body.CreatedAt),
		"expires_at": publicString(body.ExpiresAt), "done_at": done, "items": items,
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Removal request: %s. Hosts: %s.", body.State, removalList(items))
	for _, it := range items {
		if message, ok := it["message"].(string); ok && it["state"] == "refused" {
			fmt.Fprintf(&b, " Not removed: %s.", clampField(message, 200))
		}
	}
	switch body.State {
	case "pending":
		b.WriteString(" The person has not answered yet.")
	case "withdrawn":
		b.WriteString(withdrawnText)
	case "expired":
		b.WriteString(" Ask again with request_removal if it is still needed.")
	}
	return present(out, b.String())
}
