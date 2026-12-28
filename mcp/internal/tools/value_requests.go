package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Value requests (api-v1 v1.28, spec-env-request-value §3.4). The agent
// names a key; the person who asked enters the value on the console page.
// No value ever passes through these tools.

// valueRule starts both tool descriptions (spec §3.4).
const valueRule = "Secret values are never sent through this tool or shown to you."

// envSetPattern is the env set name rule; envKeyPattern (env_sets.go) is the key rule.
var envSetPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)

// valueRequestKind is what the agent sees of value requests (requests.go).
var valueRequestKind = requestKind{
	rule:      valueRule,
	title:     "Value request",
	page:      "/fill/",
	path:      "/v1/value-requests/",
	done:      "filled",
	doneText:  " is filled: the value is set, and you will not see it.",
	expired:   " has expired without a value.",
	thing:     "value",
	checkTool: "get_env_value_request",
}

const requestEnvValueSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "key"],
  "properties": {
    "project_id": {"type": "string", "description": "Project UUID."},
    "set": {"type": "string", "description": "Env set name. The set must exist. Give set or entry, not both."},
    "entry": {"type": "string", "description": "Catalog entry name, for a key of the entry's private secrets (secret_env KEY: {\"fill\": true}, stored as @<entry>.KEY). Give set or entry, not both."},
    "key": {"type": "string", "description": "Env key, for example STRIPE_API_KEY. New to the set, a placeholder without a value, or a secret key whose value the person replaces. A plain key with a value is changed with update_env_set."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the fill page, as plain text. At most 200 characters, no line breaks. Never put a value here."},
    "generate": {
      "type": "object",
      "additionalProperties": false,
      "description": "Optional. For a secret Deploybot can create (a webhook secret, a signing key, a session secret): the fill page opens on Generate with this kind, and the person only saves (and copies it once if another system needs the same value). {} means hex (64 hex characters). Leave it out for a value a third party issues, such as an API key.",
      "properties": {
        "kind": {"type": "string", "enum": ["hex", "base64url", "password"], "description": "hex (default), or base64url or password when the consumer asks for that."},
        "length": {"type": "integer", "minimum": 16, "maximum": 64, "description": "Only for kind password."}
      }
    }
  }
}`

const getEnvValueRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "description": "The request_id that request_env_value returned."}
  }
}`

func registerValueRequests(server *mcp.Server, api *apiclient.Client) {
	addElicitingTool(server, &mcp.Tool{
		Name:  "request_env_value",
		Title: "Request an env value",
		Description: valueRule + " Ask the signed-in person to enter one env value in the Deploybot console. " +
			"Deploybot makes a one-time link, valid for 15 minutes, that only that person can use; they type or paste the value " +
			"(or let Deploybot generate one) in their own browser, and it is stored encrypted as a secret. You get the link, never the value. " +
			"For a secret Deploybot can create (webhook secret, signing key, session secret) pass generate, so the page opens on Generate: {} is hex, or base64url or password when the consumer asks for it; leave generate out for a value a third party issues (an API key). " +
			"The result always has the link as text, alone on its first line, and the call returns at once; show it to the person. " + severalLinks + " " +
			"Needs owner or admin on the project. Name an env set with set, or an entry with entry for one of its private secrets (secret_env KEY: {\"fill\": true}). " +
			"The key may be new to the set, a placeholder without a value, or a secret that already has a value: the person then replaces it (a rotation). A plain key with a value is refused; change it with update_env_set. " +
			"When the value already exists in another project of the organization, call request_env_copy instead, so the person approves a copy and pastes nothing. " +
			"Asking again for the same key replaces your earlier link, which then stops working. " +
			"Check the outcome with get_env_value_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestEnvValueSchema),
	}, func(ctx context.Context, call requestCall) *mcp.CallToolResult {
		return requestEnvValue(ctx, api, call)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_env_value_request",
		Title: "Get an env value request",
		Description: valueRule + " Read the state of a value request you made with request_env_value: pending, filled, declined or expired. " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getEnvValueRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if !confirmationIDPattern.MatchString(in.RequestID) {
			return badRequest(errors.New("request_id must be the 43-character id from request_env_value"))
		}
		payload, fail := get(ctx, api, valueRequestKind.readPath(in.RequestID), nil)
		if fail != nil {
			return fail
		}
		view, err := projectValueRequest(payload)
		if err != nil {
			return toolError("error", errStatusShape.Error())
		}
		return present(view.raw, view.summary())
	})
}

type requestEnvValueArgs struct {
	ProjectID string  `json:"project_id"`
	Set       string  `json:"set"`
	Entry     string  `json:"entry"`
	Key       string  `json:"key"`
	Reason    *string `json:"reason"`
	// Generate asks the fill page to open on Generate (api-v1 v1.78).
	Generate *generateArg `json:"generate"`
}

type generateArg struct {
	Kind   string `json:"kind,omitempty"`
	Length *int   `json:"length,omitempty"`
}

func (a requestEnvValueArgs) validate() error {
	if err := requireUUID("project_id", a.ProjectID); err != nil {
		return err
	}
	if (a.Set == "") == (a.Entry == "") {
		return errors.New("give set or entry, not both")
	}
	if a.Entry != "" {
		if err := requireEntryName(a.Entry); err != nil {
			return err
		}
	} else if !envSetPattern.MatchString(a.Set) {
		return errors.New("set must be an env set name (lowercase letters, digits and dashes)")
	}
	if !envKeyPattern.MatchString(a.Key) {
		return errors.New("key must be an env key (A-Z, 0-9 and _, not starting with a digit)")
	}
	if a.Reason != nil && !reasonOK(*a.Reason) {
		return errors.New("reason must be at most 200 characters of plain text")
	}
	if g := a.Generate; g != nil {
		switch g.Kind {
		case "", "hex", "base64url", "password":
		default:
			return errors.New(`generate.kind must be "hex", "base64url" or "password"`)
		}
		if g.Length != nil && (g.Kind != "password" || *g.Length < 16 || *g.Length > 64) {
			return errors.New("generate.length is only for kind password, 16 to 64")
		}
	}
	return nil
}

// generateKind is the kind the fill page opens on, "" without generate.
func (a requestEnvValueArgs) generateKind() string {
	switch {
	case a.Generate == nil:
		return ""
	case a.Generate.Kind == "":
		return "hex"
	}
	return a.Generate.Kind
}

// setName is the set the request names: the given set, or the entry's
// private set "@<entry>" (api-v1 v1.33 item 6).
func (a requestEnvValueArgs) setName() string {
	if a.Entry != "" {
		return "@" + a.Entry
	}
	return a.Set
}

// subject is how the summaries name the requested key.
func (a requestEnvValueArgs) subject() string { return a.setName() + "." + a.Key }

// createPath is the v1.28 create route, or the v1.33 item 6 entry route.
func (a requestEnvValueArgs) createPath() string {
	if a.Entry != "" {
		return idPath("v1", "projects", a.ProjectID, "catalog", a.Entry, "value-requests")
	}
	return idPath("v1", "projects", a.ProjectID, "env-sets", a.Set, "value-requests")
}

func requestEnvValue(ctx context.Context, api *apiclient.Client, call requestCall) *mcp.CallToolResult {
	var in requestEnvValueArgs
	if err := decodeArgs(call.args, &in); err != nil {
		return badRequest(err)
	}
	if err := in.validate(); err != nil {
		return badRequest(err)
	}
	if call.state != "" {
		return requestEnvValueRetry(ctx, api, in, call)
	}
	body := map[string]any{"key": in.Key}
	if in.Reason != nil {
		body["reason"] = *in.Reason
	}
	if in.Generate != nil {
		body["generate"] = in.Generate
	}
	payload, fail := post(ctx, api, in.createPath(), body)
	if fail != nil {
		fixed := in.Key + " already has a value; edit it in the console"
		if in.Entry == "" {
			// The API refuses only a plain key with a value (api-v1 v1.33
			// item 3): the agent changes it itself (DD mdho).
			if kept := keepFixedMessage(fail, "conflict", fixed); kept != fail {
				return toolError("conflict", fmt.Sprintf("%s is a plain key with a value: change it with update_env_set (set %s); nothing for the person to do", in.Key, in.Set))
			}
			return fail
		}
		return keepFixedLinked(fail, "conflict", fixed, entryKeyURL(api, in.ProjectID, in.Entry, in.Key))
	}
	created, ok := valueRequestKind.parseCreated(payload)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	return withGenerateNote(valueRequestKind.result(created, in.subject(), "", elicitNotSupported), in.generateKind())
}

// withGenerateNote tells the agent what the person sees when the request
// asked for a generated value (api-v1 v1.78).
func withGenerateNote(res *mcp.CallToolResult, kind string) *mcp.CallToolResult {
	if kind == "" || res.IsError || len(res.Content) == 0 {
		return res
	}
	if text, ok := res.Content[0].(*mcp.TextContent); ok {
		text.Text += fmt.Sprintf(" The page opens on Generate (kind %s): the person only saves, and copies the value once if another system needs it.", kind)
	}
	return res
}

// requestEnvValueRetry answers the retry after the URL elicitation. It reads
// the request's state and never creates a second request; the set and key
// must match.
func requestEnvValueRetry(ctx context.Context, api *apiclient.Client, in requestEnvValueArgs, call requestCall) *mcp.CallToolResult {
	created, ok := valueRequestKind.decodeState(api, call.state)
	if !ok {
		return badRequest(errors.New("requestState is not one this tool returned"))
	}
	payload, fail := get(ctx, api, valueRequestKind.readPath(created.RequestID), nil)
	if fail != nil {
		return fail
	}
	view, err := projectValueRequest(payload)
	if err != nil {
		return toolError("error", errStatusShape.Error())
	}
	if view.set != in.setName() || view.key != in.Key {
		return badRequest(errors.New("requestState belongs to another set or key"))
	}
	created.ExpiresAt = view.expiresAt
	return valueRequestKind.result(created, in.subject(), view.state, elicitOutcome(call.responses[fillInputID]))
}

type valueRequestView struct {
	raw       json.RawMessage
	set       string
	key       string
	state     string
	expiresAt string
}

// projectValueRequest allowlists the ValueRequest object (api-v1 v1.28 item 1).
func projectValueRequest(payload json.RawMessage) (valueRequestView, error) {
	var body struct {
		RequestID string `json:"request_id"`
		ProjectID string `json:"project_id"`
		Set       string `json:"set"`
		Key       string `json:"key"`
		State     string `json:"state"`
		ExpiresAt string `json:"expires_at"`
		CreatedAt string `json:"created_at"`
	}
	if err := json.Unmarshal(payload, &body); err != nil || !valueRequestKind.stateOK(body.State) ||
		!anySetName(body.Set) || !envKeyPattern.MatchString(body.Key) || !uuidPattern.MatchString(body.ProjectID) {
		return valueRequestView{}, errStatusShape
	}
	out, err := json.Marshal(map[string]any{
		"request_id": publicString(body.RequestID),
		"project_id": body.ProjectID,
		"set":        body.Set,
		"key":        body.Key,
		"state":      body.State,
		"expires_at": publicString(body.ExpiresAt),
		"created_at": publicString(body.CreatedAt),
	})
	if err != nil {
		return valueRequestView{}, errStatusShape
	}
	return valueRequestView{raw: out, set: body.Set, key: body.Key, state: body.State, expiresAt: body.ExpiresAt}, nil
}

func (v valueRequestView) summary() string {
	switch v.state {
	case "filled":
		return fmt.Sprintf("%s.%s: filled. The value is set; you will not see it.", v.set, v.key)
	case "declined":
		return fmt.Sprintf("%s.%s: declined by the person.", v.set, v.key)
	case "expired":
		return fmt.Sprintf("%s.%s: expired without a value. Ask again with request_env_value if it is still needed.", v.set, v.key)
	default:
		return fmt.Sprintf("%s.%s: pending. The person has not entered the value yet.", v.set, v.key)
	}
}
