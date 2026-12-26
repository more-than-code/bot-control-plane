package tools

import (
	"net/http"
	"strings"
	"testing"
)

// Unlock requests (api-v1 v1.103, docs/spec-protected-projects.md).

const (
	ulProject = "66666666-6666-4666-8666-666666666666"
	ulURL     = "https://console.example/unlock/" + srID
)

var ulArgs = map[string]any{"project_id": ulProject, "reason": "Release v0.2.64"}

func ulReply(payload string) func(*http.Request) (int, string) {
	return func(*http.Request) (int, string) {
		return http.StatusOK, `{"code":"ok","msg":"ok","payload":` + payload + `}`
	}
}

func ulCreated(id, url, code string) string {
	return `{"request_id":"` + id + `","url":"` + url + `","code":"` + code + `","expires_at":"2026-12-27T03:00:00Z","planted":"x"}`
}

func TestRequestUnlock(t *testing.T) {
	cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, ulURL, "K7M2-QXAB")))
	res, text, out := callVR(t, cs, "request_unlock", ulArgs)
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+ulProject+"/unlock-requests" || calls[0].Body != `{"reason":"Release v0.2.64"}` {
		t.Fatalf("calls %#v", calls)
	}
	if !strings.HasPrefix(text, ulURL+"\nCode: K7M2-QXAB\n") || !strings.Contains(text, unlockRule) || !strings.Contains(text, "get_unlock_request") {
		t.Fatalf("text %s", text)
	}
	if len(out) != 4 || out["request_id"] != srID || out["url"] != ulURL || out["code"] != "K7M2-QXAB" {
		t.Fatalf("structured %v", out)
	}
}

func TestRequestUnlockRefusals(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"no reason":            {"project_id": ulProject},
		"blank reason":         {"project_id": ulProject, "reason": "  "},
		"reason with newlines": {"project_id": ulProject, "reason": "a\nb"},
		"long reason":          {"project_id": ulProject, "reason": strings.Repeat("a", 201)},
		"bad project":          {"project_id": "nope", "reason": "x"},
		"unknown argument":     {"project_id": ulProject, "reason": "x", "minutes": 90},
	} {
		cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, ulURL, "K7M2-QXAB")))
		if res, text, _ := callVR(t, cs, "request_unlock", args); !res.IsError || len(seen()) != 0 {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
	for name, payload := range map[string]string{
		"foreign link": ulCreated(srID, "https://evil.example/elsewhere", "K7M2-QXAB"),
		"bad code":     ulCreated(srID, ulURL, "open https://evil.example"),
		"bad id":       ulCreated("short", ulURL, "K7M2-QXAB"),
	} {
		cs, _ := vrSession(t, nil, ulReply(payload))
		if res, text, _ := callVR(t, cs, "request_unlock", ulArgs); !res.IsError {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
}

func TestGetUnlockRequest(t *testing.T) {
	row := func(state, until, ended string) string {
		return `{"request_id":"` + srID + `","project_id":"` + ulProject + `","state":"` + state + `","code":"K7M2-QXAB","reason":"r","created_at":"2026-12-27T02:00:00Z","expires_at":"2026-12-27T03:00:00Z","until":` + until + `,"ended_at":` + ended + `}`
	}
	for state, c := range map[string]struct{ until, ended, want string }{
		"pending":  {"null", "null", "has not answered"},
		"approved": {`"2026-12-27T02:35:00Z"`, "null", "until 2026-12-27T02:35:00Z"},
		"declined": {"null", "null", "Do not ask again"},
		"expired":  {"null", "null", "Ask again with request_unlock"},
		"ended":    {`"2026-12-27T02:35:00Z"`, `"2026-12-27T02:20:00Z"`, "Ask again with request_unlock"},
	} {
		cs, seen := vrSession(t, nil, ulReply(row(state, c.until, c.ended)))
		res, text, out := callVR(t, cs, "get_unlock_request", map[string]any{"request_id": srID})
		if res.IsError || !strings.Contains(text, c.want) || out["state"] != state || len(out) != 6 {
			t.Fatalf("%s: %s %v", state, text, out)
		}
		if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/unlock-requests/"+srID {
			t.Fatalf("calls %#v", calls)
		}
	}
	for name, payload := range map[string]string{"unknown state": row("open", "null", "null"), "no end": row("approved", "null", "null")} {
		cs, _ := vrSession(t, nil, ulReply(payload))
		if res, text, _ := callVR(t, cs, "get_unlock_request", map[string]any{"request_id": srID}); !res.IsError {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
}

// A changing tool passes the refusal on whole, so an agent that meets it
// knows the next step.
func TestProtectedRefusalReachesTheAgent(t *testing.T) {
	const msg = "this project is protected: ask the person to unlock it with request_unlock"
	refuse := func(*http.Request) (int, string) {
		return http.StatusForbidden, `{"code":"project_protected","msg":"` + msg + `","payload":null}`
	}
	host := "11111111-1111-4111-8111-111111111111"
	const key = "77777777-7777-4777-8777-777777777777"
	for tool, args := range map[string]map[string]any{
		"confirm":         {"confirmation_id": srID, "idempotency_key": key},
		"set_entry_image": {"project_id": ulProject, "entry": "api", "image": "ghcr.io/acme/api:v2", "idempotency_key": key},
		"deploy_entry":    {"project_id": ulProject, "host_id": host, "entry": "api", "idempotency_key": key},
		"delete_env_set":  {"project_id": ulProject, "name": "app", "idempotency_key": key},
	} {
		cs, _ := vrSession(t, nil, refuse)
		res, text, _ := callVR(t, cs, tool, args)
		if !res.IsError || text != "project_protected: "+msg {
			t.Fatalf("%s: %s", tool, text)
		}
	}
}
