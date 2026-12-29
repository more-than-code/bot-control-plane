package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Copies of a volume to another host (api-v1 v1.141).

const (
	vcOld = "77777777-7777-4777-8777-777777777777"
	vcAsk = `"entry":"web","volume":"data","to_volume":"data","from_host_id":"` + vcOld + `","to_host_id":"` + dbHost + `"`
)

func vcRequest(mode, state, copy string) string {
	return ok(`{"request_id":"` + dbReqID + `","state":"` + state + `","project_id":"` + vrProject + `",` + vcAsk + `,"mode":"` + mode +
		`","created_at":"2026-12-29T03:00:00Z","expires_at":"2026-12-30T03:00:00Z","done_at":null,"planted":"x","copy":` + copy + `}`)
}

func vcState(state, step, notes, app string) string {
	counts := `{"items":9,"files":7,"bytes":5000,"skipped":0,"not_kept":0,"changed":0}`
	return `{"state":"` + state + `","step":"` + step + `",` + notes + `"created_at":"2026-12-29T03:00:00Z","finished_at":null,"read":` + counts + `,"written":` + counts +
		`,"services":[{"name":"web","host_name":"us1","state":"` + app + `"}],"new_volume":"held","tidying":false,"planted":"x"}`
}

func vcArgs(over map[string]any) map[string]any {
	args := map[string]any{"project_id": vrProject, "entry": "web", "volume": "data", "from_host_id": vcOld, "to_host_id": dbHost, "mode": "final"}
	for name, value := range over {
		args[name] = value
	}
	return args
}

func TestRequestVolumeCopy(t *testing.T) {
	url := vrConsole + "/copy-volume/" + dbReqID
	answer := url
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusCreated, ok(`{"request_id":"` + dbReqID + `","url":"` + answer + `","expires_at":"2026-12-30T03:00:00Z","planted":"x"}`)
	})
	res, text, out := callVR(t, cs, "request_volume_copy", vcArgs(map[string]any{"reason": "new host"}))
	if res.IsError || !strings.HasPrefix(text, url+"\n") || !strings.Contains(text, "final copy of volume data of web") || !strings.Contains(text, "stops the apps") || out["planted"] != nil {
		t.Fatalf("%s %v", text, out)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Path != "/v1/projects/"+vrProject+"/volume-copy-requests" {
		t.Fatalf("calls %#v", calls)
	}
	for name, bad := range map[string]any{"mode": "both", "entry": "My App", "volume": "../x", "to_volume": "A", "from_host_id": "x", "to_host_id": "", "project_id": "x", "reason": "a\nb", "stops": "x"} {
		if res, _, _ := callVR(t, cs, "request_volume_copy", vcArgs(map[string]any{name: bad})); !res.IsError {
			t.Errorf("accepted %s", name)
		}
	}
	if len(seen()) != 1 {
		t.Fatal("bad arguments reached the API")
	}
	answer = "https://evil.test/copy-volume/x"
	if res, text, _ := callVR(t, cs, "request_volume_copy", vcArgs(nil)); !res.IsError || strings.Contains(text, "evil") {
		t.Fatalf("passed on a strange link: %s", text)
	}
}

func TestGetVolumeCopyRequest(t *testing.T) {
	const none = `"wait":null,"reason":null,`
	for name, c := range map[string]struct {
		reply string
		want  []string
	}{
		"pending": {vcRequest("final", "pending", "null"), []string{"copy volume data of web", "not approved it yet"}},
		"expired": {vcRequest("final", "expired", "null"), []string{"Ask again with request_volume_copy"}},
		"queued": {vcRequest("final", "approved", vcState("queued", "check", `"wait":{"code":"host_offline","msg":"the host is offline"},"reason":null,`, "waiting")),
			[]string{"waits to start: the host is offline", "about a minute"}},
		"copying":   {vcRequest("final", "approved", vcState("running", "copy", none, "stopped")), []string{"copying and comparing (7 files read, 7 written)"}},
		"rehearsed": {vcRequest("rehearsal", "approved", vcState("succeeded", "copy", none, "idle")), []string{"The rehearsal worked: 7 files, 5000 bytes", "mode final"}},
		"done":      {vcRequest("final", "approved", vcState("succeeded", "copy", none, "left")), []string{"every one is the same", "deploy_entry", "set_routes", "stays stopped"}},
		"other name": {strings.Replace(vcRequest("final", "approved", vcState("succeeded", "copy", none, "left")), `"to_volume":"data"`, `"to_volume":"data-2"`, 1),
			[]string{"use volume data-2 with update_catalog_entry"}},
		"failed": {vcRequest("final", "approved", vcState("failed", "copy", `"wait":null,"reason":{"code":"lost","msg":"the connection was lost"},`, "not_started")),
			[]string{"The copy failed: the connection was lost", "were not changed", "web on us1 could not be started again"}},
		"tidying": {strings.Replace(vcRequest("rehearsal", "approved", vcState("succeeded", "copy", none, "idle")), `"tidying":false`, `"tidying":true`, 1), []string{"still tidying up"}},
	} {
		cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, c.reply })
		res, text, out := callVR(t, cs, "get_volume_copy_request", map[string]any{"request_id": dbReqID})
		raw, _ := json.Marshal(out)
		if res.IsError || strings.Contains(string(raw), "planted") || seen()[0].Path != "/v1/volume-copy-requests/"+dbReqID {
			t.Fatalf("%s: %s %s", name, text, raw)
		}
		for _, phrase := range c.want {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s lacks %q: %s", name, phrase, text)
			}
		}
	}
	for name, reply := range map[string]string{
		"state": vcRequest("final", "odd", "null"), "mode": vcRequest("both", "pending", "null"), "step": vcRequest("final", "approved", vcState("running", "odd", none, "idle")),
	} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, reply })
		if res, _, _ := callVR(t, cs, "get_volume_copy_request", map[string]any{"request_id": dbReqID}); !res.IsError {
			t.Errorf("accepted a wrong %s", name)
		}
	}
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, "" })
	if res, _, _ := callVR(t, cs, "get_volume_copy_request", map[string]any{"request_id": "x"}); !res.IsError || len(seen()) != 0 {
		t.Error("a wrong id reached the API")
	}
}
