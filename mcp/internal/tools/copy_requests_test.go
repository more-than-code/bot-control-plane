package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Copy requests (api-v1 v1.90).

const (
	cpID   = "Abcdefghijklmnopqrstuvwxyz0123456789_-ABCDE"
	cpURL  = "https://console.example/copy/" + cpID
	cpFrom = "55555555-5555-4555-8555-555555555555"
)

func cpArgs(change map[string]any) map[string]any {
	args := map[string]any{
		"project_id": vrProject, "set": "skf-secrets", "from_project_id": cpFrom, "from_set": "dd-secrets",
		"keys": []map[string]any{{"from": "BACKUP_S3_KEY_ID"}, {"from": "BACKUP_S3_SECRET", "to": "SKF_S3_SECRET"}}, "reason": "Reuse the backup storage",
	}
	for k, v := range change {
		args[k] = v
	}
	return args
}

func cpReply(r *http.Request) (int, string) {
	if r.Method == http.MethodPost {
		return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + cpID + `","url":"` + cpURL + `","expires_at":"2026-12-25T23:00:00Z","planted":"x"}}`
	}
	return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"request_id":"` + cpID + `","state":"approved","from":{"project_id":"` + cpFrom + `","set":"dd-secrets"},"to":{"project_id":"` + vrProject + `","set":"skf-secrets"},` +
		`"keys":[{"from":"BACKUP_S3_KEY_ID","to":"BACKUP_S3_KEY_ID","state":"copied","value":"planted"},{"from":"BACKUP_S3_SECRET","to":"SKF_S3_SECRET","state":"skipped"}],` +
		`"created_at":"2026-12-24T23:00:00Z","expires_at":"2026-12-25T23:00:00Z","done_at":"2026-12-24T23:05:00Z","reason":"planted"}}`
}

func TestRequestEnvCopy(t *testing.T) {
	cs, seen := vrSession(t, nil, cpReply)
	res, text, out := callVR(t, cs, "request_env_copy", cpArgs(nil))
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/env-sets/skf-secrets/copy-requests" {
		t.Fatalf("calls %#v", calls)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(calls[0].Body), &body); err != nil {
		t.Fatal(err)
	}
	want := `{"from":{"project_id":"` + cpFrom + `","set":"dd-secrets"},"keys":[{"from":"BACKUP_S3_KEY_ID"},{"from":"BACKUP_S3_SECRET","to":"SKF_S3_SECRET"}],"reason":"Reuse the backup storage"}`
	if got, _ := json.Marshal(body); string(got) != want {
		t.Fatalf("body %s", got)
	}
	if !strings.HasPrefix(text, cpURL+"\n") {
		t.Fatalf("the link is not first: %s", text)
	}
	for _, phrase := range []string{copyRule, "BACKUP_S3_SECRET as SKF_S3_SECRET", "passkey", "get_env_copy_request"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	if out["request_id"] != cpID || out["url"] != cpURL || out["expires_at"] != "2026-12-25T23:00:00Z" || len(out) != 3 {
		t.Fatalf("structured %v", out)
	}
}

func TestRequestEnvCopyArgs(t *testing.T) {
	many := make([]map[string]any, maxCopyKeys+1)
	for i := range many {
		many[i] = map[string]any{"from": "A", "to": fmt.Sprintf("K%d", i)}
	}
	for name, change := range map[string]map[string]any{
		"bad project":        {"project_id": "nope"},
		"bad source project": {"from_project_id": "nope"},
		"same project":       {"from_project_id": vrProject},
		"private source set": {"from_set": "@web"},
		"private target set": {"set": "@web"},
		"no keys":            {"keys": []any{}},
		"too many keys":      {"keys": many},
		"bad key":            {"keys": []map[string]any{{"from": "bad key"}}},
		"empty to":           {"keys": []map[string]any{{"from": "A", "to": ""}}},
		"repeated target":    {"keys": []map[string]any{{"from": "A"}, {"from": "B", "to": "A"}}},
		"value in a key":     {"keys": []map[string]any{{"from": "A", "value": "x"}}},
		"reason line break":  {"reason": "a\nb"},
		"unknown argument":   {"replace": true},
	} {
		t.Run(name, func(t *testing.T) {
			cs, seen := vrSession(t, nil, cpReply)
			res, text, _ := callVR(t, cs, "request_env_copy", cpArgs(change))
			if !res.IsError || len(seen()) != 0 {
				t.Fatalf("accepted: %s", text)
			}
		})
	}
}

// TestRequestEnvCopyRefusals: the API's fixed texts reach the agent readable,
// and a taken key says what to do.
func TestRequestEnvCopyRefusals(t *testing.T) {
	for msg, want := range map[string]string{
		"conflict: SKF_S3_SECRET already has a value; edit it in the console":                    "SKF_S3_SECRET already has a value in set skf-secrets, and a copy never replaces one",
		"bad_request: no value to copy in the source set for BACKUP_S3_SECRET, BACKUP_S3_KEY_ID": "no value to copy in the source set for BACKUP_S3_SECRET, BACKUP_S3_KEY_ID",
		"bad_request: both projects must be in the same organization":                            "both projects must be in the same organization",
		"forbidden: you must be an owner or admin member of Defect Drainer to copy its secrets":  "you must be an owner or admin member of Defect Drainer to copy its secrets",
		"conflict: too many open copy requests; answer or wait for the ones you have":            "too many open copy requests",
		"unavailable: the console address is not configured, so a copy link cannot be made":      "the console address is not configured",
	} {
		code, text, _ := strings.Cut(msg, ": ")
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			return http.StatusConflict, `{"code":"` + code + `","msg":"` + text + `","payload":null}`
		})
		res, got, _ := callVR(t, cs, "request_env_copy", cpArgs(nil))
		if !res.IsError || !strings.HasPrefix(got, code+": ") || !strings.Contains(got, want) {
			t.Errorf("%s: got %s", msg, got)
		}
	}
}

func TestRequestEnvCopyBadLink(t *testing.T) {
	for _, link := range []string{"https://console.example/fill/" + cpID, "https://console.example/copy/" + cpID + "?x=1", "javascript:alert(1)"} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			return http.StatusCreated, `{"code":"ok","msg":"ok","payload":{"request_id":"` + cpID + `","url":"` + link + `","expires_at":"2026-12-25T23:00:00Z"}}`
		})
		if res, text, _ := callVR(t, cs, "request_env_copy", cpArgs(nil)); !res.IsError {
			t.Fatalf("accepted %s: %s", link, text)
		}
	}
}

func TestGetEnvCopyRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, cpReply)
	res, text, out := callVR(t, cs, "get_env_copy_request", map[string]any{"request_id": cpID})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/copy-requests/"+cpID {
		t.Fatalf("calls %#v", calls)
	}
	for _, phrase := range []string{"from set dd-secrets to set skf-secrets: approved", "BACKUP_S3_KEY_ID copied", "BACKUP_S3_SECRET as SKF_S3_SECRET skipped", "next deploy"} {
		if !strings.Contains(text, phrase) {
			t.Fatalf("text lacks %q: %s", phrase, text)
		}
	}
	raw, _ := json.Marshal(out)
	if out["state"] != "approved" || len(out) != 8 || strings.Contains(string(raw), "planted") {
		t.Fatalf("structured %s", raw)
	}
	if res, _, _ := callVR(t, cs, "get_env_copy_request", map[string]any{"request_id": "h-" + strings.Repeat("a", 64)}); !res.IsError {
		t.Fatal("accepted a handle")
	}
	// A shape the API does not send is refused.
	cs, _ = vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":{"state":"filled"}}`
	})
	if res, _, _ := callVR(t, cs, "get_env_copy_request", map[string]any{"request_id": cpID}); !res.IsError {
		t.Fatal("accepted an unknown state")
	}
}
