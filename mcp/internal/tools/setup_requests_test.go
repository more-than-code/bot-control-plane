package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Setup requests (api-v1 v1.76).

const (
	srID   = "Abcdefghijklmnopqrstuvwxyz0123456789_-ABCDE"
	srURL  = "https://console.example/setup/" + srID
	srOrg  = "22222222-2222-4222-8222-222222222222"
	srHost = "33333333-3333-4333-8333-333333333333"
	srDom  = "44444444-4444-4444-8444-444444444444"
)

var srArgs = map[string]any{
	"org_id": srOrg, "project_name": "Tutored Ops", "host_id": srHost, "access": "deploy",
	"images": []string{"ghcr.io/binartist/ttd-ops"}, "allow_project": true,
	"domain_id": srDom, "domain_pattern": "ops", "reason": "Deploy Tutored Ops",
}

const srSteps = `[{"step":"create_project","state":"proposed","error_code":null,"message":null,"detail":{"slug":"tutored-ops"}},` +
	`{"step":"host_access","state":"proposed","error_code":null,"message":null,"detail":{"level":"deploy"}},` +
	`{"step":"domain","state":"proposed","error_code":null,"message":null,"detail":{"domain_id":"` + srDom + `","pattern":"ops"}},` +
	`{"step":"host_policy","state":"proposed","error_code":null,"message":null,"detail":{"project":"tutored-ops","images":["ghcr.io/binartist/ttd-ops"],"edge":false,"planted":"x"}}]`

func srReply(r *http.Request) (int, string) {
	if r.Method == http.MethodPost {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + srURL + `","expires_at":"2026-12-14T23:00:00Z","steps":` + srSteps + `}}`
	}
	return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"pending","org_id":"` + srOrg + `","project_id":"` + vrProject + `","project_name":"Tutored Ops","host_id":"` + srHost + `","reason":"r","created_at":"2026-12-13T23:00:00Z","expires_at":"2026-12-14T23:00:00Z","done_at":null,` +
		`"steps":[{"step":"create_project","state":"done","error_code":null,"message":null,"detail":{"slug":"tutored-ops"}},` +
		`{"step":"host_policy","state":"needs_root","error_code":null,"message":"the root must allow it","detail":{"project":"tutored-ops","images":[],"edge":false,"snippet":"# add\nprojects = [\"tutored-ops\"]\n"}}]}}`
}

func TestProposeSetup(t *testing.T) {
	cs, seen := vrSession(t, nil, srReply)
	res, text, out := callVR(t, cs, "propose_setup", srArgs)
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/orgs/"+srOrg+"/setup-requests" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := `{"access":"deploy","domain":{"domain_id":"` + srDom + `","pattern":"ops"},"host_id":"` + srHost + `","policy":{"edge":false,"images":["ghcr.io/binartist/ttd-ops"],"project":true},"project":{"name":"Tutored Ops"},"reason":"Deploy Tutored Ops"}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Fatalf("body %s", got)
	}
	if !strings.HasPrefix(text, srURL+"\n") {
		t.Fatalf("the link is not first: %s", text)
	}
	for _, phrase := range []string{setupRule, "create_project proposed", "host_policy proposed", "get_setup_request"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	if out["request_id"] != srID || out["url"] != srURL || len(out) != 4 {
		t.Fatalf("structured %v", out)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "planted") {
		t.Fatalf("detail not allowlisted: %s", raw)
	}
}

func TestProposeSetupAllAlready(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":null,"url":null,"expires_at":null,"steps":[{"step":"host_access","state":"already","error_code":null,"message":null,"detail":{"level":"deploy"}}]}}`
	})
	res, text, out := callVR(t, cs, "propose_setup", map[string]any{"org_id": srOrg, "project_id": vrProject, "host_id": srHost, "access": "deploy"})
	if res.IsError || !strings.HasPrefix(text, "Nothing to set up") || out["url"] != nil {
		t.Fatalf("%v %s %v", res.IsError, text, out)
	}
}

func TestProposeSetupArgs(t *testing.T) {
	cases := map[string]map[string]any{
		"no project":           {"org_id": srOrg, "host_id": srHost, "access": "deploy"},
		"both project fields":  {"org_id": srOrg, "project_id": vrProject, "project_name": "X"},
		"bad org":              {"org_id": "nope", "project_name": "X"},
		"access without host":  {"org_id": srOrg, "project_name": "X", "access": "deploy"},
		"images without host":  {"org_id": srOrg, "project_name": "X", "images": []string{"ghcr.io/o/n"}},
		"edge_on without host": {"org_id": srOrg, "project_name": "X", "edge_on": true},
		"bad level":            {"org_id": srOrg, "project_name": "X", "host_id": srHost, "access": "admin"},
		"domain without name":  {"org_id": srOrg, "project_name": "X", "domain_id": srDom},
		"too many images":      {"org_id": srOrg, "project_name": "X", "host_id": srHost, "images": []string{"a/a", "a/b", "a/c", "a/d", "a/e", "a/f", "a/g", "a/h", "a/i"}},
		"reason with newlines": {"org_id": srOrg, "project_name": "X", "reason": "a\nb"},
		"projects and name":    {"org_id": srOrg, "project_name": "X", "projects": []any{map[string]any{"project_name": "Y"}}},
		"empty projects":       {"org_id": srOrg, "projects": []any{}},
		"17 projects":          {"org_id": srOrg, "projects": srProjects(17, "")},
		"entry with both":      {"org_id": srOrg, "projects": []any{map[string]any{"project_name": "Y", "project_id": vrProject}}},
		"shared pattern":       {"org_id": srOrg, "projects": srProjects(2, ""), "domain_id": srDom, "domain_pattern": "x"},
		"domain, no patterns":  {"org_id": srOrg, "projects": srProjects(2, ""), "domain_id": srDom},
		"patterns, no domain":  {"org_id": srOrg, "projects": srProjects(2, "s")},
		"host_id and host_ids": {"org_id": srOrg, "project_name": "X", "host_id": srHost, "host_ids": []string{srHost}, "access": "deploy"},
		"no hosts":             {"org_id": srOrg, "project_name": "X", "host_ids": []string{}, "access": "deploy"},
		"17 hosts":             {"org_id": srOrg, "project_name": "X", "host_ids": slices.Repeat([]string{srHost}, 17), "access": "deploy"},
		"bad host in the list": {"org_id": srOrg, "project_name": "X", "host_ids": []string{srHost, "arm-1"}, "access": "deploy"},
		"unknown argument":     {"org_id": srOrg, "project_name": "X", "remove": true},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			cs, seen := vrSession(t, nil, srReply)
			res, text, _ := callVR(t, cs, "propose_setup", args)
			if !res.IsError || len(seen()) != 0 {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

func TestProposeSetupBadLink(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"https://evil.example/elsewhere","expires_at":"2026-12-14T23:00:00Z","steps":` + srSteps + `}}`
	})
	if res, text, _ := callVR(t, cs, "propose_setup", srArgs); !res.IsError {
		t.Fatalf("accepted a foreign link: %s", text)
	}
}

func TestGetSetupRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, srReply)
	res, text, out := callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/setup-requests/"+srID {
		t.Fatalf("calls %#v", calls)
	}
	for _, phrase := range []string{"Setup request: pending", "create_project done", "host_policy needs_root", "runner.toml"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	if out["project_id"] != vrProject || out["state"] != "pending" {
		t.Fatalf("structured %v", out)
	}
	if _, ok := out["reason"]; ok {
		t.Fatalf("reason passed on: %v", out)
	}
	steps := out["steps"].([]any)
	snippet := steps[1].(map[string]any)["detail"].(map[string]any)["snippet"].(string)
	if !strings.Contains(snippet, "\nprojects = [\"tutored-ops\"]") {
		t.Fatalf("snippet %q", snippet)
	}
	if res, _, _ := callVR(t, cs, "get_setup_request", map[string]any{"request_id": "short"}); !res.IsError {
		t.Fatal("accepted a bad id")
	}
}

// srProjects is n new projects; each has a domain pattern when prefix is set.
func srProjects(n int, prefix string) []any {
	out := make([]any, n)
	for i := range out {
		letter := string(rune('a' + i))
		p := map[string]any{"project_name": "Demo " + letter}
		if prefix != "" {
			p["domain_pattern"] = prefix + letter
		}
		out[i] = p
	}
	return out
}

// Several projects in one link (api-v1 v1.100).
func TestProposeSetupSeveral(t *testing.T) {
	const steps = `[{"id":"create_project:demo-a","step":"create_project","project":"demo-a","state":"proposed","error_code":null,"message":null,"detail":{"slug":"demo-a"}},` +
		`{"id":"host_policy","step":"host_policy","project":null,"state":"proposed","error_code":null,"message":null,"detail":{"project":null,"projects":["demo-a","web"],"images":[],"edge":true}}]`
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		if r.Method == http.MethodPost {
			return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + srURL + `","expires_at":"2026-12-14T23:00:00Z","steps":` + steps + `}}`
		}
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"pending","org_id":"` + srOrg + `","project_id":null,"project_name":"","projects":[{"key":"demo-a","project_id":null,"name":"Demo a","slug":"demo-a"},{"key":"web","project_id":"` + vrProject + `","name":"Web","slug":"web"}],"host_id":"` + srHost + `","reason":"","created_at":"2026-12-13T23:00:00Z","expires_at":"2026-12-14T23:00:00Z","done_at":null,"steps":` + steps + `}}`
	})
	res, text, out := callVR(t, cs, "propose_setup", map[string]any{
		"org_id": srOrg, "host_id": srHost, "access": "deploy", "allow_project": true, "edge": true, "domain_id": srDom,
		"projects": []any{map[string]any{"project_name": "Demo a", "domain_pattern": "a"}, map[string]any{"project_id": vrProject}},
	})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(seen()[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := `{"access":"deploy","domain":{"domain_id":"` + srDom + `"},"host_id":"` + srHost + `","policy":{"edge":true,"images":[],"project":true},"projects":[{"domain":{"pattern":"a"},"name":"Demo a"},{"id":"` + vrProject + `"}]}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Fatalf("body %s", got)
	}
	if !strings.Contains(text, "create_project:demo-a proposed, host_policy proposed") {
		t.Fatalf("text %s", text)
	}
	raw, _ := json.Marshal(out["steps"])
	if !strings.Contains(string(raw), `"id":"create_project:demo-a"`) || !strings.Contains(string(raw), `"projects":["demo-a","web"]`) {
		t.Fatalf("steps %s", raw)
	}
	res, text, out = callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if raw, _ := json.Marshal(out["projects"]); string(raw) != `[{"key":"demo-a","name":"Demo a","project_id":null,"slug":"demo-a"},{"key":"web","name":"Web","project_id":"`+vrProject+`","slug":"web"}]` {
		t.Fatalf("projects %s", raw)
	}
}

// Several hosts in one link (api-v1 v1.105).
func TestProposeSetupHosts(t *testing.T) {
	const arm = "9f0d6c1e-3a52-4c0a-9a53-0c7b1f0e5a02"
	const steps = `[{"id":"host_access@` + srHost + `","step":"host_access","project":"web","host":"` + srHost + `","state":"done","error_code":null,"message":null,"detail":{"level":"deploy"}},` +
		`{"id":"host_access@` + arm + `","step":"host_access","project":"web","host":"` + arm + `","state":"failed","error_code":"not_found","message":"this host was removed","detail":{"level":"deploy"}}]`
	hostsJSON := `[{"host_id":"` + srHost + `","name":"arm-1"},{"host_id":"` + arm + `","name":"arm-2"}]`
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		if r.Method == http.MethodPost {
			return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + srURL + `","expires_at":"2026-12-14T23:00:00Z","steps":` + steps + `}}`
		}
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"pending","org_id":"` + srOrg + `","project_id":"` + vrProject + `","project_name":"Web","projects":[],"host_id":null,"hosts":` + hostsJSON + `,"reason":"","created_at":"2026-12-13T23:00:00Z","expires_at":"2026-12-14T23:00:00Z","done_at":null,"steps":` + steps + `}}`
	})
	res, text, _ := callVR(t, cs, "propose_setup", map[string]any{"org_id": srOrg, "project_id": vrProject, "host_ids": []string{srHost, arm}, "access": "deploy"})
	if res.IsError || !strings.HasPrefix(text, srURL+"\n") {
		t.Fatalf("propose %s", text)
	}
	if got, want := seen()[0].Body, `{"access":"deploy","hosts":["`+srHost+`","`+arm+`"],"project":{"id":"`+vrProject+`"}}`; got != want {
		t.Fatalf("body %s", got)
	}
	res, text, out := callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID})
	if res.IsError || !strings.Contains(text, "host_access@"+arm+" failed: this host was removed") {
		t.Fatalf("get %s", text)
	}
	if raw, _ := json.Marshal(out["hosts"]); string(raw) != hostsJSON {
		t.Fatalf("hosts %s", raw)
	}
	if st := out["steps"].([]any)[1].(map[string]any); st["host"] != arm || out["host_id"] != nil {
		t.Fatalf("structured %v", out)
	}
	// A request with one host has no hosts field, as before.
	cs, _ = vrSession(t, nil, srReply)
	_, _, out = callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID})
	if _, has := out["hosts"]; has {
		t.Fatalf("hosts for one host: %v", out)
	}
}

func TestProposeSetupDescriptionNamesHosts(t *testing.T) {
	cs, _ := vrSession(t, nil, srReply)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "propose_setup" && !strings.Contains(tool.Description, "For the same access or policy on several hosts, pass host_ids") {
			t.Fatalf("description %s", tool.Description)
		}
	}
}

// The host's edge in the same link (api-v1 v1.111).
func TestProposeSetupEdgeOn(t *testing.T) {
	edgeStep := func(state, edge string) string {
		return `[{"step":"host_edge","state":"` + state + `","error_code":null,"message":null,"detail":{"edge":` + edge + `,"planted":"x"}}]`
	}
	reply := func(state, edge string) func(*http.Request) (int, string) {
		return func(r *http.Request) (int, string) {
			if r.Method == http.MethodPost {
				return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + srURL + `","expires_at":"2026-12-28T23:00:00Z","steps":` + edgeStep(state, edge) + `}}`
			}
			return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"approved","org_id":"` + srOrg + `","project_id":"` + vrProject + `","project_name":"Web","host_id":"` + srHost + `","reason":"","created_at":"2026-12-27T23:00:00Z","expires_at":"2026-12-28T23:00:00Z","done_at":null,"steps":` + edgeStep(state, edge) + `}}`
		}
	}
	cs, seen := vrSession(t, nil, reply("proposed", `{"enabled":false,"status":"off","detail":null}`))
	res, text, _ := callVR(t, cs, "propose_setup", map[string]any{"org_id": srOrg, "project_id": vrProject, "host_id": srHost, "edge_on": true})
	if res.IsError || !strings.HasPrefix(text, srURL+"\n") {
		t.Fatalf("propose %s", text)
	}
	if got, want := seen()[0].Body, `{"edge_on":true,"host_id":"`+srHost+`","project":{"id":"`+vrProject+`"}}`; got != want {
		t.Fatalf("body %s", got)
	}

	for _, tc := range []struct{ name, state, edge, want string }{
		{"applied", "done", `{"enabled":true,"status":"applied","detail":null}`, "host_edge: the edge is on and serves the host's addresses."},
		{"waiting", "done", `{"enabled":true,"status":"pending","detail":"waiting for the host to load its new policy"}`, "has not started it yet: waiting for the host to load its new policy."},
		{"error", "done", `{"enabled":true,"status":"error","detail":"port 443 is in use on the host"}`, "could not start the edge: port 443 is in use on the host."},
		{"off again", "done", `{"enabled":false,"status":"off","detail":null}`, "the edge is off now."},
		{"host gone", "done", `null`, "Steps: host_edge done."},
		{"skipped", "skipped", `{"enabled":false,"status":"off","detail":null}`, "Steps: host_edge skipped."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, _ := vrSession(t, nil, reply(tc.state, tc.edge))
			res, text, out := callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID})
			if res.IsError || !strings.Contains(text, tc.want) {
				t.Fatalf("text %s", text)
			}
			if tc.state == "skipped" && strings.Contains(text, "the edge is") {
				t.Fatalf("a skipped step names the edge's state: %s", text)
			}
			got, _ := json.Marshal(out["steps"].([]any)[0].(map[string]any)["detail"])
			var gotDetail, wantDetail any
			_ = json.Unmarshal(got, &gotDetail)
			_ = json.Unmarshal([]byte(`{"edge":`+tc.edge+`}`), &wantDetail)
			if !reflect.DeepEqual(gotDetail, wantDetail) {
				t.Fatalf("detail %s", got)
			}
		})
	}
	for _, bad := range []string{`{"enabled":true,"status":"on"}`, `{"status":"applied"}`} {
		cs, _ := vrSession(t, nil, reply("done", bad))
		if res, text, _ := callVR(t, cs, "get_setup_request", map[string]any{"request_id": srID}); !res.IsError {
			t.Fatalf("accepted %s: %s", bad, text)
		}
	}
}

// The edge fixes ask for both in one call, also on a host whose root has to
// allow the edge.
func TestReadinessEdgeFixesNameEdgeOn(t *testing.T) {
	for _, action := range []string{"allow_edge", "turn_on_edge"} {
		for _, managed := range []any{true, false, nil} {
			fix := map[string]any{"action": action, "host_id": srHost, "managed": managed}
			out := setupStep(fix, setupCalls([]map[string]any{fix}, []bool{true}, vrProject, func() string { return "" })[0], vrProject, "web")
			if !strings.Contains(out, "call propose_setup with org_id (the project's, from list_projects)") || !strings.Contains(out, "and edge_on true") {
				t.Errorf("%s managed=%v: %s", action, managed, out)
			}
		}
	}
}
