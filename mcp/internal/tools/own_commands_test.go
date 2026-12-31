package tools

import (
	"net/http"
	"strings"
	"testing"
)

// Single commands on Deploybot's own server (api-v1 v1.145).

const (
	ocURL  = vrConsole + "/host-command/" + srID
	ocPath = "/v1/host-commands/" + srID
)

func ocCreated(url, key string) string {
	return `{"request_id":"` + srID + `","session_key":"` + key + `","url":"` + url + `","code":"K7M2-QXAB","timeout_seconds":60,"expires_at":"2026-12-31T09:00:00Z","planted":"x"}`
}

func ocRow(state, failure, result string) string {
	return `{"request_id":"` + srID + `","command_id":"` + hsHost + `","host_id":"` + hsHost + `","host_name":"syd1","state":"` + state + `","failure":"` + failure +
		`","code":"K7M2-QXAB","reason":"planted","timeout_seconds":60,"network":false,"expires_at":"2026-12-31T09:00:00Z","result":` + result + `}`
}

func ocResult(ended, code string) string {
	return `{"ended":"` + ended + `","exit_code":` + code + `,"stdout":{"head":"one ⟨U+202E⟩\n","tail":"","cut":0},"stderr":{"head":"","tail":"","cut":0}}`
}

func TestRequestHostCommand(t *testing.T) {
	args := map[string]any{"host_id": hsHost, "reason": "The disk fills up", "command": "df -h\ndu -xsh /var", "timeout_seconds": 90, "network": true}
	cs, seen := vrSession(t, nil, ulReply(ocCreated(ocURL, hsKey)))
	res, text, out := callVR(t, cs, "request_host_command", args)
	head, _, _ := strings.Cut(text, "\n{")
	if res.IsError || !strings.HasPrefix(text, ocURL+"\nCode: K7M2-QXAB\n") || strings.Contains(head, hsKey) || out["session_key"] != hsKey || out["timeout_seconds"] != 60.0 || len(out) != 6 {
		t.Fatalf("text %s, structured %v", text, out)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/hosts/"+hsHost+"/command-requests" ||
		calls[0].Body != `{"command":"df -h\ndu -xsh /var","network":true,"reason":"The disk fills up","timeout_seconds":90}` {
		t.Fatalf("calls %#v", calls)
	}
	// No internet unless the call asks for it.
	cs, seen = vrSession(t, nil, ulReply(ocCreated(ocURL, hsKey)))
	callVR(t, cs, "request_host_command", map[string]any{"host_id": hsHost, "reason": "r", "command": "df"})
	if calls := seen(); len(calls) != 1 || calls[0].Body != `{"command":"df","network":false,"reason":"r"}` {
		t.Fatalf("calls %#v", calls)
	}
	for name, change := range map[string]map[string]any{
		"no reason":   {"reason": " "},
		"bad host":    {"host_id": "syd1"},
		"no command":  {"command": " "},
		"not ASCII":   {"command": "echo é"},
		"hidden":      {"command": "echo a\u202eb"},
		"too long":    {"command": strings.Repeat("a", 2001)},
		"time":        {"timeout_seconds": 901},
		"no time":     {"timeout_seconds": 0},
		"other field": {"minutes": 30},
	} {
		bad := map[string]any{"host_id": hsHost, "reason": "r", "command": "df"}
		for k, v := range change {
			bad[k] = v
		}
		cs, seen := vrSession(t, nil, ulReply(ocCreated(ocURL, hsKey)))
		if res, text, _ := callVR(t, cs, "request_host_command", bad); !res.IsError || len(seen()) != 0 {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
	for name, payload := range map[string]string{
		"foreign link": ocCreated("https://evil.example/elsewhere", hsKey),
		"other page":   ocCreated(hsURL, hsKey),
		"no key":       ocCreated(ocURL, ""),
	} {
		cs, _ := vrSession(t, nil, ulReply(payload))
		if res, text, _ := callVR(t, cs, "request_host_command", args); !res.IsError {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
}

func TestGetHostCommand(t *testing.T) {
	for name, c := range map[string]struct{ row, want string }{
		"pending":    {ocRow("pending", "", "null"), "has not answered"},
		"waiting":    {ocRow("waiting", "", "null"), "has not decided about its output yet"},
		"deleted":    {ocRow("deleted", "", "null"), "you do not get it"},
		"declined":   {ocRow("declined", "", "null"), "Do not ask again"},
		"expired":    {ocRow("expired", "", "null"), "Ask again with request_host_command"},
		"not begun":  {ocRow("failed", "no_start", "null"), "never started. The host could not start it."},
		"other host": {ocRow("failed", "host_key_mismatch", "null"), "another SSH key"},
		"sent":       {ocRow("sent", "", "null"), "Read it with the session_key"},
		"code":       {ocRow("sent", "", ocResult("exit", "2")), "ended with exit code 2."},
		"limit":      {ocRow("sent", "", ocResult("time", "null")), "stopped after its 60 seconds"},
		"cut off":    {ocRow("sent", "", ocResult("stopped", "null")), "when the connection ended"},
		"no answer":  {ocRow("sent", "", ocResult("unknown", "null")), "it may have run"},
	} {
		cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
			if r.Header.Get("X-Session-Key") != hsKey {
				t.Error("no session key")
			}
			return 200, ok(c.row)
		})
		res, text, out := callVR(t, cs, "get_host_command", map[string]any{"request_id": srID, "session_key": hsKey})
		if res.IsError || !strings.Contains(text, c.want) || strings.Contains(text, "planted") || len(out) != 7 {
			t.Errorf("%s: %s %v", name, text, out)
		}
		if result, _ := out["result"].(map[string]any); result != nil && result["stdout"] != "one ⟨U+202E⟩\n" {
			t.Errorf("%s: %v", name, result)
		}
		if calls := seen(); len(calls) != 1 || calls[0].Path != ocPath {
			t.Errorf("calls %#v", calls)
		}
	}
	// A result before the person sent it is never passed on.
	for name, row := range map[string]string{
		"early result":  ocRow("waiting", "", ocResult("exit", "0")),
		"unknown state": ocRow("held", "", "null"),
	} {
		cs, _ := vrSession(t, nil, ulReply(row))
		if res, text, _ := callVR(t, cs, "get_host_command", map[string]any{"request_id": srID, "session_key": hsKey}); !res.IsError || strings.Contains(text, "one") {
			t.Errorf("%s: %s", name, text)
		}
	}
	for name, bad := range map[string]map[string]any{
		"bad id":  {"request_id": "x"},
		"bad key": {"request_id": srID, "session_key": "x"},
	} {
		cs, seen := vrSession(t, nil, ulReply(ocRow("pending", "", "null")))
		if res, text, _ := callVR(t, cs, "get_host_command", bad); !res.IsError || len(seen()) != 0 {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
}
