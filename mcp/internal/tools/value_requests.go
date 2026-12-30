package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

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

// plainRequestKind is a request for a value that is not a secret (api-v1
// v1.128).
var plainRequestKind = func() requestKind {
	k := valueRequestKind
	k.title = "Plain value request"
	k.doneText = " is filled: the value is saved as readable text."
	return k
}()

// generateSchema is the generate argument, of one key and of each of several.
const generateSchema = `{
      "type": "object",
      "additionalProperties": false,
      "description": "Optional. For a secret Deploybot can create (a webhook secret, a signing key, a session secret, a password for another service): the fill page opens on Generate with this kind, and the person only saves (and copies it once if another system needs the same value). {} means hex (64 hex characters). Leave it out for a value a third party issues, such as an API key.",
      "properties": {
        "kind": {"type": "string", "enum": ["hex", "base64url", "password"], "description": "hex (default), or base64url or password when the consumer asks for that."},
        "length": {"type": "integer", "minimum": 16, "maximum": 64, "description": "Only for kind password."}
      }
    }`

// severalRequestKind is a request for several values (api-v1 v1.147).
var severalRequestKind = func() requestKind {
	k := valueRequestKind
	k.title = "Request for several values"
	k.doneText = " is filled: all of them are saved, and you will not see the secret ones."
	k.expired = " has expired without values."
	return k
}()

const requestEnvValueSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id"],
  "properties": {
    "project_id": {"type": "string", "description": "Project UUID."},
    "set": {"type": "string", "description": "Env set name. The set must exist. Give set or entry, not both."},
    "entry": {"type": "string", "description": "Catalog entry name, for a key of the entry's private secrets (secret_env KEY: {\"fill\": true}, stored as @<entry>.KEY), or, with plain, for a key of the entry's own env. Give set or entry, not both."},
    "key": {"type": "string", "description": "Env key, for example STRIPE_API_KEY. Give key or values, not both. New to the set, a placeholder without a value, or a secret key whose value the person replaces. A plain key with a value is changed with update_env_set, or asked for again with plain."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the fill page, as plain text. At most 200 characters, no line breaks. Never put a value here."},
    "plain": {"type": "boolean", "description": "Optional, default false: the value is saved as a secret. true saves it as readable text that is not hidden. Use it only for a value its issuer calls public, such as an OAuth client ID. When unsure, leave it out. With set, project owners and admins can read it in the console; with entry, everyone who can open the entry can, and you can too (get_catalog_entry). A secret key, a name that looks like a secret and generate are refused."},
    "generate": ` + generateSchema + `,
    "values": {
      "type": "array",
      "minItems": 1,
      "description": "Several keys of the same set or entry on one link, instead of key, plain and generate: the person fills one page and saves once, and all are saved or none. Use it for values that belong together, such as an access key ID (plain) and its secret access key. Each key says for itself whether it is plain or generated; secret is the default. Not for keys in different sets, entries or projects.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["key"],
        "properties": {
          "key": {"type": "string", "description": "Env key, by the rules of key above. Each key once."},
          "plain": {"type": "boolean", "description": "As plain above, for this key."},
          "generate": ` + generateSchema + `
        }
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
		Description: valueRule + " For a value only the person has or a third party issues. When Deploybot can make the value itself, also a password the person will paste into another service, let it: generate here, or in create_env_set or update_env_set, and never ask the person to invent one. Ask the signed-in person to enter one env value, or several that belong together, in the Deploybot console. " +
			"Deploybot makes a one-time link, valid for 15 minutes, that only that person can use; they type or paste the value " +
			"(or let Deploybot generate one) in their own browser, and it is stored encrypted as a secret. You get the link, never the value. " +
			"For a secret Deploybot can create (webhook secret, signing key, session secret) pass generate, so the page opens on Generate: {} is hex, or base64url or password when the consumer asks for it; leave generate out for a value a third party issues (an API key). " +
			"The result always has the link as text, alone on its first line, and the call returns at once; show it to the person. " + severalLinks + " " +
			"Needs owner or admin on the project. Name an env set with set, or an entry with entry for one of its private secrets (secret_env KEY: {\"fill\": true}). " +
			"The key may be new to the set, a placeholder without a value, or a secret that already has a value: the person then replaces it (a rotation). A plain key with a value is refused; change it with update_env_set. " +
			"For a value that is not a secret and that only the person has, such as an OAuth client ID, pass plain: it is saved as readable text and the page says who can read it. " +
			"A value you already know that is not a secret needs no link: set it with update_env_set or update_catalog_entry. For values that belong together, such as an access key ID and its secret access key or a client ID and its client secret, make one call with values, the ID with plain and the secret without: the person gets one link and saves both at once. " +
			"When the value already exists in another project of the organization, call request_env_copy instead, so the person approves a copy and pastes nothing. " +
			"Asking again for the same key, alone or with others, replaces your earlier link, which then stops working. " +
			"Check the outcome with get_env_value_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestEnvValueSchema),
	}, func(ctx context.Context, call requestCall) *mcp.CallToolResult {
		return requestEnvValue(ctx, api, call)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_env_value_request",
		Title: "Get an env value request",
		Description: valueRule + " Read the state of a value request you made with request_env_value: pending, filled, declined, withdrawn or expired. " +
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
	// Plain asks for a value that is not a secret (api-v1 v1.128).
	Plain bool `json:"plain"`
	// Values asks for several keys on one link (api-v1 v1.147).
	Values []valueArg `json:"values"`
}

type valueArg struct {
	Key      string       `json:"key"`
	Generate *generateArg `json:"generate,omitempty"`
	Plain    bool         `json:"plain,omitempty"`
}

// asks are the keys the call asks for, one or several.
func (a requestEnvValueArgs) asks() []valueArg {
	if a.Values != nil {
		return a.Values
	}
	return []valueArg{{Key: a.Key, Generate: a.Generate, Plain: a.Plain}}
}

func (a requestEnvValueArgs) several() bool { return len(a.Values) > 0 }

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
	if a.Values != nil && (a.Key != "" || a.Plain || a.Generate != nil) {
		return errors.New("give values, or key with plain or generate, not both")
	}
	if len(a.asks()) == 0 {
		return errors.New("values must name at least one key")
	}
	seen := map[string]bool{}
	for _, v := range a.asks() {
		if err := v.validate(); err != nil {
			if a.Values != nil && envKeyPattern.MatchString(v.Key) {
				return fmt.Errorf("%s: %w", v.Key, err)
			}
			return err
		}
		if seen[v.Key] {
			return fmt.Errorf("%s is in values twice", v.Key)
		}
		seen[v.Key] = true
	}
	if a.Reason != nil && !reasonOK(*a.Reason) {
		return errors.New("reason must be at most 200 characters of plain text")
	}
	return nil
}

func (v valueArg) validate() error {
	if !envKeyPattern.MatchString(v.Key) {
		return errors.New("key must be an env key (A-Z, 0-9 and _, not starting with a digit)")
	}
	if v.Plain && v.Generate != nil {
		return errors.New("a generated value is secret: give plain or generate, not both")
	}
	if g := v.Generate; g != nil {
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
func (v valueArg) generateKind() string {
	switch {
	case v.Generate == nil:
		return ""
	case v.Generate.Kind == "":
		return "hex"
	}
	return v.Generate.Kind
}

// hasPlain reports whether any key of the call is plain.
func (a requestEnvValueArgs) hasPlain() bool {
	return slices.ContainsFunc(a.asks(), func(v valueArg) bool { return v.Plain })
}

// plainKeys names the plain keys of the call.
func (a requestEnvValueArgs) plainKeys() []string {
	keys := []string{}
	for _, v := range a.asks() {
		if v.Plain {
			keys = append(keys, v.Key)
		}
	}
	return keys
}

// setName is the set the request names: the given set, or the entry's
// private set "@<entry>" (api-v1 v1.33 item 6). A request for an entry with a
// plain value names no set (v1.128, v1.147).
func (a requestEnvValueArgs) setName() string {
	if a.hasPlain() && a.Entry != "" {
		return ""
	}
	if a.Entry != "" {
		return "@" + a.Entry
	}
	return a.Set
}

// subject is how the summaries name the requested key.
func (a requestEnvValueArgs) subject() string {
	if !a.several() {
		return valueSubject(a.setName(), a.Entry, a.Key)
	}
	keys := []string{}
	for _, v := range a.Values {
		keys = append(keys, v.Key)
	}
	return severalSubject(a.Set, a.Entry, keys)
}

// severalSubject names the keys of a request for several values.
func severalSubject(set, entry string, keys []string) string {
	if entry != "" {
		return strings.Join(keys, ", ") + " of entry " + entry
	}
	return strings.Join(keys, ", ") + " in env set " + set
}

func valueSubject(set, entry, key string) string {
	if set == "" {
		return key + " in the env of entry " + entry
	}
	return set + "." + key
}

// kind is how the summaries word this request.
func (a requestEnvValueArgs) kind() requestKind {
	if a.several() {
		return severalRequestKind
	}
	if a.Plain {
		return plainRequestKind
	}
	return valueRequestKind
}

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
	body := in.body()
	payload, fail := post(ctx, api, in.createPath(), body)
	if fail != nil {
		return in.askRefused(api, fail)
	}
	created, ok := valueRequestKind.parseCreated(payload)
	if !ok {
		return toolError("error", errStatusShape.Error())
	}
	return withPlainNote(withGenerateNote(in.kind().result(created, in.subject(), "", elicitNotSupported), in), in)
}

// body is the create body: the fields of one key, or the list of several.
func (a requestEnvValueArgs) body() map[string]any {
	body := map[string]any{}
	if a.several() {
		body["values"] = a.Values
	} else {
		body["key"] = a.Key
		if a.Generate != nil {
			body["generate"] = a.Generate
		}
		if a.Plain {
			body["plain"] = true
		}
	}
	if a.Reason != nil {
		body["reason"] = *a.Reason
	}
	return body
}

// askRefused words the API's refusal. Its fixed texts name a key, which the
// redaction would hide.
func (a requestEnvValueArgs) askRefused(api *apiclient.Client, fail *mcp.CallToolResult) *mcp.CallToolResult {
	for _, v := range a.asks() {
		if v.Plain {
			fail = keepFixedMessage(fail, "conflict", v.Key+" is a secret; ask for it without plain")
			fail = keepFixedMessage(fail, "bad_request", v.Key+" looks like a secret; ask for it without plain")
			continue
		}
		fixed := v.Key + " already has a value; edit it in the console"
		if a.Entry != "" {
			fail = keepFixedLinked(fail, "conflict", fixed, entryKeyURL(api, a.ProjectID, a.Entry, v.Key))
			continue
		}
		// The API refuses only a plain key with a value (api-v1 v1.33
		// item 3): the agent changes it itself (DD mdho).
		if kept := keepFixedMessage(fail, "conflict", fixed); kept != fail {
			rest := ""
			if a.several() {
				rest = "; ask again for the other keys without it"
			}
			return toolError("conflict", fmt.Sprintf("%s is a plain key with a value: change it with update_env_set (set %s); nothing for the person to do%s", v.Key, a.Set, rest))
		}
	}
	return fail
}

// withPlainNote tells the agent that a value will not be hidden and who
// can read it (api-v1 v1.128).
func withPlainNote(res *mcp.CallToolResult, in requestEnvValueArgs) *mcp.CallToolResult {
	if !in.hasPlain() || res.IsError || len(res.Content) == 0 {
		return res
	}
	if text, ok := res.Content[0].(*mcp.TextContent); ok {
		what := "It"
		if in.several() {
			what = strings.Join(in.plainKeys(), ", ")
		}
		where := what + " will be saved as readable text in env set " + in.Set + ": project owners and admins can read it in the console."
		if in.Entry != "" {
			where = what + " will be saved as readable text in the env of entry " + in.Entry + ": everyone who can open the entry can read it, and so can their AI apps."
		}
		text.Text += " " + where + " If the value is a password, a token or a key, do not use this link: ask again without plain."
	}
	return res
}

// withGenerateNote tells the agent what the person sees when the request
// asked for a generated value (api-v1 v1.78).
func withGenerateNote(res *mcp.CallToolResult, in requestEnvValueArgs) *mcp.CallToolResult {
	if res.IsError || len(res.Content) == 0 {
		return res
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		return res
	}
	for _, v := range in.asks() {
		switch kind := v.generateKind(); {
		case kind == "":
		case in.several():
			text.Text += fmt.Sprintf(" %s opens on Generate (kind %s).", v.Key, kind)
		default:
			text.Text += fmt.Sprintf(" The page opens on Generate (kind %s): the person only saves, and copies the value once if another system needs it.", kind)
		}
	}
	return res
}

// requestEnvValueRetry answers the retry after the URL elicitation. It reads
// the request's state and never creates a second request; the set and key
// must match.
func requestEnvValueRetry(ctx context.Context, api *apiclient.Client, in requestEnvValueArgs, call requestCall) *mcp.CallToolResult {
	if in.several() {
		// The older gateways that sent a requestState asked for one key.
		return badRequest(errors.New("requestState belongs to another set or key"))
	}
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
	if view.set != in.setName() || view.key != in.Key || view.plain != in.Plain || (view.set == "" && view.entry != in.Entry) {
		return badRequest(errors.New("requestState belongs to another set or key"))
	}
	created.ExpiresAt = view.expiresAt
	return in.kind().result(created, in.subject(), view.state, elicitOutcome(call.responses[fillInputID]))
}

type valueRequestView struct {
	raw       json.RawMessage
	set       string
	entry     string // set for an entry's plain value only, with set ""
	key       string
	plain     bool
	keys      []string // of a request for several values, key is "" then
	state     string
	expiresAt string
}

// projectValueRequest allowlists the ValueRequest object (api-v1 v1.28 item 1).
func projectValueRequest(payload json.RawMessage) (valueRequestView, error) {
	var body struct {
		RequestID string `json:"request_id"`
		ProjectID string `json:"project_id"`
		Set       string `json:"set"`
		Entry     string `json:"entry"`
		Key       string `json:"key"`
		Plain     bool   `json:"plain"`
		State     string `json:"state"`
		ExpiresAt string `json:"expires_at"`
		CreatedAt string `json:"created_at"`
		Values    []struct {
			Key   string `json:"key"`
			Plain bool   `json:"plain"`
		} `json:"values"`
	}
	err := json.Unmarshal(payload, &body)
	// Since api-v1 v1.147 a request may have several keys, and key is "" then.
	keysOK := envKeyPattern.MatchString(body.Key)
	hasPlain := body.Plain
	var keys []string
	if len(body.Values) > 1 {
		keysOK = body.Key == ""
		for _, v := range body.Values {
			keysOK = keysOK && envKeyPattern.MatchString(v.Key)
			hasPlain = hasPlain || v.Plain
			keys = append(keys, v.Key)
		}
	}
	// Since api-v1 v1.128 the place is a set or, with a plain value, an entry.
	placeOK := anySetName(body.Set) && body.Entry == "" || body.Set == "" && hasPlain && requireEntryName(body.Entry) == nil
	if err != nil || !valueRequestKind.stateOK(body.State) || !placeOK || !keysOK || !uuidPattern.MatchString(body.ProjectID) {
		return valueRequestView{}, errStatusShape
	}
	view := map[string]any{
		"request_id": publicString(body.RequestID),
		"project_id": body.ProjectID,
		"set":        body.Set,
		"state":      body.State,
		"expires_at": publicString(body.ExpiresAt),
		"created_at": publicString(body.CreatedAt),
	}
	if keys != nil {
		view["values"] = body.Values
	} else {
		view["key"], view["plain"] = body.Key, body.Plain
	}
	if body.Entry != "" {
		view["entry"] = body.Entry
	}
	out, err := json.Marshal(view)
	if err != nil {
		return valueRequestView{}, errStatusShape
	}
	return valueRequestView{raw: out, set: body.Set, entry: body.Entry, key: body.Key, plain: body.Plain, keys: keys, state: body.State, expiresAt: body.ExpiresAt}, nil
}

func (v valueRequestView) summary() string {
	subject, none, waiting := valueSubject(v.set, v.entry, v.key), "a value", "The person has not entered the value yet."
	if v.keys != nil {
		subject, none, waiting = severalSubject(v.set, v.entry, v.keys), "values", "The person has not saved the values yet."
	}
	switch v.state {
	case "filled":
		switch {
		case v.keys != nil:
			return subject + ": filled. All of them are saved; you will not see the secret ones."
		case v.entry != "":
			return subject + ": filled. The value is saved as readable text; get_catalog_entry shows it."
		case v.plain:
			return subject + ": filled. The value is saved as readable text; you will not see it here."
		}
		return subject + ": filled. The value is set; you will not see it."
	case "declined":
		return subject + ": declined by the person."
	case "withdrawn":
		return subject + ": withdrawn." + withdrawnText
	case "expired":
		return subject + ": expired without " + none + ". Ask again with request_env_value if it is still needed."
	default:
		return subject + ": pending. " + waiting
	}
}
