package tools

import (
	"encoding/json"
	"net/http"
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
		"bad level":            {"org_id": srOrg, "project_name": "X", "host_id": srHost, "access": "admin"},
		"domain without name":  {"org_id": srOrg, "project_name": "X", "domain_id": srDom},
		"too many images":      {"org_id": srOrg, "project_name": "X", "host_id": srHost, "images": []string{"a/a", "a/b", "a/c", "a/d", "a/e", "a/f", "a/g", "a/h", "a/i"}},
		"reason with newlines": {"org_id": srOrg, "project_name": "X", "reason": "a\nb"},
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
