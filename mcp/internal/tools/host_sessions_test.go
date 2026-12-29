package tools

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Commands on a host over the SSH relay (api-v1 v1.135).

const (
	hsHost = "88888888-8888-4888-8888-888888888888"
	hsURL  = vrConsole + "/host-session/" + srID
	hsPath = "/v1/host-sessions/" + srID
)

var hsKey = strings.Repeat("k", 43)

func hsCreated(url, key string) string {
	return `{"request_id":"` + srID + `","session_key":"` + key + `","url":"` + url + `","code":"K7M2-QXAB","minutes":20,"expires_at":"2026-12-29T09:00:00Z","planted":"x"}`
}

func hsRow(state, rest string) string {
	return `{"request_id":"` + srID + `","host_id":"` + hsHost + `","host_name":"web-1","state":"` + state + `","failure":"","code":"K7M2-QXAB","reason":"planted","expires_at":"2026-12-29T09:00:00Z","ends_at":null,"end_reason":"","seconds_left":0,"command":null` + rest + `}`
}

func hsCommand(state, rest string) string {
	return `,"ends_at":"2026-12-29T09:30:00Z","seconds_left":1500,"command":{"number":3,"command":"planted","timeout_seconds":60,"state":"` + state + `","exit_code":null,` +
		`"stdout":{"head":"one\n","tail":"","cut":0},"stderr":{"head":"","tail":"","cut":0}` + rest + `}`
}

func fastHost(t *testing.T) {
	was := hostPoll
	hostPoll = time.Millisecond
	t.Cleanup(func() { hostPoll = was })
}

func TestRequestHostSession(t *testing.T) {
	args := map[string]any{"host_id": hsHost, "reason": "The agent does not start", "minutes": 45}
	cs, seen := vrSession(t, nil, ulReply(hsCreated(hsURL, hsKey)))
	res, text, out := callVR(t, cs, "request_host_session", args)
	head, _, _ := strings.Cut(text, "\n{")
	if res.IsError || !strings.HasPrefix(text, hsURL+"\nCode: K7M2-QXAB\n") || strings.Contains(head, hsKey) || out["session_key"] != hsKey || out["minutes"] != 20.0 || len(out) != 6 {
		t.Fatalf("text %s, structured %v", text, out)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/hosts/"+hsHost+"/session-requests" || calls[0].Body != `{"minutes":45,"reason":"The agent does not start"}` {
		t.Fatalf("calls %#v", calls)
	}
	for name, bad := range map[string]map[string]any{
		"no reason":  {"host_id": hsHost, "reason": " "},
		"line break": {"host_id": hsHost, "reason": "a\nb"},
		"bad host":   {"host_id": "web-1", "reason": "r"},
		"too short":  {"host_id": hsHost, "reason": "r", "minutes": 14},
		"too long":   {"host_id": hsHost, "reason": "r", "minutes": 121},
	} {
		cs, seen := vrSession(t, nil, ulReply(hsCreated(hsURL, hsKey)))
		if res, text, _ := callVR(t, cs, "request_host_session", bad); !res.IsError || len(seen()) != 0 {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
	for name, payload := range map[string]string{
		"foreign link": hsCreated("https://evil.example/elsewhere", hsKey),
		"other page":   hsCreated(vrConsole+"/sql/"+srID, hsKey),
		"no key":       hsCreated(hsURL, ""),
	} {
		cs, _ := vrSession(t, nil, ulReply(payload))
		if res, text, _ := callVR(t, cs, "request_host_session", args); !res.IsError {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
}

func TestGetHostSession(t *testing.T) {
	fastHost(t)
	for name, c := range map[string]struct{ row, want string }{
		"pending":  {hsRow("pending", ""), "has not answered"},
		"opening":  {hsRow("opening", ""), "logging in"},
		"open":     {hsRow("open", `,"ends_at":"2026-12-29T09:30:00Z","seconds_left":1500`), "in 25 minutes"},
		"declined": {hsRow("declined", ""), "Do not ask again"},
		"expired":  {hsRow("expired", ""), "Ask again with request_host_session"},
		"ended":    {hsRow("ended", `,"end_reason":"asked"`), "Ask again with request_host_session"},
		"failed":   {hsRow("failed", `,"failure":"host_key_mismatch"`), "another SSH key"},
	} {
		cs, seen := vrSession(t, nil, ulReply(c.row))
		res, text, out := callVR(t, cs, "get_host_session", map[string]any{"request_id": srID})
		if res.IsError || !strings.Contains(text, c.want) || strings.Contains(text, "planted") || len(out) != 9 {
			t.Errorf("%s: %s %v", name, text, out)
		}
		if calls := seen(); len(calls) != 1 || calls[0].Path != hsPath {
			t.Errorf("calls %#v", calls)
		}
	}
	// With the key it waits for the command.
	n := 0
	cs, seen := vrSession(t, nil, func(r *http.Request) (int, string) {
		if r.Header.Get("X-Session-Key") != hsKey {
			t.Error("no session key")
		}
		n++
		if n < 3 {
			return 200, ok(hsRow("open", hsCommand("running", "")))
		}
		return 200, ok(hsRow("open", hsCommand("done", `,"exit_code":0`)))
	})
	res, text, out := callVR(t, cs, "get_host_session", map[string]any{"request_id": srID, "session_key": hsKey})
	if res.IsError || !strings.Contains(text, "Command 3 ended with exit code 0.") || out["command"].(map[string]any)["stdout"] != "one\n" || len(seen()) != 3 {
		t.Fatal(text, out)
	}
	for name, bad := range map[string]map[string]any{
		"bad id":         {"request_id": "x"},
		"bad key":        {"request_id": srID, "session_key": "x"},
		"no key":         {"request_id": srID, "command": 1},
		"command number": {"request_id": srID, "session_key": hsKey, "command": 0},
	} {
		cs, seen := vrSession(t, nil, ulReply(hsRow("open", "")))
		if res, text, _ := callVR(t, cs, "get_host_session", bad); !res.IsError || len(seen()) != 0 {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
}

func TestRunHostCommand(t *testing.T) {
	fastHost(t)
	args := map[string]any{"request_id": srID, "session_key": hsKey, "command": "df -h", "timeout_seconds": 90}
	reply := func(row string) func(*http.Request) (int, string) {
		return func(r *http.Request) (int, string) {
			if r.Method == http.MethodPost {
				return http.StatusAccepted, ok(`{"command_id":3,"timeout_seconds":90}`)
			}
			return 200, ok(row)
		}
	}
	for name, c := range map[string]struct{ row, want string }{
		"done":    {hsRow("open", hsCommand("done", `,"exit_code":2`)), "ended with exit code 2. The session ends in 25 minutes."},
		"timeout": {hsRow("open", hsCommand("timeout", "")), "was stopped after its 60 seconds."},
		"stopped": {hsRow("ended", hsCommand("stopped", "")), "was stopped with the session. The session is ended."},
		"unknown": {hsRow("open", hsCommand("unknown", "")), "it may have run"},
	} {
		cs, seen := vrSession(t, nil, reply(c.row))
		res, text, out := callVR(t, cs, "run_host_command", args)
		if res.IsError || !strings.Contains(text, c.want) || strings.Contains(text, "planted") || out["state"] != name || len(out) != 8 {
			t.Errorf("%s: %s %v", name, text, out)
		}
		calls := seen()
		if len(calls) != 2 || calls[0].Path != hsPath+"/commands" || calls[0].Body != `{"command":"df -h","session_key":"`+hsKey+`","timeout_seconds":90}` || calls[1].Path != hsPath {
			t.Errorf("calls %#v", calls)
		}
	}
	for name, change := range map[string]any{"command": " ", "timeout_seconds": 901, "session_key": "", "request_id": "x"} {
		bad := map[string]any{}
		for k, v := range args {
			bad[k] = v
		}
		bad[name] = change
		cs, seen := vrSession(t, nil, reply("{}"))
		if res, text, _ := callVR(t, cs, "run_host_command", bad); !res.IsError || len(seen()) != 0 {
			t.Errorf("%s accepted: %s", name, text)
		}
	}
}

func TestEndHostSession(t *testing.T) {
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusNoContent, "" })
	res, text, _ := callVR(t, cs, "end_host_session", map[string]any{"request_id": srID})
	if res.IsError || !strings.Contains(text, "The session is over, or the request is taken back.") {
		t.Fatal(text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != hsPath+"/end" {
		t.Fatalf("calls %#v", calls)
	}
}

func TestHostStream(t *testing.T) {
	long, token := strings.Repeat("a", 30000)+strings.Repeat("é", 1000), "ghp_"+strings.Repeat("Q", 36)
	for name, c := range map[string]struct {
		in         hostStream
		start, end string
		left       string
	}{
		"short":                          {hostStream{Head: "one\ntwo\n"}, "one\ntwo\n", "one\ntwo\n", ""},
		"two parts":                      {hostStream{Head: "one\n", Tail: "two\n"}, "one\ntwo\n", "one\ntwo\n", ""},
		"cut":                            {hostStream{Head: "one\n", Tail: "two\n", Cut: 7}, "one\n\n[7 bytes left out]\n", "\ntwo\n", "[7 bytes"},
		"long head":                      {hostStream{Head: long}, "aaa", "éé", "[11520 bytes left out]"},
		"long both":                      {hostStream{Head: long, Tail: long, Cut: 10}, "aaa", "éé", "[43530 bytes left out]"},
		"a token":                        {hostStream{Head: "x ghp_abcdefghijklmnop y"}, "x [REDACTED] y", "y", ""},
		"a token on the joint":           {hostStream{Head: "x " + token[:8], Tail: token[8:] + " y"}, "x [REDACTED] y", " y", ""},
		"a token where the start is cut": {hostStream{Head: strings.Repeat("a ", hostHeadMax/2-5) + token + " " + long}, "a a", "éé", "bytes left out"},
		"a token where the end begins":   {hostStream{Head: strings.Repeat("a ", hostHeadMax), Tail: token + strings.Repeat(" b", hostTailMax/2-4)}, "a a", " b", "bytes left out"},
		"the same, with bytes not kept":  {hostStream{Head: strings.Repeat("a ", hostHeadMax/2-5) + token, Tail: "c " + token + strings.Repeat(" b", hostTailMax/2-4), Cut: 9}, "a a", " b", "bytes left out"},
	} {
		got := c.in.text()
		if strings.Contains(got, "QQQ") {
			t.Errorf("%s: a part of the token is there", name)
		}
		if !strings.HasPrefix(got, c.start) || !strings.HasSuffix(got, c.end) || !strings.Contains(got, c.left) || len(got) > hostHeadMax+hostTailMax+40 || strings.ContainsRune(got, '\uFFFD') {
			t.Errorf("%s: %d %.60q ... %q", name, len(got), got, got[max(0, len(got)-40):])
		}
	}
}
