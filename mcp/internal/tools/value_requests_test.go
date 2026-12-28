package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
	"github.com/more-than-code/bot-control-plane/mcp/internal/auth"
)

const (
	vrID      = "Abcdefghijklmnopqrstuvwxyz0123456789_-ABCDE"
	vrConsole = "https://console.example"
	vrURL     = vrConsole + "/fill/" + vrID
	vrProject = "11111111-1111-4111-8111-111111111111"
)

// vrSession is an in-memory session against a fake API. opts sets the
// client's capabilities and elicitation handler.
func vrSession(t *testing.T, opts *mcp.ClientOptions, reply func(r *http.Request) (int, string)) (*mcp.ClientSession, func() []apiRequest) {
	t.Helper()
	return vrSessionAt(t, "", opts, reply)
}

// vrSessionAt is vrSession on one protocol version ("" is the SDK's latest).
func vrSessionAt(t *testing.T, protocol string, opts *mcp.ClientOptions, reply func(r *http.Request) (int, string)) (*mcp.ClientSession, func() []apiRequest) {
	t.Helper()
	return vrSessionCaller(t, protocol, "test-caller", opts, reply)
}

// vrSessionCaller is vrSessionAt for one caller: every request carries the
// digest of caller as the caller key, as auth.RequireDelegated sets it.
func vrSessionCaller(t *testing.T, protocol, caller string, opts *mcp.ClientOptions, reply func(r *http.Request) (int, string)) (*mcp.ClientSession, func() []apiRequest) {
	t.Helper()
	return vrSessionOrigin(t, protocol, caller, "", opts, reply)
}

// vrSessionLegacy is vrSession with the console origin the fake API's
// request links are on: a legacy requestState must name this server's own
// console page (DD mb59).
func vrSessionLegacy(t *testing.T, reply func(r *http.Request) (int, string)) (*mcp.ClientSession, func() []apiRequest) {
	t.Helper()
	return vrSessionOrigin(t, "", "test-caller", vrConsole, nil, reply)
}

// vrSessionOrigin is vrSessionCaller with a console origin ("" for none).
func vrSessionOrigin(t *testing.T, protocol, caller, origin string, opts *mcp.ClientOptions, reply func(r *http.Request) (int, string)) (*mcp.ClientSession, func() []apiRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []apiRequest
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, apiRequest{Method: r.Method, Path: r.URL.Path, Body: string(body)})
		mu.Unlock()
		status, payload := reply(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, payload)
	}))
	t.Cleanup(fake.Close)
	api, err := apiclient.New(fake.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if origin != "" {
		api.SetConsoleOrigin(origin)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	Register(server, api)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			ctx = auth.WithCallerKey(auth.WithDelegatedToken(ctx, "test-delegated", nil), sha256.Sum256([]byte(caller)))
			return next(ctx, method, req)
		}
	})
	ctx := context.Background()
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, opts).Connect(ctx, clientT, &mcp.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, func() []apiRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]apiRequest{}, seen...)
	}
}

func createdReply(r *http.Request) (int, string) {
	if r.Method == http.MethodPost {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","url":"` + vrURL + `","expires_at":"2026-11-15T10:15:00Z"}}`
	}
	return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","project_id":"` + vrProject + `","set":"services","key":"STRIPE_API_KEY","state":"pending","expires_at":"2026-11-15T10:15:00Z","created_at":"2026-11-15T10:00:00Z"}}`
}

func callVR(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, string, map[string]any) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return callVRResult(res)
}

// callVRResult splits a result into its text and structured content.
func callVRResult(res *mcp.CallToolResult) (*mcp.CallToolResult, string, map[string]any) {
	var structured map[string]any
	if res.StructuredContent != nil {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &structured)
	}
	return res, textOfResult(res), structured
}

// textOfResult returns the summary, the first text block; the second block
// is the structured result as JSON (present).
func textOfResult(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); ok {
		return tc.Text
	}
	return ""
}

var vrArgs = map[string]any{"project_id": vrProject, "set": "services", "key": "STRIPE_API_KEY", "reason": "Checkout needs it"}

// TestRequestEnvValueLink: a client without elicitation.url gets the link as text.
func TestRequestEnvValueLink(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	res, text, out := callVR(t, cs, "request_env_value", vrArgs)
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/env-sets/services/value-requests" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil || body["key"] != "STRIPE_API_KEY" || body["reason"] != "Checkout needs it" || len(body) != 2 {
		t.Fatalf("body %s", calls[0].Body)
	}
	for _, want := range []string{valueRule, vrURL, "Show the person this link", "get_env_value_request"} {
		if !strings.Contains(text, want) {
			t.Fatalf("text lacks %q: %s", want, text)
		}
	}
	if out["elicitation"] != elicitNotSupported || out["url"] != vrURL || out["request_id"] != vrID || len(out) != 4 {
		t.Fatalf("structured %v", out)
	}
}

func urlClient(action string, got **mcp.ElicitParams) *mcp.ClientOptions {
	return &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{Elicitation: &mcp.ElicitationCapabilities{URL: &mcp.URLElicitationCapabilities{}}},
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			*got = req.Params
			return &mcp.ElicitResult{Action: action}, nil
		},
	}
}

// TestRequestEnvValueOldProtocol: a 2025-11-25 client gets the link as
// text even when it declares elicitation.url (spec rev 2 §3.1 step 3).
func TestRequestEnvValueOldProtocol(t *testing.T) {
	var got *mcp.ElicitParams
	cs, seen := vrSessionAt(t, "2025-11-25", urlClient("accept", &got), createdReply)
	if v := cs.InitializeResult().ProtocolVersion; v != "2025-11-25" {
		t.Fatalf("protocol %s", v)
	}
	_, text, out := callVR(t, cs, "request_env_value", vrArgs)
	if got != nil || out["elicitation"] != elicitNotSupported || !strings.Contains(text, vrURL) {
		t.Fatalf("elicited %v %v %s", got, out["elicitation"], text)
	}
	if n := len(seen()); n != 1 {
		t.Fatalf("api calls %d", n)
	}
}

// TestRequestEnvValueNoInputRequest: a 2026-07-28 client that declares elicitation.url
// gets the link as text in the first answer, with no URL input request, so
// a client that would wait for the person never blocks the call (DD 8hp8).
func TestRequestEnvValueNoInputRequest(t *testing.T) {
	var got *mcp.ElicitParams
	cs, seen := vrSessionAt(t, "2026-07-28", urlClient("accept", &got), createdReply)
	if v := cs.InitializeResult().ProtocolVersion; v != "2026-07-28" {
		t.Fatalf("protocol %s", v)
	}
	res, text, out := callVR(t, cs, "request_env_value", vrArgs)
	if res.IsError || got != nil {
		t.Fatalf("error %v elicited %#v: %s", res.IsError, got, text)
	}
	if !strings.HasPrefix(text, vrURL+"\n") || out["elicitation"] != elicitNotSupported || out["url"] != vrURL || len(out) != 4 {
		t.Fatalf("text %s structured %v", text, out)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodPost {
		t.Fatalf("calls %#v", calls)
	}
}

// TestRequestEnvValueLegacyRetry: a retry that carries the requestState and response of
// an input request an older gateway sent reads the state, creates nothing,
// and returns the link with the outcome.
func TestRequestEnvValueLegacyRetry(t *testing.T) {
	for action, want := range map[string]string{"accept": elicitAccepted, "decline": elicitDeclined, "cancel": elicitCancelled} {
		t.Run(action, func(t *testing.T) {
			cs, seen := vrSessionLegacy(t, createdReply)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
				Name:           "request_env_value",
				Arguments:      vrArgs,
				RequestState:   encodeRequestState(createdRequest{RequestID: vrID, URL: vrURL}),
				InputResponses: mcp.InputResponseMap{fillInputID: &mcp.ElicitResult{Action: action}},
			})
			if err != nil || res.IsError {
				t.Fatalf("%v %v", res, err)
			}
			_, text, out := callVRResult(res)
			calls := seen()
			if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/value-requests/"+vrID {
				t.Fatalf("calls %#v", calls)
			}
			if out["elicitation"] != want || out["state"] != "pending" || !strings.HasPrefix(text, vrURL+"\n") {
				t.Fatalf("structured %v text %s", out, text)
			}
		})
	}
}

// TestRequestEnvValueBadState: a forged requestState is refused and never
// reaches the API; a state for another key is refused after the read.
func TestRequestEnvValueBadState(t *testing.T) {
	cs, seen := vrSessionLegacy(t, createdReply)
	for _, state := range []string{
		"not-base64!",
		encodeRequestState(createdRequest{RequestID: vrID, URL: "https://evil.example/x"}),
		// The right page on another host (DD mb59).
		encodeRequestState(createdRequest{RequestID: vrID, URL: "https://evil.example/fill/" + vrID}),
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "request_env_value", Arguments: vrArgs, RequestState: state})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			t.Fatalf("state %q accepted", state)
		}
	}
	if len(seen()) != 0 {
		t.Fatal("a forged state reached the API")
	}
	other := map[string]any{"project_id": vrProject, "set": "services", "key": "OTHER_KEY"}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "request_env_value", Arguments: other, RequestState: encodeRequestState(createdRequest{RequestID: vrID, URL: vrURL})})
	if err != nil || !res.IsError {
		t.Fatalf("other key %v %v", res, err)
	}
	for _, c := range seen() {
		if c.Method == http.MethodPost {
			t.Fatal("a retry created a request")
		}
	}
}

// TestRequestEnvValueFormOnlyClient: elicitation without the url mode is not used.
func TestRequestEnvValueFormOnlyClient(t *testing.T) {
	called := false
	opts := &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		called = true
		return &mcp.ElicitResult{Action: "accept"}, nil
	}}
	cs, _ := vrSession(t, opts, createdReply)
	_, _, out := callVR(t, cs, "request_env_value", vrArgs)
	if called || out["elicitation"] != elicitNotSupported {
		t.Fatalf("form-only client elicited %v %v", called, out["elicitation"])
	}
}

func TestRequestEnvValueValidation(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	for name, args := range map[string]map[string]any{
		"project":  {"project_id": "nope", "set": "services", "key": "K"},
		"set":      {"project_id": vrProject, "set": "Bad Set", "key": "K"},
		"key":      {"project_id": vrProject, "set": "services", "key": "lower"},
		"reason":   {"project_id": vrProject, "set": "services", "key": "K", "reason": strings.Repeat("a", 201)},
		"newline":  {"project_id": vrProject, "set": "services", "key": "K", "reason": "a\nb"},
		"bidi":     {"project_id": vrProject, "set": "services", "key": "K", "reason": "pay \u202eevil"},
		"no value": {"project_id": vrProject, "set": "services", "key": "K", "value": "secret"},
	} {
		res, text, _ := callVR(t, cs, "request_env_value", args)
		if !res.IsError || !strings.HasPrefix(text, "bad_request") {
			t.Fatalf("%s: %v %s", name, res.IsError, text)
		}
	}
	if len(seen()) != 0 {
		t.Fatal("a bad call reached the API")
	}
}

// TestRequestEnvValueBadURL: a url that is not the console fill page is not shown.
func TestRequestEnvValueBadURL(t *testing.T) {
	for _, bad := range []string{"javascript:alert(1)", "https://console.example/fill/other", "https://console.example/fill/" + vrID + "?x=1", "https://u:p@console.example/fill/" + vrID} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","url":"` + bad + `","expires_at":"x"}}`
		})
		res, text, _ := callVR(t, cs, "request_env_value", vrArgs)
		if !res.IsError || strings.Contains(text, bad) {
			t.Fatalf("%s: %s", bad, text)
		}
	}
}

func TestRequestEnvValueAPIError(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusConflict, `{"code":"conflict","msg":"STRIPE_API_KEY already has a value; edit it in the console","payload":null}`
	})
	res, text, _ := callVR(t, cs, "request_env_value", vrArgs)
	if !res.IsError || text != "conflict: STRIPE_API_KEY is a plain key with a value: change it with update_env_set (set services); nothing for the person to do" {
		t.Fatalf("%v %s", res.IsError, text)
	}
}

func TestGetEnvValueRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	res, text, out := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID})
	if res.IsError || text != "services.STRIPE_API_KEY: pending. The person has not entered the value yet." {
		t.Fatalf("%v %s", res.IsError, text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/value-requests/"+vrID {
		t.Fatalf("calls %#v", calls)
	}
	if out["state"] != "pending" || out["plain"] != false || len(out) != 8 {
		t.Fatalf("structured %v", out)
	}
	res, text, _ = callVR(t, cs, "get_env_value_request", map[string]any{"request_id": "../x"})
	if !res.IsError || !strings.HasPrefix(text, "bad_request") {
		t.Fatalf("bad id %s", text)
	}
	// A body with a value-like extra field is not passed on.
	cs, _ = vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","project_id":"` + vrProject + `","set":"services","key":"K","state":"pending","expires_at":"e","created_at":"c","value":"leak"}}`
	})
	_, text, out = callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID})
	if _, ok := out["value"]; ok || strings.Contains(text, "leak") {
		t.Fatalf("value passed on: %v %s", out, text)
	}
}

// TestRequestSummaryPerState: the retry text reads right for every state (review item 10).
func TestRequestSummaryPerState(t *testing.T) {
	created := createdRequest{RequestID: vrID, URL: vrURL, ExpiresAt: "2026-11-15T10:15:00Z"}
	for state, want := range map[string]string{
		"pending":  "is pending; it can be filled until 2026-11-15T10:15:00Z.",
		"filled":   "is filled: the value is set, and you will not see it.",
		"declined": "was declined by the person.",
		"expired":  "has expired without a value.",
	} {
		text := valueRequestKind.summary(created, "services.K", state, elicitDeclined)
		if !strings.Contains(text, want) || !strings.Contains(text, vrURL) || strings.Contains(text, "(open until") {
			t.Errorf("%s: %s", state, text)
		}
		if (state == "pending") != strings.Contains(text, "stays open until it expires") {
			t.Errorf("%s: open sentence %s", state, text)
		}
	}
}

// TestGetEnvValueRequestNotFound: an API 404 is a tool error with the API text.
func TestGetEnvValueRequestNotFound(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusNotFound, `{"code":"not_found","msg":"not found","payload":null}`
	})
	res, text, _ := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID})
	if !res.IsError || text != "not_found: not found" {
		t.Fatalf("%v %s", res.IsError, text)
	}
}

// TestRequestEnvValueRetryReadFails: a retry whose state read fails is a
// tool error and never creates a request.
func TestRequestEnvValueRetryReadFails(t *testing.T) {
	cs, seen := vrSessionLegacy(t, func(r *http.Request) (int, string) {
		if r.Method == http.MethodGet {
			return http.StatusNotFound, `{"code":"not_found","msg":"not found","payload":null}`
		}
		return createdReply(r)
	})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "request_env_value", Arguments: vrArgs, RequestState: encodeRequestState(createdRequest{RequestID: vrID, URL: vrURL})})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("a failed read was not an error")
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodGet {
		t.Fatalf("calls %#v", calls)
	}
}

// TestRequestEnvValueConflictPlainKey: a plain key with a value in a shared
// set is the agent's to change with update_env_set (DD mdho), with no link.
func TestRequestEnvValueConflictPlainKey(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusConflict, `{"code":"conflict","msg":"PORT already has a value; edit it in the console","payload":null}`
	})
	args := map[string]any{"project_id": vrProject, "set": "services", "key": "PORT"}
	res, text, _ := callVR(t, cs, "request_env_value", args)
	if !res.IsError || text != "conflict: PORT is a plain key with a value: change it with update_env_set (set services); nothing for the person to do" {
		t.Fatalf("%v %s", res.IsError, text)
	}
}

// TestRequestEnvValueLegacyStateNeedsOrigin: with no console origin, no
// legacy requestState is read, since its link cannot be checked (DD mb59).
func TestRequestEnvValueLegacyStateNeedsOrigin(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "request_env_value", Arguments: vrArgs, RequestState: encodeRequestState(createdRequest{RequestID: vrID, URL: vrURL})})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(seen()) != 0 {
		t.Fatalf("legacy state read without a console origin: %v %d calls", res.IsError, len(seen()))
	}
}

// TestRequestEnvValueGenerate is api-v1 v1.78 (DD 3qbu): generate is sent
// as given ({} for the default kind), the summary says the page opens on
// Generate, and a bad kind or length never reaches the API.
func TestRequestEnvValueGenerate(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	for _, tc := range []struct {
		gen      map[string]any
		wantBody string
		kind     string
	}{
		{map[string]any{}, `{}`, "hex"},
		{map[string]any{"kind": "password", "length": 24}, `{"kind":"password","length":24}`, "password"},
	} {
		args := map[string]any{"project_id": vrProject, "set": "services", "key": "HOOK_SECRET", "generate": tc.gen}
		res, text, _ := callVR(t, cs, "request_env_value", args)
		if res.IsError {
			t.Fatalf("error %s", text)
		}
		calls := seen()
		var body map[string]json.RawMessage
		if err := json.Unmarshal([]byte(calls[len(calls)-1].Body), &body); err != nil || string(body["generate"]) != tc.wantBody {
			t.Fatalf("body %s", calls[len(calls)-1].Body)
		}
		if !strings.HasPrefix(text, vrURL+"\n") || !strings.Contains(text, "The page opens on Generate (kind "+tc.kind+")") {
			t.Fatalf("text %s", text)
		}
	}
	before := len(seen())
	for name, gen := range map[string]map[string]any{
		"kind":       {"kind": "uuid"},
		"hex length": {"kind": "hex", "length": 20},
		"short":      {"kind": "password", "length": 8},
		"extra":      {"kind": "hex", "value": "x"},
	} {
		res, text, _ := callVR(t, cs, "request_env_value", map[string]any{"project_id": vrProject, "set": "services", "key": "K", "generate": gen})
		if !res.IsError || !strings.HasPrefix(text, "bad_request") {
			t.Fatalf("%s: %v %s", name, res.IsError, text)
		}
	}
	if len(seen()) != before {
		t.Fatal("a bad generate reached the API")
	}
	// Without generate, the summary says nothing about Generate.
	_, text, _ := callVR(t, cs, "request_env_value", vrArgs)
	if strings.Contains(text, "opens on Generate") {
		t.Fatalf("text %s", text)
	}
}

// TestRequestEnvValuePlain is api-v1 v1.128 (DD eny8): plain goes to the API,
// the result says the value will be readable and by whom, and generate with
// plain never reaches the API.
func TestRequestEnvValuePlain(t *testing.T) {
	cs, seen := vrSession(t, nil, createdReply)
	for _, tc := range []struct{ place, name, path, subject, readers string }{
		{"set", "services", "/env-sets/services/value-requests", "for services.GITHUB_CLIENT_ID is pending", "project owners and admins can read it in the console"},
		{"entry", "api", "/catalog/api/value-requests", "for GITHUB_CLIENT_ID in the env of entry api is pending", "everyone who can open the entry can read it, and so can their AI apps"},
	} {
		res, text, _ := callVR(t, cs, "request_env_value", map[string]any{"project_id": vrProject, tc.place: tc.name, "key": "GITHUB_CLIENT_ID", "plain": true})
		calls := seen()
		last := calls[len(calls)-1]
		if res.IsError || last.Path != "/v1/projects/"+vrProject+tc.path || last.Body != `{"key":"GITHUB_CLIENT_ID","plain":true}` {
			t.Fatalf("%s: %s %+v", tc.place, text, last)
		}
		for _, want := range []string{vrURL + "\n" + valueRule, tc.subject, "saved as readable text", tc.readers, "ask again without plain"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: missing %q in %s", tc.place, want, text)
			}
		}
	}
	before := len(seen())
	res, text, _ := callVR(t, cs, "request_env_value", map[string]any{"project_id": vrProject, "set": "services", "key": "K", "plain": true, "generate": map[string]any{}})
	if !res.IsError || text != "bad_request: a generated value is secret: give plain or generate, not both" || len(seen()) != before {
		t.Fatalf("%v %s", res.IsError, text)
	}
	// Without plain nothing new is sent.
	if _, text, _ = callVR(t, cs, "request_env_value", map[string]any{"project_id": vrProject, "set": "services", "key": "K"}); strings.Contains(text, "readable") || seen()[before].Body != `{"key":"K"}` {
		t.Fatalf("%s %+v", text, seen()[before])
	}
}

// The API's refusals of a plain request reach the agent as they are.
func TestRequestEnvValuePlainRefusals(t *testing.T) {
	for want, status := range map[string]int{
		"conflict: DB_PASSWORD is a secret; ask for it without plain":            http.StatusConflict,
		"bad_request: DB_PASSWORD looks like a secret; ask for it without plain": http.StatusBadRequest,
		"bad_request: edit the program's environment in the console":             http.StatusBadRequest,
	} {
		code, msg, _ := strings.Cut(want, ": ")
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			return status, `{"code":"` + code + `","msg":"` + msg + `","payload":null}`
		})
		res, text, _ := callVR(t, cs, "request_env_value", map[string]any{"project_id": vrProject, "entry": "api", "key": "DB_PASSWORD", "plain": true})
		if !res.IsError || text != want {
			t.Errorf("%v %q, want %q", res.IsError, text, want)
		}
	}
}

func TestGetEnvValueRequestPlain(t *testing.T) {
	reply := func(place, state string) func(*http.Request) (int, string) {
		return func(*http.Request) (int, string) {
			return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":"` + vrID + `","project_id":"` + vrProject + `",` + place + `,"key":"CLIENT_ID","state":"` + state + `","expires_at":"e","created_at":"c","generate":null}}`
		}
	}
	for _, tc := range []struct{ place, state, want string }{
		{`"set":"","entry":"api","plain":true`, "filled", "CLIENT_ID in the env of entry api: filled. The value is saved as readable text; get_catalog_entry shows it."},
		{`"set":"","entry":"api","plain":true`, "pending", "CLIENT_ID in the env of entry api: pending. The person has not entered the value yet."},
		{`"set":"svc","plain":true`, "filled", "svc.CLIENT_ID: filled. The value is saved as readable text; you will not see it here."},
		{`"set":"@api","plain":false`, "filled", "@api.CLIENT_ID: filled. The value is set; you will not see it."},
	} {
		cs, _ := vrSession(t, nil, reply(tc.place, tc.state))
		res, text, out := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID})
		if res.IsError || text != tc.want || out["plain"] != strings.Contains(tc.place, "true") || (out["entry"] == "api") != strings.Contains(tc.place, "entry") {
			t.Errorf("%s: %s %v", tc.place, text, out)
		}
	}
	// A place that is neither is not passed on.
	for _, place := range []string{`"set":""`, `"set":"","entry":"api"`, `"set":"svc","entry":"api","plain":true`, `"set":"","entry":"../x","plain":true`} {
		cs, _ := vrSession(t, nil, reply(place, "pending"))
		if res, text, _ := callVR(t, cs, "get_env_value_request", map[string]any{"request_id": vrID}); !res.IsError {
			t.Errorf("%s: %s", place, text)
		}
	}
}
