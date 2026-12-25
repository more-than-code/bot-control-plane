package tools

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
	"github.com/more-than-code/bot-control-plane/mcp/internal/auth"
)

type domainReply struct {
	status int
	body   string
}

// domainSession answers each "METHOD path" with its reply and records the
// calls and bodies.
func domainSession(t *testing.T, replies map[string]domainReply, calls *[]string) *mcp.ClientSession {
	t.Helper()
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		body, _ := io.ReadAll(r.Body)
		*calls = append(*calls, strings.TrimSpace(key+" "+string(body)))
		reply, ok := replies[key]
		if !ok {
			t.Errorf("unexpected call %s", key)
			reply = domainReply{http.StatusNotFound, `{"code":"not_found","msg":"not found"}`}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(reply.status)
		_, _ = io.WriteString(w, reply.body)
	}))
	t.Cleanup(fake.Close)
	api, err := apiclient.New(fake.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	Register(server, api)
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			return next(auth.WithDelegatedToken(ctx, "test-delegated", nil), method, req)
		}
	})
	serverT, clientT := mcp.NewInMemoryTransports()
	ss, err := server.Connect(context.Background(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "0"}, nil).Connect(context.Background(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

const (
	adList   = "GET /v1/orgs/" + lnOrg + "/domains"
	adAdd    = "POST /v1/orgs/" + lnOrg + "/domains"
	adVerify = "POST /v1/orgs/" + lnOrg + "/domains/" + ldPending + "/verify"
)

func okBody(payload string) string { return `{"code":"ok","msg":"ok","payload":` + payload + `}` }

func TestAddDomain(t *testing.T) {
	row := domainJSON(ldPending, "ops.example.com", "pending", "_deploybot.ops.example.com", ldToken, "null", "[]")
	var calls []string
	cs := domainSession(t, map[string]domainReply{adAdd: {http.StatusCreated, okBody(row)}}, &calls)
	res, text, got := callVR(t, cs, "add_domain", map[string]any{"org_id": lnOrg, "name": "ops.example.com"})
	if res.IsError || got["id"] != ldPending || got["already"] != false || got["txt_value"] != ldToken || got["status"] != "pending" {
		t.Fatalf("%q %#v", text, got)
	}
	if !strings.Contains(text, "_deploybot.ops.example.com with value "+ldToken) || !strings.Contains(text, "verify_domain with domain_id "+ldPending) {
		t.Fatalf("text %q", text)
	}
	if len(calls) != 1 || calls[0] != adAdd+` {"name":"ops.example.com"}` {
		t.Fatalf("calls %q", calls)
	}
	for _, name := range []string{"", "Example.com", "localhost", "a..com", "http://x.com"} {
		if res, _, _ := callVR(t, cs, "add_domain", map[string]any{"org_id": lnOrg, "name": name}); !res.IsError {
			t.Errorf("name %q accepted", name)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("a bad name reached the API: %q", calls)
	}
}

// A retry gets the org's own domain back; a name another org holds, or a
// full list, stays the API's refusal.
func TestAddDomainConflict(t *testing.T) {
	refused := domainReply{http.StatusConflict, `{"code":"conflict","msg":"this domain is already added"}`}
	row := domainJSON(ldPending, "ops.example.com", "pending", "_deploybot.ops.example.com", ldToken, "null", "[]")
	var calls []string
	cs := domainSession(t, map[string]domainReply{adAdd: refused, adList: {http.StatusOK, okBody(`{"items":[` + row + `]}`)}}, &calls)
	res, text, got := callVR(t, cs, "add_domain", map[string]any{"org_id": lnOrg, "name": "ops.example.com"})
	if res.IsError || got["already"] != true || got["id"] != ldPending || got["txt_value"] != ldToken {
		t.Fatalf("%q %#v", text, got)
	}
	res, text, _ = callVR(t, cs, "add_domain", map[string]any{"org_id": lnOrg, "name": "other.example.com"})
	if !res.IsError || !strings.HasPrefix(text, "conflict:") {
		t.Fatalf("a domain that is not in the list: %v %q", res.IsError, text)
	}
}

func TestVerifyDomain(t *testing.T) {
	args := map[string]any{"org_id": lnOrg, "domain_id": ldPending}
	pending := domainJSON(ldPending, "example.com", "pending", "_deploybot.example.com", ldToken, "null", "[]")
	verified := domainJSON(ldPending, "example.com", "verified", "_deploybot.example.com", ldToken, `"2026-12-25T01:00:00Z"`, "[]")
	list := domainReply{http.StatusOK, okBody(`{"items":[` + pending + `]}`)}

	var calls []string
	cs := domainSession(t, map[string]domainReply{adVerify: {http.StatusOK, okBody(verified)}}, &calls)
	res, text, got := callVR(t, cs, "verify_domain", args)
	if res.IsError || got["verified"] != true || !strings.Contains(text, "propose_setup with domain_id "+ldPending) || len(calls) != 1 {
		t.Fatalf("%q %#v %q", text, got, calls)
	}

	// Not visible yet is a normal answer with the record to check.
	cs = domainSession(t, map[string]domainReply{adList: list, adVerify: {http.StatusConflict,
		`{"code":"conflict","msg":"TXT record not found yet","payload":{"txt_found":false,"txt_name":"_deploybot.example.com","txt_value":"` + ldToken + `"}}`}}, &calls)
	res, text, got = callVR(t, cs, "verify_domain", args)
	if res.IsError || got["verified"] != false || got["status"] != "pending" || got["txt_value"] != ldToken || !strings.Contains(text, "not visible yet") {
		t.Fatalf("%v %q %#v", res.IsError, text, got)
	}

	// Another org's name, a DNS failure and the rate limit are errors.
	for code, status := range map[string]int{"conflict": http.StatusConflict, "unavailable": http.StatusServiceUnavailable,
		"rate_limited": http.StatusTooManyRequests, "forbidden": http.StatusForbidden} {
		cs = domainSession(t, map[string]domainReply{adVerify: {status, `{"code":"` + code + `","msg":"refused"}`}}, &calls)
		if res, text, _ := callVR(t, cs, "verify_domain", args); !res.IsError || !strings.HasPrefix(text, code) {
			t.Errorf("%s: %v %q", code, res.IsError, text)
		}
	}
	if res, _, _ := callVR(t, cs, "verify_domain", map[string]any{"org_id": lnOrg, "domain_id": "x"}); !res.IsError {
		t.Error("bad domain_id accepted")
	}
}
