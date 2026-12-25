package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Moves of databases (api-v1 v1.93).

func mvRequest(mode, state, move string) string {
	return ok(`{"request_id":"` + dbReqID + `","kind":"move","state":"` + state + `","project_id":"` + vrProject + `","name":"app","move":{"mode":"` + mode + `","from":"old","from_project_id":"` + vrProject +
		`","services":["web"],"move":` + move + `},"created_at":"2026-12-25T03:00:00Z","expires_at":"2026-12-26T03:00:00Z","done_at":null,"planted":"x"}`)
}

func mvState(state, step, reason, runs string) string {
	return `{"state":"` + state + `","step":"` + step + `","reason":` + reason + `,"created_at":"2026-12-25T03:00:00Z","finished_at":null,"planted":"x"` + runs + `}`
}

func TestRequestDatabaseMove(t *testing.T) {
	url := vrConsole + "/move/" + dbReqID
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusCreated, ok(`{"request_id":"` + dbReqID + `","url":"` + url + `","expires_at":"2026-12-26T03:00:00Z","planted":"x"}`)
	})
	args := map[string]any{"project_id": vrProject, "name": "app", "from": "old", "mode": "final", "services": []string{"web"}, "reason": "new host"}
	res, text, out := callVR(t, cs, "request_database_move", args)
	if res.IsError || !strings.HasPrefix(text, url+"\n") || !strings.Contains(text, "final move of database old to app") || out["planted"] != nil {
		t.Fatalf("%s %v", text, out)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Path != "/v1/projects/"+vrProject+"/database-requests" {
		t.Fatalf("calls %#v", calls)
	}
	for name, bad := range map[string]any{"mode": "both", "from": "Old DB", "from_project_id": "x", "name": "My DB", "reason": "a\nb", "run_id": "x"} {
		changed := map[string]any{"project_id": vrProject, "name": "app", "from": "old", "mode": "final", name: bad}
		if res, _, _ := callVR(t, cs, "request_database_move", changed); !res.IsError {
			t.Errorf("accepted %s", name)
		}
	}
	if len(seen()) != 1 {
		t.Fatal("bad arguments reached the API")
	}
}

func TestGetMoveRequest(t *testing.T) {
	held := func(state string) string {
		return `,"backup":` + strings.Replace(rsRestore("succeeded", ""), `"state":"not_started"`, `"state":"`+state+`"`, 1)
	}
	waiting := `,"restore":` + rsRestore("queued", `,"wait":{"code":"host_offline","msg":"the host is offline"}`)
	for name, c := range map[string]struct {
		reply string
		want  []string
	}{
		"pending":   {mvRequest("final", "pending", "null"), []string{"Request to move old (final) to database app: pending", "not approved it yet"}},
		"expired":   {mvRequest("final", "expired", "null"), []string{"Ask again with request_database_move"}},
		"running":   {mvRequest("final", "approved", mvState("running", "restore", "null", held("stopped")+waiting)), []string{"loading the new database", "waiting, the host is offline", "about a minute"}},
		"rehearsed": {mvRequest("rehearsal", "approved", mvState("succeeded", "restore", "null", "")), []string{"The rehearsal worked", "still in use"}},
		"moved":     {mvRequest("final", "approved", mvState("succeeded", "check", "null", held("left"))), []string{"The data moved", "deploy them with deploy_entry", "Do not use run_entry", "backup schedule", "stay stopped"}},
		"failed": {mvRequest("final", "approved", mvState("failed", "check", `{"code":"late_write","msg":"somebody wrote to it"}`, held("not_started"))),
			[]string{"The move failed: somebody wrote to it", "stays the one in use", "jobs on us1 could not be started again"}},
	} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, c.reply })
		res, text, out := callVR(t, cs, "get_database_request", map[string]any{"request_id": dbReqID})
		raw, _ := json.Marshal(out)
		if res.IsError || strings.Contains(string(raw), "planted") || out["settings"] != nil {
			t.Fatalf("%s: %s %s", name, text, raw)
		}
		for _, phrase := range c.want {
			if !strings.Contains(text, phrase) {
				t.Errorf("%s lacks %q: %s", name, phrase, text)
			}
		}
	}
}
