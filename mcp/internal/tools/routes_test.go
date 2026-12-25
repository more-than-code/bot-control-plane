package tools

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
	"github.com/more-than-code/bot-control-plane/mcp/internal/auth"
)

// api-v1 v1.35: the routes plan passes through, the confirm result is
// summarized as routes, and readiness accepts the routes check.
func TestRoutesResults(t *testing.T) {
	plan := "routes for serve:\nadd https://defectdrainer.com/ → port 8788 (client IP from Cloudflare; no-store /evidence/) on ip-10-0-30-14\nremove https://old.example.com/"
	payload, _ := json.Marshal(map[string]any{"confirmation_id": strings.Repeat("A", 43), "plan": plan, "expires_at": "2026-11-17T00:05:00Z", "extra": "dropped"})
	res := confirmationRoutes(http.StatusAccepted, payload)
	if res.IsError || !strings.Contains(toolText(t, res), plan) {
		t.Fatalf("plan %q", toolText(t, res))
	}
	if strings.Contains(toolText(t, res), "dropped") {
		t.Fatal("unlisted field shown")
	}
	tricky, _ := json.Marshal(map[string]any{"confirmation_id": strings.Repeat("A", 43), "plan": "a\u0007b\nc"})
	if text := toolText(t, confirmationRoutes(http.StatusAccepted, tricky)); !strings.Contains(text, "a\uFFFDb\nc") {
		t.Fatalf("controls %q", text)
	}
	if res := confirmationRoutes(http.StatusOK, payload); !res.IsError {
		t.Fatal("200 accepted as a plan")
	}
	done, _ := json.Marshal(map[string]any{"entry": "serve", "routes": []any{
		map[string]any{"entry": "serve", "hostname": "defectdrainer.com", "path_prefix": "/", "port": 8788, "state": "pending"},
	}})
	res = actedOrPending(http.StatusOK, done)
	if res.IsError || !strings.Contains(toolText(t, res), "routes for serve set: 1 routes") || !strings.Contains(toolText(t, res), "https://defectdrainer.com/ → serve port 8788 (pending)") {
		t.Fatalf("confirm %q", toolText(t, res))
	}
	ready, _ := json.Marshal(map[string]any{"ready": true, "checks": []any{
		map[string]any{"check": "routes", "status": "warn", "message": "the edge is off on pi3; an org admin turns it on in the console", "fix": map[string]any{"action": "none"}},
	}})
	if _, text, err := projectReadiness(ready, "p1", "serve"); err != nil || !strings.Contains(text, "routes: warn") {
		t.Fatalf("readiness %q %v", text, err)
	}
}

func TestValidateRoutes(t *testing.T) {
	slash, bad := "/", "api"
	cf, other := "cloudflare", "akamai"
	good := []routeArg{{Hostname: "app.example.com", PathPrefix: &slash, Port: 8788, ClientIPFrom: &cf, NoStorePaths: []string{"/evidence/"}}}
	if err := validateRoutes(good); err != nil {
		t.Fatal(err)
	}
	if err := validateRoutes([]routeArg{}); err != nil {
		t.Fatal("[] is valid")
	}
	for _, r := range [][]routeArg{
		nil,
		{{Hostname: "App.example.com", Port: 1}},
		{{Hostname: "localhost", Port: 1}},
		{{Hostname: "a.example.com", Port: 0}},
		{{Hostname: "a.example.com", Port: 1, PathPrefix: &bad}},
		{{Hostname: "a.example.com", Port: 1, ClientIPFrom: &other}},
		{{Hostname: "a.example.com", Port: 1, NoStorePaths: []string{"evidence"}}},
	} {
		if validateRoutes(r) == nil {
			t.Fatalf("accepted %#v", r)
		}
	}
}

func TestHostsSummaryEdge(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{"items": []any{
		map[string]any{"name": "a", "status": "online", "access_level": "deploy", "edge": map[string]any{"enabled": true, "status": "applied"}},
		map[string]any{"name": "b", "status": "online", "access_level": "deploy", "edge": map[string]any{"enabled": false, "status": "off"}, "programs": map[string]any{"edge": map[string]any{"enabled": true}}},
		map[string]any{"name": "c", "status": "online", "access_level": "deploy"},
	}})
	text := summarizeHosts(payload, false)
	if !strings.Contains(text, "a online (deploy) (edge on, applied)") || !strings.Contains(text, "b online (deploy) (edge off)") || strings.Contains(text, "c online (deploy) (edge") {
		t.Fatalf("summary %q", text)
	}
}

// api-v1 v1.52: a hostname under a verified domain that nothing assigns yet
// is refused with the ids of the Assign row; the MCP server builds the
// console link from them, so a payload cannot steer the agent anywhere else.
func TestAssignLinkSentence(t *testing.T) {
	const domainID = "44444444-4444-4444-8444-444444444444"
	api := linkClient(t, "https://console.example")
	payload := func(over map[string]any) json.RawMessage {
		in := map[string]any{
			"hostname": "marketingos.example.com", "domain": "example.com", "domain_id": domainID, "org_id": lnOrg,
			"pattern": "marketingos", "name": "marketingos.example.com",
		}
		for k, v := range over {
			in[k] = v
		}
		raw, _ := json.Marshal(in)
		return raw
	}
	text := assignLinkSentence(api, payload(nil), lnProject)
	want := "https://console.example/orgs/" + lnOrg + "?domains.assign=" + domainID + "&domains.pattern=marketingos&domains.project=" + lnProject + "&tab=settings"
	for _, part := range []string{"marketingos.example.com is under verified domain example.com",
		"propose_setup with org_id " + lnOrg + ", project_id " + lnProject + ", domain_id " + domainID + " and domain_pattern marketingos", "Open: " + want} {
		if !strings.Contains(text, part) {
			t.Fatalf("sentence %q misses %q", text, part)
		}
	}
	// Without a console origin the sentence stays, with no link.
	if text := assignLinkSentence(linkClient(t, ""), payload(nil), lnProject); text == "" || strings.Contains(text, "Open:") {
		t.Fatalf("no origin %q", text)
	}
	// The domain itself and a narrower wildcard are patterns too.
	if text := assignLinkSentence(api, payload(map[string]any{"pattern": "@", "name": "example.com", "hostname": "example.com"}), lnProject); !strings.Contains(text, "domains.pattern=%40") {
		t.Fatalf("@ pattern %q", text)
	}
	for _, over := range []map[string]any{
		{"name": "other.example.com"},
		{"pattern": "a..b"},
		{"domain": "Example.com"},
		{"hostname": "localhost"},
		{"org_id": "not-a-uuid"},
		{"domain_id": "x"},
	} {
		if got := assignLinkSentence(api, payload(over), lnProject); got != "" {
			t.Fatalf("payload %#v gave %q", over, got)
		}
	}
	if assignLinkSentence(api, nil, lnProject) != "" || assignLinkSentence(api, json.RawMessage("null"), lnProject) != "" {
		t.Fatal("empty payload")
	}
}

// The assign_domain readiness fix keeps only its ids and pattern, and
// check_readiness turns them into the Assign link.
func TestAssignDomainFix(t *testing.T) {
	const domainID = "44444444-4444-4444-8444-444444444444"
	fix := projectFix(map[string]any{"action": "assign_domain", "org_id": lnOrg, "domain_id": domainID, "pattern": "app", "name": "app.example.com", "set": "dropped", "url": "javascript:x"})
	if fix["name"] != "app.example.com" || fix["pattern"] != "app" || fix["domain_id"] != domainID || fix["set"] != nil || fix["url"] != nil {
		t.Fatalf("fix %#v", fix)
	}
	link := fixURL(linkClient(t, "https://console.example"), fix, lnProject)
	if link != "https://console.example/orgs/"+lnOrg+"?domains.assign="+domainID+"&domains.pattern=app&domains.project="+lnProject+"&tab=settings" {
		t.Fatalf("link %q", link)
	}
	if step := nextStep(fix, lnProject, "serve", ""); !strings.Contains(step, "app.example.com") || !strings.Contains(step, "domain_id "+domainID+" and domain_pattern app") {
		t.Fatalf("next step %q", step)
	}
	bad := projectFix(map[string]any{"action": "assign_domain", "org_id": lnOrg, "domain_id": domainID, "pattern": "**", "name": "not a name"})
	if bad["pattern"] != nil || bad["name"] != nil || fixURL(linkClient(t, "https://console.example"), bad, lnProject) != "" {
		t.Fatalf("bad fix %#v", bad)
	}
}

// DD 3g3q: before a project's first route, list_routes links the org's
// Domains page, where an org owner or admin verifies and assigns a first
// domain. With routes, or when the project cannot be read, no link.
func TestListRoutesDomainsLink(t *testing.T) {
	const domains = "https://console.example/orgs/" + lnOrg + "?tab=settings#domains"
	list := func(t *testing.T, routes, project string) (string, map[string]any) {
		t.Helper()
		fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/v1/projects/" + lnProject + "/routes":
				_, _ = io.WriteString(w, `{"code":"ok","msg":"ok","payload":{"items":`+routes+`}}`)
			case "/v1/projects/" + lnProject:
				if project == "" {
					w.WriteHeader(http.StatusNotFound)
					_, _ = io.WriteString(w, `{"code":"not_found","msg":"project not found"}`)
					return
				}
				_, _ = io.WriteString(w, `{"code":"ok","msg":"ok","payload":`+project+`}`)
			default:
				t.Errorf("unexpected %s", r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(fake.Close)
		api, err := apiclient.New(fake.URL, false)
		if err != nil {
			t.Fatal(err)
		}
		api.SetConsoleOrigin("https://console.example")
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
		res, text, structured := callVR(t, cs, "list_routes", map[string]any{"project_id": lnProject})
		if res.IsError {
			t.Fatalf("error: %s", text)
		}
		return text, structured
	}
	project := `{"id":"` + lnProject + `","name":"Tutored Ops","org_id":"` + lnOrg + `"}`

	text, got := list(t, `[]`, project)
	if got["console_url"] != domains || !strings.Contains(text, "0 routes") || !strings.Contains(text, "Domains page") || !strings.Contains(text, "list_domains") {
		t.Fatalf("no routes: %q %v", text, got["console_url"])
	}

	text, got = list(t, `[{"entry":"web","hostname":"app.example.com","path_prefix":"/","port":8080,"state":"live"}]`, project)
	if _, ok := got["console_url"]; ok || strings.Contains(text, "Domains page") {
		t.Fatalf("routes set: %q %v", text, got["console_url"])
	}

	text, got = list(t, `[]`, "")
	if _, ok := got["console_url"]; ok || !strings.Contains(text, "0 routes") {
		t.Fatalf("project unreadable: %q %v", text, got["console_url"])
	}
}

// DD dcae: set_routes refused for a hostname under no verified domain ends
// with the next tool (DD bwyg) and the person's link: the Add domain form
// with the name filled in, or the Domains page when the domain is added but
// not verified.
func TestSetRoutesDomainStep(t *testing.T) {
	const (
		host   = "ops-mcp.example.com"
		noDom  = host + " is not under a verified domain assigned to this project"
		page   = "https://console.example/orgs/" + lnOrg + "?tab=settings#domains"
		add    = "https://console.example/orgs/" + lnOrg + "?domains.add=" + host + "&tab=settings#domains"
		orgRow = `{"id":"` + lnProject + `","org_id":"` + lnOrg + `"}`
	)
	domain := func(name, status string) string {
		return domainJSON(ldPending, name, status, "_deploybot."+name, ldToken, "null", "[]")
	}
	for name, tc := range map[string]struct {
		origin, msg, project, domains string
		want                          []string
		not                           string
	}{
		"no domain":         {"https://console.example", noDom, orgRow, `[]`, []string{noDom, "Call add_domain with org_id " + lnOrg, "verify_domain", "Open: " + add}, ""},
		"other domain":      {"https://console.example", noDom, orgRow, "[" + domain("other.com", "pending") + "," + domain("mcp.example.com", "pending") + "]", []string{"Open: " + add}, "not verified"},
		"pending":           {"https://console.example", noDom, orgRow, "[" + domain(host, "pending") + "]", []string{"Domain " + host + " (org_id " + lnOrg + ", domain_id " + ldPending + ") is added but not verified", "call verify_domain", "click Verify", "Open: " + page}, "domains.add"},
		"lapsed parent":     {"https://console.example", noDom, orgRow, "[" + domain("example.com", "lapsed") + "]", []string{"Domain example.com (org_id " + lnOrg + ", domain_id " + ldPending + ") is added but not verified", "Open: " + page}, "domains.add"},
		"not an org admin":  {"https://console.example", noDom, orgRow, "", []string{"org owner or admin", "Open: " + add}, ""},
		"lapsed, assigned":  {"https://console.example", "domain example.com has lapsed; verify it again before adding routes under it", orgRow, `[]`, []string{"list_domains with org_id " + lnOrg, "call verify_domain", "click Verify", "Open: " + page}, "domains.add"},
		"no console origin": {"", noDom, orgRow, `[]`, []string{noDom, "org owner or admin"}, "Open:"},
		"bad org id":        {"https://console.example", noDom, `{"org_id":"../x"}`, `[]`, []string{noDom}, "Open:"},
		"other refusal":     {"https://console.example", "port 80 is below 1024", orgRow, `[]`, []string{"port 80 is below 1024"}, "Open:"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				ok := func(payload string) { _, _ = io.WriteString(w, `{"code":"ok","msg":"ok","payload":`+payload+`}`) }
				switch r.Method + " " + r.URL.Path {
				case "PUT /v1/projects/" + lnProject + "/catalog/mcp/routes":
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"code":"bad_request","msg":"`+tc.msg+`"}`)
				case "GET /v1/projects/" + lnProject:
					ok(tc.project)
				case "GET /v1/orgs/" + lnOrg + "/domains":
					if tc.domains == "" {
						w.WriteHeader(http.StatusForbidden)
						_, _ = io.WriteString(w, `{"code":"forbidden","msg":"forbidden"}`)
						return
					}
					ok(`{"items":` + tc.domains + `}`)
				default:
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
				}
			}))
			t.Cleanup(fake.Close)
			cs := toolSession(t, fake.URL, tc.origin)
			res, text, _ := callVR(t, cs, "set_routes", map[string]any{
				"project_id": lnProject, "entry": "mcp", "idempotency_key": "k1",
				"routes": []any{map[string]any{"hostname": host, "port": 8080}},
			})
			if !res.IsError {
				t.Fatalf("not refused: %s", text)
			}
			for _, part := range tc.want {
				if !strings.Contains(text, part) {
					t.Fatalf("%q misses %q", text, part)
				}
			}
			if tc.not != "" && strings.Contains(text, tc.not) {
				t.Fatalf("%q has %q", text, tc.not)
			}
		})
	}
}
