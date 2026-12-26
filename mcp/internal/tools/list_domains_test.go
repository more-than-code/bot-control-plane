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

const (
	ldPending  = "55555555-5555-4555-8555-555555555551"
	ldVerified = "55555555-5555-4555-8555-555555555552"
	ldLapsed   = "55555555-5555-4555-8555-555555555553"
	ldAssigned = "55555555-5555-4555-8555-555555555554"
	ldToken    = "deploybot-verify=Ab3dE_fGh-ijKlmNoPqRsTuVwXyZ0123456789abcdEFG"
)

// listDomainsSession serves body as the org's domain list (or answers
// status with an error when status is not 200) and connects a client.
func listDomainsSession(t *testing.T, origin string, status int, body string, paths *[]string) *mcp.ClientSession {
	t.Helper()
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*paths = append(*paths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		_, _ = io.WriteString(w, `{"code":"ok","msg":"ok","payload":`+body+`}`)
	}))
	t.Cleanup(fake.Close)
	return toolSession(t, fake.URL, origin)
}

// toolSession connects a client to every tool, over the API at apiURL.
func toolSession(t *testing.T, apiURL, origin string) *mcp.ClientSession {
	t.Helper()
	api, err := apiclient.New(apiURL, false)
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

func domainJSON(id, name, status, txtName, txtValue, verifiedAt, assignments string) string {
	return `{"id":"` + id + `","name":"` + name + `","status":"` + status + `","txt_name":"` + txtName + `","txt_value":"` + txtValue +
		`","verified_at":` + verifiedAt + `,"last_check_at":"2026-12-16T03:00:00Z","assignments":` + assignments + `}`
}

// DD 3zrs: list_domains rebuilds each domain from checked fields, gives the
// TXT record exactly, and names the next step for each state.
func TestListDomains(t *testing.T) {
	const domains = "https://console.example/orgs/" + lnOrg + "?tab=settings#domains"
	items := []string{
		domainJSON(ldPending, "tutored.app", "pending", "_deploybot.tutored.app", ldToken, "null", "[]"),
		domainJSON(ldVerified, "example.com", "verified", "_deploybot.example.com", ldToken, `"2026-12-15T01:00:00Z"`, "[]"),
		domainJSON(ldLapsed, "old.example.net", "lapsed", "_deploybot.old.example.net", ldToken, `"not a time"`, "[]"),
		domainJSON(ldAssigned, "deploybot.dev", "verified", "_deploybot.deploybot.dev", ldToken, `"2026-12-01T01:00:00Z"`,
			`[{"project_id":"`+lnProject+`","project_name":"Site","pattern":"*.dev"},{"project_id":"bad","project_name":"x","pattern":"@"},{"project_id":"`+lnProject+`","project_name":"Site","pattern":"**"}]`),
		// Dropped: unknown status, a TXT name for another domain, a bad TXT value, a bad id.
		domainJSON(ldPending, "dropa.test", "mystery", "_deploybot.dropa.test", ldToken, "null", "[]"),
		domainJSON(ldPending, "dropb.test", "pending", "_deploybot.evil.example", ldToken, "null", "[]"),
		domainJSON(ldPending, "dropc.test", "pending", "_deploybot.dropc.test", "deploybot-verify=short", "null", "[]"),
		domainJSON("nope", "dropd.test", "pending", "_deploybot.dropd.test", ldToken, "null", "[]"),
	}
	var paths []string
	cs := listDomainsSession(t, "https://console.example", http.StatusOK, `{"items":[`+strings.Join(items, ",")+`]}`, &paths)
	res, text, got := callVR(t, cs, "list_domains", map[string]any{"org_id": lnOrg})
	if res.IsError {
		t.Fatalf("error: %s", text)
	}
	if len(paths) != 1 || paths[0] != "GET /v1/orgs/"+lnOrg+"/domains" {
		t.Fatalf("paths %v", paths)
	}
	if got["console_url"] != domains {
		t.Fatalf("console_url %v", got["console_url"])
	}
	list, _ := got["items"].([]any)
	if len(list) != 4 {
		t.Fatalf("items %#v", list)
	}
	byID := map[string]map[string]any{}
	for _, raw := range list {
		d := raw.(map[string]any)
		byID[d["id"].(string)] = d
		if d["txt_value"] != ldToken {
			t.Fatalf("txt_value changed %#v", d["txt_value"])
		}
	}
	pending := byID[ldPending]
	if pending["txt_name"] != "_deploybot.tutored.app" || pending["verified_at"] != nil ||
		!strings.Contains(pending["next"].(string), "_deploybot.tutored.app with value "+ldToken) ||
		!strings.Contains(pending["next"].(string), "verify_domain with domain_id "+ldPending) {
		t.Fatalf("pending %#v", pending)
	}
	if next := byID[ldVerified]["next"].(string); !strings.Contains(next, "propose_setup with domain_id "+ldVerified) {
		t.Fatalf("unassigned next %q", next)
	}
	lapsed := byID[ldLapsed]
	if lapsed["verified_at"] != nil || !strings.Contains(lapsed["next"].(string), "did not find the TXT record") ||
		!strings.Contains(lapsed["next"].(string), "verify_domain with domain_id "+ldLapsed) {
		t.Fatalf("lapsed %#v", lapsed)
	}
	assigned := byID[ldAssigned]
	as, _ := assigned["assignments"].([]any)
	if len(as) != 1 {
		t.Fatalf("assignments %#v", as)
	}
	if a := as[0].(map[string]any); a["name"] != "*.dev.deploybot.dev" || a["pattern"] != "*.dev" || a["project_name"] != "Site" {
		t.Fatalf("assignment %#v", a)
	}
	if !strings.Contains(assigned["next"].(string), "set_routes") {
		t.Fatalf("assigned next %q", assigned["next"])
	}
	for _, want := range []string{"4 domains", "tutored.app (pending)", "_deploybot.tutored.app with value " + ldToken, "Domains page. Open: " + domains} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary %q missing %q", text, want)
		}
	}
	for _, dropped := range []string{"dropa.test", "dropb.test", "dropc.test", "dropd.test"} {
		if strings.Contains(text, dropped) {
			t.Fatalf("summary names dropped %s: %q", dropped, text)
		}
	}
}

func TestListDomainsEmptyAndNoOrigin(t *testing.T) {
	var paths []string
	cs := listDomainsSession(t, "", http.StatusOK, `{"items":[]}`, &paths)
	res, text, got := callVR(t, cs, "list_domains", map[string]any{"org_id": lnOrg})
	if res.IsError || !strings.Contains(text, "0 domains") || !strings.Contains(text, "add_domain") || strings.Contains(text, "Open:") {
		t.Fatalf("empty: %q", text)
	}
	if _, ok := got["console_url"]; ok {
		t.Fatalf("console_url without an origin %#v", got)
	}
}

func TestListDomainsRefusals(t *testing.T) {
	var paths []string
	cs := listDomainsSession(t, "https://console.example", http.StatusForbidden, `{"code":"forbidden","msg":"forbidden"}`, &paths)
	res, text, _ := callVR(t, cs, "list_domains", map[string]any{"org_id": lnOrg})
	if !res.IsError || !strings.Contains(text, "forbidden") {
		t.Fatalf("forbidden: %v %q", res.IsError, text)
	}
	res, _, _ = callVR(t, cs, "list_domains", map[string]any{"org_id": "not-a-uuid"})
	if !res.IsError {
		t.Fatal("bad org_id accepted")
	}
	res, _, _ = callVR(t, cs, "list_domains", map[string]any{"org_id": lnOrg, "project_id": lnProject})
	if !res.IsError {
		t.Fatal("unknown argument accepted")
	}
	if len(paths) != 1 {
		t.Fatalf("api calls %v", paths)
	}
}

// The readiness verify_domain step and an empty list_routes point the agent
// at list_domains for the TXT record.
func TestVerifyDomainNamesListDomains(t *testing.T) {
	step := nextStep(map[string]any{"action": "verify_domain", "org_id": lnOrg}, lnProject, "web", "")
	if !strings.Contains(step, "list_domains with org_id "+lnOrg) || !strings.Contains(step, "add_domain") || !strings.Contains(step, "propose_setup") {
		t.Fatalf("step %q", step)
	}
	if step := nextStep(map[string]any{"action": "verify_domain", "org_id": "bad"}, lnProject, "web", ""); strings.Contains(step, "list_domains") {
		t.Fatalf("bad org step %q", step)
	}
}
