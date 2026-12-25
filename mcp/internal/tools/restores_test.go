package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Restore tests and restores (api-v1 v1.92).

const (
	rsURL    = vrConsole + "/restore/" + dbReqID
	rsBackup = "77777777-7777-4777-8777-777777777777"
	rsRun    = "55555555-5555-4555-8555-555555555555"
)

func rsRestore(state, more string) string {
	return `{"id":"` + rsRun + `","kind":"restore","trigger":"manual","state":"` + state + `","created_at":"2026-12-25T05:00:00Z","finished_at":null,"other_schemas":[],"stored":true,"log_tail":["planted"],` +
		`"source_run_id":"` + rsBackup + `","source_at":"2026-12-25T03:30:00Z","services":[{"name":"web","host_name":"us1","state":"started"},{"name":"jobs","host_name":"us1","state":"not_started"}]` + more + `}`
}

func rsRequest(state, run string) string {
	return ok(`{"request_id":"` + dbReqID + `","kind":"restore","state":"` + state + `","project_id":"` + vrProject + `","name":"app","restore":{"run_id":"` + rsBackup + `","services":["web"],"run":` + run +
		`},"created_at":"2026-12-25T03:00:00Z","expires_at":"2026-12-26T03:00:00Z","done_at":null,"planted":"x"}`)
}

func TestListDatabaseBackups(t *testing.T) {
	good := strings.Replace(dbGood, `"trigger"`, `"kind":"backup","trigger"`, 1)
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusOK, ok(`{"items":[` + rsRestore("succeeded", "") + `,` + good + `]}`)
	})
	res, text, out := callVR(t, cs, "list_database_backups", map[string]any{"project_id": vrProject, "name": "app"})
	raw, _ := json.Marshal(out)
	if res.IsError || !strings.Contains(text, rsRun+": safety copy made by a restore") || !strings.Contains(text, rsBackup+": backup of 2026-12-25T03:30:00Z (1.5 MB)") || strings.Contains(string(raw), "planted") {
		t.Fatalf("%s %s", text, raw)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/projects/"+vrProject+"/databases/app/runs" {
		t.Fatalf("calls %#v", calls)
	}
	cs, _ = vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, ok(`{"items":[` + dbFailed + `]}`) })
	if res, text, _ := callVR(t, cs, "list_database_backups", map[string]any{"project_id": vrProject, "name": "app"}); !res.IsError {
		t.Fatalf("listed what cannot be restored: %s", text)
	}
}

func TestRunRestoreTest(t *testing.T) {
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusAccepted, ok(dbQueued) })
	res, text, _ := callVR(t, cs, "run_restore_test", map[string]any{"project_id": vrProject, "name": "app"})
	if res.IsError || !strings.Contains(text, "waiting, the host is offline") || !strings.Contains(text, "last_test") {
		t.Fatal(text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/databases/app/test" {
		t.Fatalf("calls %#v", calls)
	}
}

func TestRequestRestore(t *testing.T) {
	cs, seen := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusCreated, ok(`{"request_id":"` + dbReqID + `","url":"` + rsURL + `","expires_at":"2026-12-26T03:00:00Z","planted":"x"}`)
	})
	args := map[string]any{"project_id": vrProject, "name": "app", "run_id": rsBackup, "services": []string{"web"}, "reason": "Rows were deleted"}
	res, text, out := callVR(t, cs, "request_restore", args)
	if res.IsError || !strings.HasPrefix(text, rsURL+"\n") || !strings.Contains(text, databaseRule) || !strings.Contains(text, "passkey") || out["url"] != rsURL || len(out) != 3 {
		t.Fatalf("%s %v", text, out)
	}
	want := `{"kind":"restore","name":"app","run_id":"` + rsBackup + `","services":["web"],"reason":"Rows were deleted"}`
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/projects/"+vrProject+"/database-requests" || strings.TrimSpace(calls[0].Body) != want {
		t.Fatalf("calls %#v", calls)
	}
	if res, _, _ := callVR(t, cs, "request_restore", map[string]any{"project_id": vrProject, "name": "app"}); res.IsError {
		t.Fatal("the newest backup is the default")
	}
	for name, bad := range map[string]any{"run_id": "newest", "name": "My DB", "reason": "a\nb", "settings": "x"} {
		changed := map[string]any{"project_id": vrProject, "name": "app", name: bad}
		if res, _, _ := callVR(t, cs, "request_restore", changed); !res.IsError {
			t.Errorf("accepted %s", name)
		}
	}
	if len(seen()) != 2 {
		t.Fatal("bad arguments reached the API")
	}
	// A link to another page is not passed on.
	cs, _ = vrSession(t, nil, dbReply)
	if res, _, _ := callVR(t, cs, "request_restore", args); !res.IsError {
		t.Fatal("passed on a link to another page")
	}
}

func TestGetRestoreRequest(t *testing.T) {
	for name, c := range map[string]struct {
		reply string
		want  []string
	}{
		"pending":   {rsRequest("pending", "null"), []string{"Request to restore database app: pending", "not approved it yet"}},
		"expired":   {rsRequest("expired", "null"), []string{"Ask again with request_restore"}},
		"running":   {rsRequest("approved", rsRestore("running", "")), []string{"The restore is running"}},
		"checking":  {rsRequest("approved", rsRestore("queued", `,"checking":true`)), []string{"finding out which data", "Do not start another restore"}},
		"succeeded": {rsRequest("approved", rsRestore("succeeded", "")), []string{"now holds the backup", "run_id " + rsRun, "jobs on us1 could not be started again"}},
		"failed": {rsRequest("approved", rsRestore("failed", `,"reason":{"code":"role","msg":"database users are missing"},"reason_names":["shop_app"]`)),
			[]string{"failed, database users are missing (shop_app)", "still holds the data from before"}},
		"unknown": {rsRequest("approved", rsRestore("failed", `,"reason":{"code":"unknown","msg":"the connection was lost"}`)), []string{"without a clear outcome"}},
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

func TestListDatabasesTests(t *testing.T) {
	passed := `{"id":"` + rsRun + `","kind":"test","trigger":"schedule","state":"succeeded","created_at":"2026-12-25T04:00:00Z","finished_at":"2026-12-25T04:01:00Z","other_schemas":[],"source_at":"2026-12-25T03:30:00Z"}`
	for last, want := range map[string]string{
		"null": "no restore test yet",
		passed: "the backup of 2026-12-25T03:30:00Z passed its restore test",
		strings.Replace(passed, "succeeded", "running", 1): "last restore test running",
	} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
			return http.StatusOK, ok(`{"items":[{"name":"app",` + dbSetting + `,"test":"weekly","host_name":"us1","next_run_at":null,"last_run":` + dbGood + `,"last_good":` + dbGood + `,"last_test":` + last + `,"last_restore":` + rsRestore("running", "") + `,"missing":[]}]}`)
		})
		res, text, out := callVR(t, cs, "list_databases", map[string]any{"project_id": vrProject})
		if res.IsError || !strings.Contains(text, want) || !strings.Contains(text, "a restore is running") || out["items"].([]any)[0].(map[string]any)["test"] != "weekly" {
			t.Errorf("want %q: %s", want, text)
		}
	}
}
