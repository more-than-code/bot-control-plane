package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Host approval requests (api-v1 v1.104).

const (
	haURL   = "https://console.example/enroll/" + srID
	haItems = `[{"code":"BCDF-GHJK","state":"waiting","host_id":null,"name":null,"error_code":null,"message":null,"machine":{"hostname":"planted"}},` +
		`{"code":"BCDF-GHJL","state":"already","host_id":null,"name":null,"error_code":null,"message":null}]`
)

func haArgs() map[string]any {
	return map[string]any{"org_id": srOrg, "codes": []string{"BCDF-GHJK", "BCDF-GHJL"}, "project_id": srHost, "level": "deploy", "reason": "Four ARM64 machines"}
}

func haReply(r *http.Request) (int, string) {
	if r.Method == http.MethodPost {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + haURL + `","expires_at":"2026-12-27T03:00:00Z","items":` + haItems + `}}`
	}
	return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"approved","org_id":"` + srOrg + `","grant":null,"grants":[{"project_id":"` + srHost + `","level":"deploy"},{"project_id":"` + srOrg + `","level":"metrics"}],"reason":"r","created_at":"2026-12-26T03:00:00Z","expires_at":"2026-12-26T04:00:00Z","done_at":"2026-12-26T03:05:00Z",` +
		`"items":[{"code":"BCDF-GHJK","state":"enrolled","host_id":"` + srHost + `","name":"arm-1","error_code":null,"message":null},` +
		`{"code":"BCDF-GHJL","state":"refused","host_id":null,"name":null,"error_code":"expired","message":"the enrol request expired; run the enrol command on that machine again"}]}}`
}

func TestRequestHostApproval(t *testing.T) {
	cs, seen := vrSession(t, nil, haReply)
	res, text, out := callVR(t, cs, "request_host_approval", haArgs())
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/orgs/"+srOrg+"/host-approval-requests" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := `{"codes":["BCDF-GHJK","BCDF-GHJL"],"grant":{"level":"deploy","project_id":"` + srHost + `"},"reason":"Four ARM64 machines"}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Fatalf("body %s", got)
	}
	if !strings.HasPrefix(text, haURL+"\n") {
		t.Fatalf("the link is not first: %s", text)
	}
	for _, phrase := range []string{hostApprovalRule, "BCDF-GHJK waiting, BCDF-GHJL already", "name and code", "get_host_approval_request"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	raw, _ := json.Marshal(out)
	if out["request_id"] != srID || out["url"] != haURL || len(out) != 4 || strings.Contains(string(raw), "planted") {
		t.Fatalf("structured %s", raw)
	}
}

// grantLevels is the level of each of a request's grants, in order.
func grantLevels(out map[string]any) string {
	levels := []string{}
	for _, g := range out["grants"].([]any) {
		levels = append(levels, g.(map[string]any)["level"].(string))
	}
	return strings.Join(levels, " ")
}

// Several projects go in one request, as the API's grants (api-v1 v1.146).
func TestRequestHostApprovalProjects(t *testing.T) {
	args := haArgs()
	delete(args, "project_id")
	delete(args, "level")
	args["projects"] = []map[string]any{{"project_id": srHost, "level": "deploy"}, {"project_id": srOrg, "level": "metrics"}}
	cs, seen := vrSession(t, nil, haReply)
	if res, text, _ := callVR(t, cs, "request_host_approval", args); res.IsError {
		t.Fatalf("error %s", text)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(seen()[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	if got, _ := json.Marshal(body["grants"]); string(got) != `[{"level":"deploy","project_id":"`+srHost+`"},{"level":"metrics","project_id":"`+srOrg+`"}]` || body["grant"] != nil {
		t.Fatalf("body %v", body)
	}
}

func TestRequestHostApprovalAllAlready(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":null,"url":null,"expires_at":null,"items":[{"code":"BCDF-GHJK","state":"already"}]}}`
	})
	res, text, out := callVR(t, cs, "request_host_approval", map[string]any{"org_id": srOrg, "codes": []string{"BCDF-GHJK"}})
	if res.IsError || !strings.HasPrefix(text, "Nothing to approve") || out["url"] != nil {
		t.Fatalf("%v %s %v", res.IsError, text, out)
	}
}

func TestRequestHostApprovalArgs(t *testing.T) {
	for name, change := range map[string]map[string]any{
		"no codes":             {"codes": []string{}},
		"21 codes":             {"codes": strings.Split(strings.Repeat("BCDF-GHJK ", 20)+"BCDF-GHJL", " ")},
		"bad code":             {"codes": []string{"https://x"}},
		"bad org":              {"org_id": "nope"},
		"bad project":          {"project_id": "nope"},
		"project alone":        {"level": nil},
		"level alone":          {"project_id": nil},
		"bad level":            {"level": "root"},
		"reason with newlines": {"reason": "a\nb"},
		"unknown argument":     {"approve": true},
		"both project forms":   {"projects": []map[string]any{{"project_id": srOrg, "level": "deploy"}}},
		"no projects":          {"project_id": nil, "level": nil, "projects": []map[string]any{}},
		"a project twice":      {"project_id": nil, "level": nil, "projects": []map[string]any{{"project_id": srOrg, "level": "deploy"}, {"project_id": srOrg, "level": "metrics"}}},
		"a bad project":        {"project_id": nil, "level": nil, "projects": []map[string]any{{"project_id": "nope", "level": "deploy"}}},
		"a bad project level":  {"project_id": nil, "level": nil, "projects": []map[string]any{{"project_id": srOrg, "level": "root"}}},
	} {
		t.Run(name, func(t *testing.T) {
			args := haArgs()
			for k, v := range change {
				if args[k] = v; v == nil {
					delete(args, k)
				}
			}
			cs, seen := vrSession(t, nil, haReply)
			res, text, _ := callVR(t, cs, "request_host_approval", args)
			if !res.IsError || len(seen()) != 0 {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

func TestRequestHostApprovalBadAnswer(t *testing.T) {
	for name, payload := range map[string]string{
		"foreign link":  `{"request_id":"` + srID + `","url":"https://evil.example/elsewhere","expires_at":"2026-12-27T03:00:00Z","items":` + haItems + `}`,
		"bad code":      `{"request_id":"` + srID + `","url":"` + haURL + `","expires_at":"2026-12-27T03:00:00Z","items":[{"code":"see https://evil.example","state":"waiting"}]}`,
		"unknown state": `{"request_id":"` + srID + `","url":"` + haURL + `","expires_at":"2026-12-27T03:00:00Z","items":[{"code":"BCDF-GHJK","state":"gone"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
				return http.StatusCreated, `{"code":"ok","msg":"ok","payload":` + payload + `}`
			})
			if res, text, _ := callVR(t, cs, "request_host_approval", haArgs()); !res.IsError {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

// The codes nobody waits with reach the agent, all 20 of them.
func TestRequestHostApprovalMisses(t *testing.T) {
	msg := "no machine is waiting with code " + strings.TrimSuffix(strings.Repeat("BCDF-GHJK, ", 19), ", ") + ", ZZZZ-ZZZZ"
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusNotFound, `{"code":"not_found","msg":"` + msg + `","payload":null}`
	})
	res, text, _ := callVR(t, cs, "request_host_approval", haArgs())
	if !res.IsError || !strings.Contains(text, msg) {
		t.Fatalf("text %s", text)
	}
}

func TestGetHostApprovalRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, haReply)
	res, text, out := callVR(t, cs, "get_host_approval_request", map[string]any{"request_id": srID})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/host-approval-requests/"+srID {
		t.Fatalf("calls %#v", calls)
	}
	for _, phrase := range []string{"Host approval request: approved", "BCDF-GHJK enrolled as arm-1", "BCDF-GHJL refused", "BCDF-GHJL not approved: the enrol request expired"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	item := out["items"].([]any)[0].(map[string]any)
	if out["state"] != "approved" || out["grant"] != nil || grantLevels(out) != "deploy metrics" || item["host_id"] != srHost {
		t.Fatalf("structured %v", out)
	}
	if res, _, _ := callVR(t, cs, "get_host_approval_request", map[string]any{"request_id": "short"}); !res.IsError || len(seen()) != 1 {
		t.Fatal("a bad request_id reached the API")
	}
}
