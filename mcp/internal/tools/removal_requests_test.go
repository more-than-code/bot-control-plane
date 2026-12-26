package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Removal requests (api-v1 v1.101).

const (
	rrURL   = "https://console.example/remove/" + srID
	rrHost2 = "55555555-5555-4555-8555-555555555555"
	rrItems = `[{"kind":"host","id":"` + srHost + `","name":"deploybot-alma","state":"proposed","error_code":null,"message":null,"planted":"x"},` +
		`{"kind":"host","id":"` + rrHost2 + `","name":"deploybot-suse","state":"already","error_code":null,"message":null}]`
)

var rrArgs = map[string]any{"org_id": srOrg, "host_ids": []string{srHost, rrHost2}, "reason": "Install tests are over"}

func rrReply(r *http.Request) (int, string) {
	if r.Method == http.MethodPost {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + srID + `","url":"` + rrURL + `","expires_at":"2026-12-27T03:00:00Z","items":` + rrItems + `}}`
	}
	return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"approved","org_id":"` + srOrg + `","reason":"r","created_at":"2026-12-26T03:00:00Z","expires_at":"2026-12-27T03:00:00Z","done_at":"2026-12-26T03:05:00Z",` +
		`"items":[{"kind":"host","id":"` + srHost + `","name":"deploybot-alma","state":"done","error_code":null,"message":null},` +
		`{"kind":"host","id":"` + rrHost2 + `","name":"deploybot-suse","state":"refused","error_code":"online","message":"deploybot-suse is online; remove it on its own page"}]}}`
}

func TestRequestRemoval(t *testing.T) {
	cs, seen := vrSession(t, nil, rrReply)
	res, text, out := callVR(t, cs, "request_removal", rrArgs)
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/orgs/"+srOrg+"/removal-requests" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := `{"items":[{"id":"` + srHost + `","kind":"host"},{"id":"` + rrHost2 + `","kind":"host"}],"reason":"Install tests are over"}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Fatalf("body %s", got)
	}
	if !strings.HasPrefix(text, rrURL+"\n") {
		t.Fatalf("the link is not first: %s", text)
	}
	for _, phrase := range []string{removalRule, "deploybot-alma proposed, deploybot-suse already", "get_removal_request"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	raw, _ := json.Marshal(out)
	if out["request_id"] != srID || out["url"] != rrURL || len(out) != 4 || strings.Contains(string(raw), "planted") {
		t.Fatalf("structured %s", raw)
	}
}

func TestRequestRemovalAllAlready(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":null,"url":null,"expires_at":null,"items":[{"kind":"host","id":"` + srHost + `","name":"old","state":"already","error_code":null,"message":null}]}}`
	})
	res, text, out := callVR(t, cs, "request_removal", map[string]any{"org_id": srOrg, "host_ids": []string{srHost}})
	if res.IsError || !strings.HasPrefix(text, "Nothing to remove") || out["url"] != nil {
		t.Fatalf("%v %s %v", res.IsError, text, out)
	}
}

func TestRequestRemovalArgs(t *testing.T) {
	many := make([]string, 21)
	for i := range many {
		many[i] = srHost
	}
	for name, args := range map[string]map[string]any{
		"no hosts":             {"org_id": srOrg, "host_ids": []string{}},
		"hosts missing":        {"org_id": srOrg},
		"21 hosts":             {"org_id": srOrg, "host_ids": many},
		"bad host":             {"org_id": srOrg, "host_ids": []string{"nope"}},
		"bad org":              {"org_id": "nope", "host_ids": []string{srHost}},
		"reason with newlines": {"org_id": srOrg, "host_ids": []string{srHost}, "reason": "a\nb"},
		"unknown argument":     {"org_id": srOrg, "host_ids": []string{srHost}, "force": true},
	} {
		t.Run(name, func(t *testing.T) {
			cs, seen := vrSession(t, nil, rrReply)
			res, text, _ := callVR(t, cs, "request_removal", args)
			if !res.IsError || len(seen()) != 0 {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

func TestRequestRemovalBadAnswer(t *testing.T) {
	for name, payload := range map[string]string{
		"foreign link":  `{"request_id":"` + srID + `","url":"https://evil.example/elsewhere","expires_at":"2026-12-27T03:00:00Z","items":` + rrItems + `}`,
		"unknown kind":  `{"request_id":"` + srID + `","url":"` + rrURL + `","expires_at":"2026-12-27T03:00:00Z","items":[{"kind":"org","id":"` + srHost + `","name":"x","state":"proposed"}]}`,
		"unknown state": `{"request_id":"` + srID + `","url":"` + rrURL + `","expires_at":"2026-12-27T03:00:00Z","items":[{"kind":"host","id":"` + srHost + `","name":"x","state":"gone"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
				return http.StatusCreated, `{"code":"ok","msg":"ok","payload":` + payload + `}`
			})
			if res, text, _ := callVR(t, cs, "request_removal", rrArgs); !res.IsError {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

func TestGetRemovalRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, rrReply)
	res, text, out := callVR(t, cs, "get_removal_request", map[string]any{"request_id": srID})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/removal-requests/"+srID {
		t.Fatalf("calls %#v", calls)
	}
	for _, phrase := range []string{"Removal request: approved", "deploybot-alma done", "deploybot-suse refused", "Not removed: deploybot-suse is online"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	if out["state"] != "approved" || len(out["items"].([]any)) != 2 {
		t.Fatalf("structured %v", out)
	}
	if res, _, _ := callVR(t, cs, "get_removal_request", map[string]any{"request_id": "short"}); !res.IsError || len(seen()) != 1 {
		t.Fatal("a bad request_id reached the API")
	}
}

func TestGetRemovalRequestWithoutMessage(t *testing.T) {
	cs, _ := vrSession(t, nil, func(r *http.Request) (int, string) {
		status, body := rrReply(r)
		return status, strings.Replace(body, `"message":"deploybot-suse is online; remove it on its own page"`, `"message":null`, 1)
	})
	res, text, _ := callVR(t, cs, "get_removal_request", map[string]any{"request_id": srID})
	if res.IsError || !strings.Contains(text, "deploybot-suse refused") || strings.Contains(text, "Not removed") {
		t.Fatalf("text %s", text)
	}
}
