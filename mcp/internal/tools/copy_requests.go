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

// Copy requests (api-v1 v1.90, docs/spec-secret-copy.md). The agent names
// keys, the env set they are in and the set they should go to; the person
// who asked approves on one console page with a passkey, and the API copies
// the values inside itself. No value passes through these tools, and the API
// refuses delegated sessions on the page, approve and decline routes.

const maxCopyKeys = 16

// copyRule starts both tool descriptions.
const copyRule = "This tool copies nothing on its own and never returns a value: only the person can approve the copy, in the console."

const requestEnvCopySchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "set", "from_project_id", "from_set", "keys"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid", "description": "The project that gets the values."},
    "set": {"type": "string", "description": "The env set in that project. It must exist (create_env_set)."},
    "from_project_id": {"type": "string", "format": "uuid", "description": "The project that has the values: another project of the same organization."},
    "from_set": {"type": "string", "description": "The env set there that holds the keys (list_env_sets)."},
    "keys": {
      "type": "array",
      "minItems": 1,
      "maxItems": 16,
      "description": "The keys to copy.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["from"],
        "properties": {
          "from": {"type": "string", "description": "A key of from_set that has a value."},
          "to": {"type": "string", "description": "Its name in set, when it should differ. It must be new there, or a placeholder without a value."}
        }
      }
    },
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the approval page, as plain text. At most 200 characters, no line breaks. Never put a value here."}
  }
}`

const getEnvCopyRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "description": "The request_id that request_env_copy returned."}
  }
}`

func registerCopyRequests(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "request_env_copy",
		Title: "Request a copy of env values",
		Description: copyRule + " Ask the signed-in person to copy named env values, secrets included, from one project's env set to another project's, with one link. " +
			"Prefer it to request_env_value plus reveal_url when the value already exists in another project: nobody has to show, copy or paste it. " +
			"Deploybot makes a link valid for 24 hours that only the person who asked can open; they see both projects and every key, can untick any, confirm with a passkey and tap Approve, and Deploybot copies the values inside itself. " +
			"Both projects must be in the same organization. The person must be an owner or admin member of the source project, and owner or admin on the target. " +
			"It only adds: each target key must be new or a placeholder without a value, so a saved value is never replaced. Shared env sets only, not an entry's private ones. " +
			"The copy is a separate value: it does not follow later changes of the original. Running containers get it at their next deploy. " +
			"The result has the link alone on its first line, then request_id and expires_at; post the link to the person. " + severalLinks + " " +
			"Asking again for the same two sets replaces your earlier link. Check the outcome with get_env_copy_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestEnvCopySchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestEnvCopy(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_env_copy_request",
		Title: "Get an env copy request",
		Description: copyRule + " Read a copy request you made with request_env_copy: state (pending, approved, declined, withdrawn or expired), from and to (project_id and set), " +
			"and each key's state: proposed, copied, or skipped (the person unticked it). Names only. " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getEnvCopyRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if !confirmationIDPattern.MatchString(in.RequestID) {
			return badRequest(errors.New("request_id must be the 43-character id from request_env_copy"))
		}
		payload, fail := get(ctx, api, idPath("v1", "copy-requests", in.RequestID), nil)
		if fail != nil {
			return fail
		}
		view, err := projectCopyRequest(payload)
		if err != nil {
			return toolError("error", errStatusShape.Error())
		}
		return present(view.raw, view.summary())
	})
}

type copyKeyArg struct {
	From string  `json:"from"`
	To   *string `json:"to,omitempty"`
}

// target is the key's name in the target set.
func (k copyKeyArg) target() string {
	if k.To != nil {
		return *k.To
	}
	return k.From
}

type requestEnvCopyArgs struct {
	ProjectID     string       `json:"project_id"`
	Set           string       `json:"set"`
	FromProjectID string       `json:"from_project_id"`
	FromSet       string       `json:"from_set"`
	Keys          []copyKeyArg `json:"keys"`
	Reason        *string      `json:"reason"`
}

func (a requestEnvCopyArgs) validate() error {
	if err := requireUUID("project_id", a.ProjectID); err != nil {
		return err
	}
	if err := requireUUID("from_project_id", a.FromProjectID); err != nil {
		return err
	}
	if strings.EqualFold(a.ProjectID, a.FromProjectID) {
		return errors.New("from_project_id must be another project than project_id")
	}
	if !envSetPattern.MatchString(a.Set) || !envSetPattern.MatchString(a.FromSet) {
		return errors.New("set and from_set must be shared env set names (lowercase letters, digits and dashes)")
	}
	if len(a.Keys) == 0 || len(a.Keys) > maxCopyKeys {
		return fmt.Errorf("keys takes 1 to %d keys", maxCopyKeys)
	}
	seen := map[string]bool{}
	for _, k := range a.Keys {
		to := k.target()
		if !envKeyPattern.MatchString(k.From) || !envKeyPattern.MatchString(to) {
			return errors.New("from and to must be env keys (A-Z, 0-9 and _, not starting with a digit)")
		}
		if seen[to] {
			return fmt.Errorf("%s is named twice as a target key", to)
		}
		seen[to] = true
	}
	if a.Reason != nil && !reasonOK(*a.Reason) {
		return errors.New("reason must be at most 200 characters of plain text")
	}
	return nil
}

func requestEnvCopy(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in requestEnvCopyArgs
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := in.validate(); err != nil {
		return badRequest(err)
	}
	body := map[string]any{
		"from": map[string]any{"project_id": in.FromProjectID, "set": in.FromSet},
		"keys": in.Keys,
	}
	if in.Reason != nil {
		body["reason"] = *in.Reason
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "env-sets", in.Set, "copy-requests"), body)
	if fail != nil {
		for _, k := range in.Keys {
			fixed := k.target() + " already has a value; edit it in the console"
			if kept := keepFixedMessage(fail, "conflict", fixed); kept != fail {
				return toolError("conflict", fmt.Sprintf("%s already has a value in set %s, and a copy never replaces one: copy it under another name with to, or ask the person to delete that key first", k.target(), in.Set))
			}
		}
		return fail
	}
	var created createdRequest
	if json.Unmarshal(payload, &created) != nil || !confirmationIDPattern.MatchString(created.RequestID) || !pageURLOK(created.URL, "/copy/", created.RequestID) {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": created.RequestID, "url": created.URL, "expires_at": publicString(created.ExpiresAt),
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	names := make([]string, len(in.Keys))
	for i, k := range in.Keys {
		names[i] = copyKeyName(k.From, k.target())
	}
	return present(out, fmt.Sprintf("%s\n%s Copy request %s is pending until %s: %s from set %s to set %s. "+
		"Show the person this link and ask them to open it in their browser, signed in to Deploybot as themselves, check the keys and tap Approve; a passkey confirms it.\n"+
		"Check the outcome with get_env_copy_request."+takeBackHint,
		created.URL, copyRule, created.RequestID, summaryField(created.ExpiresAt), strings.Join(names, ", "), in.FromSet, in.Set))
}

// copyKeyName is "KEY", or "KEY as NAME" when the copy is renamed.
func copyKeyName(from, to string) string {
	if from == to {
		return from
	}
	return from + " as " + to
}

// copyStates and copyKeyStates are the closed sets the API sends.
var (
	copyStates    = map[string]bool{"pending": true, "approved": true, "declined": true, "withdrawn": true, "expired": true}
	copyKeyStates = map[string]bool{"proposed": true, "copied": true, "skipped": true}
)

type copyPlace struct {
	ProjectID string `json:"project_id"`
	Set       string `json:"set"`
}

func (p copyPlace) ok() bool {
	return uuidPattern.MatchString(p.ProjectID) && envSetPattern.MatchString(p.Set)
}

type copyKeyRow struct {
	From  string `json:"from"`
	To    string `json:"to"`
	State string `json:"state"`
}

type copyRequestView struct {
	raw      json.RawMessage
	state    string
	from, to copyPlace
	keys     []copyKeyRow
}

// projectCopyRequest allowlists the CopyRequest object.
func projectCopyRequest(payload json.RawMessage) (copyRequestView, error) {
	var body struct {
		RequestID string       `json:"request_id"`
		State     string       `json:"state"`
		From      copyPlace    `json:"from"`
		To        copyPlace    `json:"to"`
		Keys      []copyKeyRow `json:"keys"`
		CreatedAt string       `json:"created_at"`
		ExpiresAt string       `json:"expires_at"`
		DoneAt    *string      `json:"done_at"`
	}
	if json.Unmarshal(payload, &body) != nil || !copyStates[body.State] || !body.From.ok() || !body.To.ok() {
		return copyRequestView{}, errStatusShape
	}
	for _, k := range body.Keys {
		if !envKeyPattern.MatchString(k.From) || !envKeyPattern.MatchString(k.To) || !copyKeyStates[k.State] {
			return copyRequestView{}, errStatusShape
		}
	}
	var done any
	if body.DoneAt != nil {
		done = publicString(*body.DoneAt)
	}
	out, err := json.Marshal(map[string]any{
		"request_id": publicString(body.RequestID),
		"state":      body.State,
		"from":       body.From,
		"to":         body.To,
		"keys":       body.Keys,
		"created_at": publicString(body.CreatedAt),
		"expires_at": publicString(body.ExpiresAt),
		"done_at":    done,
	})
	if err != nil {
		return copyRequestView{}, errStatusShape
	}
	return copyRequestView{raw: out, state: body.State, from: body.From, to: body.To, keys: body.Keys}, nil
}

func (v copyRequestView) summary() string {
	parts := make([]string, len(v.keys))
	for i, k := range v.keys {
		parts[i] = copyKeyName(k.From, k.To) + " " + k.State
	}
	text := fmt.Sprintf("Copy request from set %s to set %s: %s. Keys: %s.", v.from.Set, v.to.Set, v.state, strings.Join(parts, ", "))
	switch v.state {
	case "approved":
		return text + " The copied keys are set; you will not see their values. Entries that use the set get them at their next deploy."
	case "declined":
		return text + " The person declined it; nothing was copied."
	case "withdrawn":
		return text + withdrawnText
	case "expired":
		return text + " Nothing was copied. Ask again with request_env_copy if it is still needed."
	default:
		return text + " The person has not approved it yet."
	}
}
