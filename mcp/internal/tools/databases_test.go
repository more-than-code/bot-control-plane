package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Database backups (api-v1 v1.91).

const (
	dbReqID   = "Abcdefghijklmnopqrstuvwxyz0123456789_-ABCDE"
	dbURL     = vrConsole + "/database/" + dbReqID
	dbHost    = "66666666-6666-4666-8666-666666666666"
	dbSetting = `"host_id":"` + dbHost + `","url_ref":"app-secrets.DATABASE_URL","network":"project","networks":[],"schemas":["public"],"schedule":{"every":"daily","at":"03:30"},"keep":{"hourly_days":2,"daily_days":31}`
	dbGood    = `{"id":"77777777-7777-4777-8777-777777777777","trigger":"schedule","via":"schedule","state":"succeeded","wait":null,"reason":null,"created_at":"2026-12-25T03:30:00Z","started_at":"2026-12-25T03:30:02Z","finished_at":"2026-12-25T03:30:40Z","bytes":1500000,"stored":true,"server_version":18,"tables":12,"rows":5077,"skipped_counts":0,"other_schemas":["audit"],"other_schema_total":1,"large_objects":3,"log_tail":["planted"]}`
	dbFailed  = `{"id":"88888888-8888-4888-8888-888888888888","trigger":"manual","via":"mcp","state":"failed","wait":null,"reason":{"code":"login","msg":"the database refused the user or password"},"error_code":"28P01","created_at":"2026-12-25T04:00:00Z","started_at":null,"finished_at":"2026-12-25T04:00:10Z","other_schemas":[],"log_tail":["planted"]}`
	dbQueued  = `{"id":"99999999-9999-4999-8999-999999999999","trigger":"manual","via":"mcp","state":"queued","wait":{"code":"host_offline","msg":"the host is offline"},"reason":null,"created_at":"2026-12-25T05:00:00Z","started_at":null,"finished_at":null,"other_schemas":[],"log_tail":[]}`
)

func ok(payload string) string { return `{"code":"ok","msg":"ok","payload":` + payload + `}` }

func dbReply(r *http.Request) (int, string) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/backup"):
		return http.StatusAccepted, ok(dbQueued)
	case r.Method == http.MethodPost:
		return http.StatusCreated, ok(`{"request_id":"` + dbReqID + `","url":"` + dbURL + `","expires_at":"2026-12-26T03:00:00Z","planted":"x"}`)
	case strings.HasSuffix(r.URL.Path, "/databases"):
		return http.StatusOK, ok(`{"items":[{"name":"app",` + dbSetting + `,"host_name":"us1","next_run_at":"2026-12-26T03:30:00Z","last_run":` + dbFailed + `,"last_good":` + dbGood + `,"missing":[{"code":"storage","msg":"the organization has no backup storage"}],"planted":"x"}]}`)
	}
	return http.StatusOK, ok(`{"request_id":"` + dbReqID + `","kind":"setup","state":"approved","project_id":"` + vrProject + `","name":"app","settings":{` + dbSetting + `},"created_at":"2026-12-25T03:00:00Z","expires_at":"2026-12-26T03:00:00Z","done_at":"2026-12-25T03:05:00Z","reason":"planted"}`)
}

func dbArgs(change map[string]any) map[string]any {
	args := map[string]any{"project_id": vrProject, "name": "app", "host_id": dbHost, "url_ref": "app-secrets.DATABASE_URL", "network": "project", "schemas": []string{"public"}}
	for k, v := range change {
		args[k] = v
	}
	return args
}

func TestListDatabases(t *testing.T) {
	cs, seen := vrSessionOrigin(t, "", "test-caller", vrConsole, nil, dbReply)
	res, text, out := callVR(t, cs, "list_databases", map[string]any{"project_id": vrProject})
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/v1/projects/"+vrProject+"/databases" {
		t.Fatalf("calls %#v", calls)
	}
	for _, phrase := range []string{"daily at 03:30 UTC", "last good backup 2026-12-25T03:30:40Z (1.5 MB, 12 tables)", "last run failed, the database refused the user or password",
		"1 other schemas are not backed up", "3 large objects are not backed up", "missing: the organization has no backup storage"} {
		if !strings.Contains(text, phrase) {
			t.Errorf("text lacks %q: %s", phrase, text)
		}
	}
	raw, _ := json.Marshal(out)
	if out["console_url"] != vrConsole+"/projects/"+vrProject+"?tab=databases" || strings.Contains(string(raw), "planted") {
		t.Fatalf("structured %s", raw)
	}
	row := out["items"].([]any)[0].(map[string]any)
	if row["url_ref"] != "app-secrets.DATABASE_URL" || row["last_good"].(map[string]any)["large_objects"] != float64(3) {
		t.Fatalf("row %v", row)
	}
}

func TestListDatabasesEmptyAndBad(t *testing.T) {
	for payload, bad := range map[string]bool{`{"items":[]}`: false, `{}`: true, `{"items":[{"name":"app"}]}`: true} {
		cs, _ := vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, ok(payload) })
		res, text, out := callVR(t, cs, "list_databases", map[string]any{"project_id": vrProject})
		if res.IsError != bad {
			t.Fatalf("%s: %s", payload, text)
		}
		if !bad && (!strings.Contains(text, "request_database_setup") || out["console_url"] != nil) {
			t.Fatalf("%s: %s %v", payload, text, out)
		}
	}
}

func TestRunDatabaseBackup(t *testing.T) {
	cs, seen := vrSession(t, nil, dbReply)
	res, text, out := callVR(t, cs, "run_database_backup", map[string]any{"project_id": vrProject, "name": "app"})
	if res.IsError || !strings.Contains(text, "waiting, the host is offline") || out["state"] != "queued" {
		t.Fatalf("%s %v", text, out)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/databases/app/backup" {
		t.Fatalf("calls %#v", calls)
	}
	for _, name := range []string{"", "App", "a/b", "../x", strings.Repeat("a", 25)} {
		if res, text, _ := callVR(t, cs, "run_database_backup", map[string]any{"project_id": vrProject, "name": name}); !res.IsError {
			t.Errorf("accepted %q: %s", name, text)
		}
	}
	if len(seen()) != 1 {
		t.Fatal("a bad name reached the API")
	}
}

func TestRequestDatabaseSetup(t *testing.T) {
	cs, seen := vrSession(t, nil, dbReply)
	res, text, out := callVR(t, cs, "request_database_setup", dbArgs(map[string]any{
		"read_url_ref": "app-secrets.READ_URL", "networks": []string{"edge"}, "schedule": map[string]any{"every": "weekly", "at": "03:30", "day": "monday"}, "keep": map[string]any{"hourly_days": 1, "daily_days": 7}, "reason": "Before the move"}))
	if res.IsError {
		t.Fatalf("error %s", text)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Method != http.MethodPost || calls[0].Path != "/v1/projects/"+vrProject+"/database-requests" {
		t.Fatalf("calls %#v", calls)
	}
	want := `{"kind":"setup","name":"app","host_id":"` + dbHost + `","url_ref":"app-secrets.DATABASE_URL","read_url_ref":"app-secrets.READ_URL","network":"project","networks":["edge"],"schemas":["public"],` +
		`"schedule":{"every":"weekly","at":"03:30","day":"monday"},"keep":{"hourly_days":1,"daily_days":7},"reason":"Before the move"}`
	if strings.TrimSpace(calls[0].Body) != want {
		t.Fatalf("body %s", calls[0].Body)
	}
	if !strings.HasPrefix(text, dbURL+"\n") || !strings.Contains(text, databaseRule) || !strings.Contains(text, "get_database_request") {
		t.Fatalf("text %s", text)
	}
	if out["request_id"] != dbReqID || out["url"] != dbURL || len(out) != 3 {
		t.Fatalf("structured %v", out)
	}
}

func TestRequestDatabaseSetupArgs(t *testing.T) {
	const url = "postgres://user:hunter2@db/app"
	for name, change := range map[string]map[string]any{
		"bad project":     {"project_id": "nope"},
		"bad host":        {"host_id": "us1"},
		"bad name":        {"name": "My DB"},
		"a URL":           {"url_ref": url},
		"no key":          {"url_ref": "app-secrets"},
		"private set":     {"url_ref": "@web.DATABASE_URL"},
		"a read URL":      {"read_url_ref": url},
		"reason break":    {"reason": "a\nb"},
		"unknown setting": {"url": url},
	} {
		t.Run(name, func(t *testing.T) {
			cs, seen := vrSession(t, nil, dbReply)
			res, text, _ := callVR(t, cs, "request_database_setup", dbArgs(change))
			if !res.IsError || len(seen()) != 0 || strings.Contains(text, "hunter2") {
				t.Fatalf("got %s", text)
			}
		})
	}
}

// TestRequestDatabaseSetupNoSecret: the refusal names the secret and the tools
// that make it.
func TestRequestDatabaseSetupNoSecret(t *testing.T) {
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusBadRequest, `{"code":"bad_request","msg":"no secret app-secrets.DATABASE_URL in this project; save the database URL there first","payload":null}`
	})
	res, text, _ := callVR(t, cs, "request_database_setup", dbArgs(nil))
	if !res.IsError || !strings.Contains(text, "no secret app-secrets.DATABASE_URL in this project") || !strings.Contains(text, "request_env_value") {
		t.Fatalf("got %s", text)
	}
}

// TestRequestDatabaseSetupPlain: a plain key without a secret in it is refused
// with the way to put it right.
func TestRequestDatabaseSetupPlain(t *testing.T) {
	const msg = "app-secrets.DATABASE_URL is a plain value; save the database URL as a secret, or have it take the password with ${KEY} from a secret of the same env set"
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusBadRequest, `{"code":"bad_request","msg":"` + msg + `","payload":null}`
	})
	if res, text, _ := callVR(t, cs, "request_database_setup", dbArgs(nil)); !res.IsError || !strings.Contains(text, msg) {
		t.Fatalf("got %s", text)
	}
}

func TestGetDatabaseRequest(t *testing.T) {
	cs, seen := vrSession(t, nil, dbReply)
	res, text, out := callVR(t, cs, "get_database_request", map[string]any{"request_id": dbReqID})
	raw, _ := json.Marshal(out)
	if res.IsError || !strings.Contains(text, "database app: approved") || strings.Contains(string(raw), "planted") || len(out) != 9 {
		t.Fatalf("%s %s", text, raw)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/database-requests/"+dbReqID {
		t.Fatalf("calls %#v", calls)
	}
	cs, _ = vrSession(t, nil, func(*http.Request) (int, string) { return http.StatusOK, ok(`{"state":"filled"}`) })
	if res, _, _ := callVR(t, cs, "get_database_request", map[string]any{"request_id": dbReqID}); !res.IsError {
		t.Fatal("accepted an unknown state")
	}
}
