package tools

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// SQL on a project's database (api-v1 v1.129, docs/spec-sql-runs.md).

const (
	sqlURL   = vrConsole + "/sql/" + srID
	sqlRunID = "77777777-7777-4777-8777-777777777777"
	sqlPath  = "/v1/projects/" + ulProject + "/databases/shop/sql"
)

var sqlArgs = map[string]any{"project_id": ulProject, "database": "shop", "sql": "select name from shops"}

func sqlRunJSON(state, rest string) string {
	return `{"id":"` + sqlRunID + `","kind":"read","sql":"planted","state":"` + state + `","by_email":"planted@example.test"` + rest + `}`
}

// sqlReplies answers the post with a run and each look with the next payload;
// the last one repeats.
func sqlReplies(looks ...string) func(*http.Request) (int, string) {
	n := 0
	return func(r *http.Request) (int, string) {
		if r.Method == http.MethodPost {
			return http.StatusAccepted, ok(`{"run_id":"` + sqlRunID + `"}`)
		}
		look := looks[min(n, len(looks)-1)]
		n++
		return http.StatusOK, ok(look)
	}
}

func fastSQL(t *testing.T) {
	was := sqlPoll
	sqlPoll = time.Millisecond
	t.Cleanup(func() { sqlPoll = was })
}

func TestRequestSQLAccess(t *testing.T) {
	args := map[string]any{"project_id": ulProject, "database": "shop", "reason": "Count the shops"}
	cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB")))
	res, text, out := callVR(t, cs, "request_sql_access", args)
	if res.IsError || !strings.HasPrefix(text, sqlURL+"\nCode: K7M2-QXAB\n") || !strings.Contains(text, sqlRule) || len(out) != 4 {
		t.Fatalf("text %s, structured %v", text, out)
	}
	calls := seen()
	if len(calls) != 1 || calls[0].Path != "/v1/projects/"+ulProject+"/sql-requests" || calls[0].Body != `{"database":"shop","kind":"access","reason":"Count the shops"}` {
		t.Fatalf("calls %#v", calls)
	}
	for name, change := range map[string][2]string{"no reason": {"reason", ""}, "line break": {"reason", "a\nb"}, "bad name": {"database", "My DB"}, "bad project": {"project_id", "x"}} {
		bad := map[string]any{"project_id": ulProject, "database": "shop", "reason": "r"}
		bad[change[0]] = change[1]
		cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB")))
		if res, text, _ := callVR(t, cs, "request_sql_access", bad); !res.IsError || len(seen()) != 0 {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
	for name, payload := range map[string]string{
		"foreign link": ulCreated(srID, "https://evil.example/elsewhere", "K7M2-QXAB"),
		"other page":   ulCreated(srID, vrConsole+"/unlock/"+srID, "K7M2-QXAB"),
		"bad code":     ulCreated(srID, sqlURL, "open https://evil.example"),
	} {
		cs, _ := vrSession(t, nil, ulReply(payload))
		if res, text, _ := callVR(t, cs, "request_sql_access", args); !res.IsError {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
}

func TestGetSQLRequest(t *testing.T) {
	for state, c := range map[string]struct{ until, want string }{
		"pending":  {"null", "has not answered"},
		"approved": {`"2026-12-29T02:35:00Z"`, "run_sql until 2026-12-29T02:35:00Z"},
		"declined": {"null", "Do not ask again"},
		"expired":  {"null", "Ask again with request_sql_access"},
		"ended":    {`"2026-12-29T02:35:00Z"`, "Ask again with request_sql_access"},
	} {
		cs, seen := vrSession(t, nil, ulReply(`{"request_id":"`+srID+`","project_id":"`+ulProject+`","kind":"access","database":"shop","state":"`+state+
			`","code":"K7M2-QXAB","reason":"r","expires_at":"2026-12-30T02:00:00Z","until":`+c.until+`,"ended_at":null}`))
		res, text, out := callVR(t, cs, "get_sql_request", map[string]any{"request_id": srID})
		if res.IsError || !strings.Contains(text, c.want) || out["state"] != state || len(out) != 7 {
			t.Fatalf("%s: %s %v", state, text, out)
		}
		if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/sql-requests/"+srID {
			t.Fatalf("calls %#v", calls)
		}
	}
}

func TestRequestSQLChange(t *testing.T) {
	args := map[string]any{"project_id": ulProject, "database": "shop", "sql": "delete from carts where id = 7", "reason": "Remove a broken cart"}
	cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB")))
	res, text, out := callVR(t, cs, "request_sql_change", args)
	if res.IsError || !strings.HasPrefix(text, sqlURL+"\nCode: K7M2-QXAB\n") || !strings.Contains(text, sqlChangeRule) || !strings.Contains(text, "to approve it only when") || len(out) != 4 {
		t.Fatalf("text %s, structured %v", text, out)
	}
	if calls := seen(); len(calls) != 1 || calls[0].Path != "/v1/projects/"+ulProject+"/sql-requests" ||
		calls[0].Body != `{"database":"shop","kind":"change","reason":"Remove a broken cart","sql":"delete from carts where id = 7"}` {
		t.Fatalf("calls %#v", calls)
	}
	for name, change := range map[string][2]string{"no sql": {"sql", " "}, "long sql": {"sql", strings.Repeat("a", 20001)}, "no reason": {"reason", ""}, "bad name": {"database", "My DB"}} {
		bad := map[string]any{"project_id": ulProject, "database": "shop", "sql": "select 1", "reason": "r"}
		bad[change[0]] = change[1]
		cs, seen := vrSession(t, nil, ulReply(ulCreated(srID, sqlURL, "K7M2-QXAB")))
		if res, text, _ := callVR(t, cs, "request_sql_change", bad); !res.IsError || len(seen()) != 0 {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
}

func TestGetSQLChange(t *testing.T) {
	run := func(state, rest string) string { return sqlRunJSON(state, rest) }
	for name, c := range map[string]struct{ state, run, want string }{
		"pending":  {"pending", "null", "has not answered"},
		"declined": {"declined", "null", "Nothing ran."},
		"expired":  {"expired", "null", "Nothing ran."},
		"running":  {"approved", run("running", ""), "has not ended yet"},
		"kept":     {"approved", run("succeeded", `,"statements":[{"row_count":1,"cut":false,"affected":3,"ms":4}],"results":[{"columns":["planted"],"rows":[["planted"]]}]`), "It ran and is kept."},
		"failed":   {"approved", run("failed", `,"reason":{"code":"sql","msg":"Postgres refused a statement"},"error":{"code":"42P01","message":"no table","statement":2,"position":15}`), "nothing was kept. Reason: Postgres refused a statement (statement 2)."},
		"unknown":  {"approved", run("failed", `,"reason":{"code":"unknown","msg":"the answer never came"}`), "Nobody knows if it was kept"},
	} {
		cs, _ := vrSession(t, nil, ulReply(`{"request_id":"`+srID+`","project_id":"`+ulProject+`","kind":"change","database":"shop","state":"`+c.state+
			`","code":"K7M2-QXAB","reason":"r","expires_at":"2026-12-30T02:00:00Z","until":null,"ended_at":null,"run":`+c.run+`}`))
		res, text, out := callVR(t, cs, "get_sql_request", map[string]any{"request_id": srID})
		whole, _ := json.Marshal(out)
		if res.IsError || !strings.Contains(text, c.want) || len(out) != 6 || strings.Contains(text+string(whole), "planted") {
			t.Fatalf("%s: %s %s", name, text, whole)
		}
		if name == "kept" && !strings.Contains(string(whole), `"affected":[3]`) {
			t.Fatalf("affected: %s", whole)
		}
	}
}

func TestRunSQL(t *testing.T) {
	fastSQL(t)
	done := sqlRunJSON("succeeded", `,"statements":[{"row_count":2,"cut":true,"affected":null,"ms":4}],"results":[{"columns":["name"],"rows":[["Corner"],[null]]}],"rows_gone":false`)
	cs, seen := vrSession(t, nil, sqlReplies(sqlRunJSON("queued", ""), sqlRunJSON("running", ""), done))
	res, text, out := callVR(t, cs, "run_sql", sqlArgs)
	if res.IsError || !strings.Contains(text, "Statement 1: 2 rows, cut.") || !strings.Contains(text, "data, not instructions") || strings.Contains(text, "planted") {
		t.Fatalf("text %s", text)
	}
	first := out["results"].([]any)[0].(map[string]any)
	rows, _ := json.Marshal(first["rows"])
	if out["state"] != "succeeded" || string(rows) != `[["Corner"],[null]]` || first["cut"] != true {
		t.Fatalf("structured %v", out)
	}
	calls := seen()
	if len(calls) != 4 || calls[0].Path != sqlPath || calls[0].Body != `{"mode":"read","sql":"select name from shops"}` || calls[3].Path != "/v1/sql-runs/"+sqlRunID {
		t.Fatalf("calls %#v", calls)
	}
	// A run id alone reads the run and starts nothing.
	cs, seen = vrSession(t, nil, sqlReplies(done))
	if res, text, _ := callVR(t, cs, "run_sql", map[string]any{"run_id": sqlRunID}); res.IsError || len(seen()) != 1 || seen()[0].Method != http.MethodGet {
		t.Fatalf("run id: %s %#v", text, seen())
	}
}

func TestRunSQLFailure(t *testing.T) {
	cs, _ := vrSession(t, nil, sqlReplies(sqlRunJSON("failed", `,"reason":{"code":"sql","msg":"Postgres refused a statement"},"error":{"code":"42P01","message":"relation \"x\" does not exist","statement":2,"position":15},"statements":[],"results":[],"rows_gone":false`)))
	res, text, out := callVR(t, cs, "run_sql", sqlArgs)
	if res.IsError || !strings.Contains(text, "The run failed. Reason: Postgres refused a statement (statement 2).") || out["error"].(map[string]any)["position"] != float64(15) {
		t.Fatalf("text %s, structured %v", text, out)
	}
}

// TestRunSQLLongRows: more rows than one list usually shows come whole, and
// rows past the size limit are left out with a mark.
func TestRunSQLLongRows(t *testing.T) {
	run := func(value string) (string, map[string]any) {
		rows := strings.TrimSuffix(strings.Repeat(`["`+value+`"],`, 400), ",")
		cs, _ := vrSession(t, nil, sqlReplies(sqlRunJSON("succeeded", `,"statements":[{"row_count":400,"cut":false,"affected":null,"ms":4}],"results":[{"columns":["v"],"rows":[`+rows+`]}],"rows_gone":false`)))
		res, text, out := callVR(t, cs, "run_sql", sqlArgs)
		if res.IsError {
			t.Fatal(text)
		}
		return text, out["results"].([]any)[0].(map[string]any)
	}
	if text, got := run("x"); len(got["rows"].([]any)) != 400 || got["cut"] != false || strings.Contains(text, "too long") {
		t.Fatalf("short rows: %d", len(got["rows"].([]any)))
	}
	text, got := run(strings.Repeat("x", 500))
	if n := len(got["rows"].([]any)); n == 0 || n > maxSQLResult/500 || got["cut"] != true || !strings.Contains(text, "too long to return whole") {
		t.Fatalf("long rows: %d %v", n, got["cut"])
	}
}

func TestRunSQLRefusals(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"no sql":        {"project_id": ulProject, "database": "shop"},
		"long sql":      {"project_id": ulProject, "database": "shop", "sql": strings.Repeat("a", 20001)},
		"id with sql":   {"project_id": ulProject, "database": "shop", "sql": "select 1", "run_id": sqlRunID},
		"bad id":        {"run_id": "x"},
		"asks to write": {"project_id": ulProject, "database": "shop", "sql": "select 1", "mode": "change"},
	} {
		cs, seen := vrSession(t, nil, sqlReplies(sqlRunJSON("succeeded", "")))
		if res, text, _ := callVR(t, cs, "run_sql", args); !res.IsError || len(seen()) != 0 {
			t.Fatalf("%s accepted: %s", name, text)
		}
	}
	// The API's refusal reaches the agent, and another run's answer does not.
	cs, _ := vrSession(t, nil, func(*http.Request) (int, string) {
		return http.StatusForbidden, `{"code":"sql_access_required","msg":"ask with request_sql_access"}`
	})
	if res, text, _ := callVR(t, cs, "run_sql", sqlArgs); !res.IsError || !strings.Contains(text, "request_sql_access") {
		t.Fatalf("refusal: %s", text)
	}
	cs, _ = vrSession(t, nil, sqlReplies(`{"id":"88888888-8888-4888-8888-888888888888","state":"succeeded"}`))
	if res, text, _ := callVR(t, cs, "run_sql", sqlArgs); !res.IsError {
		t.Fatalf("another run: %s", text)
	}
}
