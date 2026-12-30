package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// SQL runs (api-v1 v1.129, docs/spec-sql-runs.md). The database is not
// here: the host's answer is what the program would have sent. What the
// program does with Postgres is tested in backup/.

// sqlFixture is a bkFixture whose host runs the query mode. answer makes each
// answer; nil is one row with the value 1.
type sqlFixture struct {
	*bkFixture
	queries []backup.Query
	tokens  []string
	answer  func(backup.Query) backup.Answer
	// raw, when set, is sent in place of the answer.
	raw string
}

func newSQLFixture(t *testing.T) *sqlFixture {
	t.Helper()
	f := &sqlFixture{bkFixture: newBKFixture(t)}
	f.srv.ConsoleOrigin = testConsoleOrigin
	f.put("")
	f.onDeploy(f.box)
	return f
}

// box is the container of a SQL run.
func (f *sqlFixture) box(task map[string]any) map[string]any {
	env := bkEnv(task)
	if env[backup.EnvMode] != backup.ModeQuery {
		return f.good(task)
	}
	link, _ := env[backup.EnvAPILink].(string)
	if !strings.HasSuffix(link, "/v1/sql-jobs/current") || strings.Contains(link, "?") {
		f.t.Errorf("link %q", link)
	}
	token := env[backup.EnvAPIToken].(string)
	f.mu.Lock()
	f.tokens = append(f.tokens, token)
	answer, raw := f.answer, f.raw
	f.mu.Unlock()
	status, body := f.job(http.MethodGet, token, "")
	if status != http.StatusOK {
		f.t.Errorf("job read: %d %s", status, body)
		return bkFailed(string(backup.ReasonAPI))(task)
	}
	var q backup.Query
	if err := json.Unmarshal([]byte(body), &q); err != nil {
		f.t.Error(err)
	}
	f.mu.Lock()
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	if again, _ := f.job(http.MethodGet, token, ""); again != http.StatusNotFound {
		f.t.Errorf("a second read of the statement: %d", again)
	}
	if raw == "" {
		a := sqlRow("1")
		if answer != nil {
			a = answer(q)
		} else if q.Kind == backup.QueryTables {
			a = backup.Answer{Tables: []backup.SQLTable{{Schema: "public", Name: "orders", Columns: []string{"id"}}}}
		}
		a.V = 1
		b, _ := json.Marshal(a)
		raw = string(b)
	}
	if status, body = f.job(http.MethodPut, token, raw); status != http.StatusNoContent {
		f.t.Errorf("job write: %d %s", status, body)
	}
	if again, _ := f.job(http.MethodPut, token, raw); again != http.StatusNotFound {
		f.t.Errorf("a second answer: %d", again)
	}
	return bkReply(task, 0, `result {"v":1,"ok":true,"mode":"query"}`)
}

// job is a call of the container: no session, only its token.
func (f *sqlFixture) job(method, token, body string) (int, string) {
	req, err := http.NewRequest(method, f.http.URL+"/v1/sql-jobs/current", strings.NewReader(body))
	if err != nil {
		f.t.Error(err)
		return 0, ""
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := f.client.Do(req)
	if err != nil {
		f.t.Error(err)
		return 0, ""
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

// deploys is the tasks of runs the host got, oldest first.
func (f *sqlFixture) deploys() []map[string]any {
	var out []map[string]any
	for i, kind := range f.tasks.kinds() {
		if kind == "image_deploy" {
			out = append(out, f.tasks.raw(i))
		}
	}
	return out
}

func sqlRow(values ...string) backup.Answer {
	st := backup.Statement{MS: 3}
	n := int64(1)
	st.Affected = &n
	row := []*string{}
	for i := range values {
		st.Columns = append(st.Columns, "c"+string(rune('a'+i)))
		row = append(row, &values[i])
	}
	st.Rows = [][]*string{row}
	return backup.Answer{Statements: []backup.Statement{st}}
}

func (f *sqlFixture) answers(fn func(backup.Query) backup.Answer) {
	f.mu.Lock()
	f.answer = fn
	f.mu.Unlock()
}

func (f *sqlFixture) want(tok, method, path, body string, status int, code string) map[string]any {
	f.t.Helper()
	got, env, raw := pkCall(f.t, f.world, tok, method, path, body)
	if got != status || status != http.StatusNoContent && env.Code != code {
		f.t.Fatalf("%s %s: %d %s, want %d %s", method, path, got, raw, status, code)
	}
	if env.Code != "ok" {
		return map[string]any{"msg": env.Msg}
	}
	out, _ := env.Payload.(map[string]any)
	return out
}

func sqlBody(text string) string {
	b, _ := json.Marshal(map[string]string{"sql": text, "mode": "read"})
	return string(b)
}

// ask starts a run and lets the host do it.
func (f *sqlFixture) ask(tok, text string) string {
	f.t.Helper()
	id := f.want(tok, http.MethodPost, f.path("/shop/sql"), sqlBody(text), http.StatusAccepted, "ok")["run_id"].(string)
	f.sweep()
	return "/v1/sql-runs/" + id
}

func (f *sqlFixture) read(tok, run string) map[string]any {
	f.t.Helper()
	return f.want(tok, http.MethodGet, run, "", http.StatusOK, "ok")
}

func (f *sqlFixture) requests() string {
	return "/v1/projects/" + f.sc.project.ID.String() + "/sql-requests"
}

// swept calls fn while the sweep runs, as the server does it: a request waits
// for the check of its login.
func (f *sqlFixture) swept(fn func()) {
	done := make(chan struct{})
	swept := make(chan struct{})
	go func() {
		defer close(swept)
		for {
			select {
			case <-done:
				return
			case <-time.After(20 * time.Millisecond):
				f.sweep()
			}
		}
	}()
	fn()
	close(done)
	<-swept
}

// request asks for an access and returns the path of the request.
func (f *sqlFixture) request(agent string) (path string) {
	f.t.Helper()
	f.swept(func() {
		out := f.want(agent, http.MethodPost, f.requests(), `{"kind":"access","database":"shop","reason":"look at orders"}`, http.StatusCreated, "ok")
		path = "/v1/sql-requests/" + out["request_id"].(string)
		if out["url"] != testConsoleOrigin+"/sql/"+out["request_id"].(string) {
			f.t.Errorf("url %v", out["url"])
		}
	})
	return path
}

func (f *sqlFixture) approve(path string) {
	f.t.Helper()
	_, _, raw := pkCall(f.t, f.world, f.tok, http.MethodPost, path+"/challenge", "")
	f.want(f.tok, http.MethodPost, path+"/approve", `{"credential":`+string(f.phone.Assert(optionsOf(f.t, raw)))+`}`, http.StatusOK, "ok")
}

// allowed is an agent connection with an open access.
func (f *sqlFixture) allowed() (agent, path string) {
	f.t.Helper()
	agent, _ = f.connect(f.t, f.owner.ID, "Claude", f.at)
	path = f.request(agent)
	f.approve(path)
	return agent, path
}

func (f *sqlFixture) state(agent, path string) string {
	f.t.Helper()
	return f.want(agent, http.MethodGet, path, "", http.StatusOK, "ok")["state"].(string)
}

// TestSQLRun: a person's read, from the page to the rows, once.
func TestSQLRun(t *testing.T) {
	f := newSQLFixture(t)
	text := "select 'marker-text' from orders"
	run := f.ask(f.tok, text)
	got := f.read(f.tok, run)
	if got["state"] != "succeeded" || got["sql"] != text || got["via"] != "console" || got["login"] != "full" || got["privileged"] != false || got["rows_gone"] != false {
		t.Fatalf("run %v", got)
	}
	result := got["results"].([]any)[0].(map[string]any)
	if result["columns"].([]any)[0] != "ca" || result["rows"].([]any)[0].([]any)[0] != "1" {
		t.Fatalf("result %v", result)
	}
	// The rows are read once and are not kept.
	if again := f.read(f.tok, run); again["rows_gone"] != true || len(again["results"].([]any)) != 0 || len(again["statements"].([]any)) != 1 {
		t.Fatalf("second read %v", again)
	}
	if q := f.queries[0]; q.SQL != text || q.Kind != backup.QueryRead || q.RefusePrivileged || q.RefuseDeploybot {
		t.Fatalf("query %+v", q)
	}
	// The container has a name of its own, 64 MB, and only the link: neither
	// the text nor the token is in anything but its secret values.
	task := f.deploys()[0]
	spec := task["spec"].(map[string]any)
	raw, _ := json.Marshal(task)
	if spec["entry"] != "deploybot-backup-shop-sql" || strings.Contains(string(raw), "marker-text") {
		t.Fatalf("task %s", raw)
	}
	keys, _ := json.Marshal(spec["secret_keys"])
	for _, key := range []string{backup.EnvAPIToken, backup.EnvDatabaseURL, backup.EnvPassword} {
		if !strings.Contains(string(keys), key) {
			t.Errorf("%s is not a secret value", key)
		}
	}
	for _, token := range f.tokens {
		if strings.Contains(f.logs.String(), token) {
			t.Error("the job token is in the log")
		}
	}
	if strings.Contains(f.logs.String(), "marker-text") {
		t.Error("the statement is in the log")
	}
	list := f.want(f.tok, http.MethodGet, f.path("/shop/sql-runs"), "", http.StatusOK, "ok")
	login := list["login"].(map[string]any)
	if len(list["items"].([]any)) != 1 || login["which"] != "full" || login["ref"] != "db.URL" || login["privileged"] != false || list["blocked"] != nil {
		t.Fatalf("history %v", list)
	}
	rows := f.mem.AllAudits()
	i := slices.IndexFunc(rows, func(a store.AuditEntry) bool { return a.Action == audit.ActionSQLRun })
	if i < 0 || strings.Contains(string(rows[i].Detail), "marker") || !strings.Contains(string(rows[i].Detail), `"kind":"read"`) {
		t.Fatalf("audit %+v", rows)
	}
	if left, _ := f.mem.ListSQLCleanups(context.Background()); len(left) != 0 {
		t.Fatal("the container was not removed")
	}

	// The list of tables is a run too.
	id := f.want(f.tok, http.MethodGet, f.path("/shop/tables"), "", http.StatusAccepted, "ok")["run_id"].(string)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); got["tables"].([]any)[0].(map[string]any)["name"] != "orders" {
		t.Fatalf("tables %v", got)
	}
}

// TestSQLRunRefusals: who may not run SQL, and what is not run.
func TestSQLRunRefusals(t *testing.T) {
	f := newSQLFixture(t)
	path, runs, tables := f.path("/shop/sql"), f.path("/shop/sql-runs"), f.path("/shop/tables")
	run := f.ask(f.tok, "select 1")
	stranger := f.token(f.user("x@ex.com", "X").ID)
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	viewerAgent, _ := f.connect(t, f.reader.ID, "Claude", f.at)
	// The demo's account: an admin of the project from outside the organization.
	demo := f.user("demo@ex.com", "Demo")
	f.mem.SetOutside(f.sc.project.ID, demo.ID, "admin")
	demoAgent, _ := f.connect(t, demo.ID, "Demo", f.at)
	f.want(demoAgent, http.MethodPost, f.requests(), `{"kind":"access","database":"shop","reason":"x"}`, 403, "forbidden")
	for _, c := range []struct {
		who, tok string
		status   int
		code     string
	}{
		{"viewer", f.viewer, 403, "forbidden"}, {"viewer's agent", viewerAgent, 403, "forbidden"}, {"stranger", stranger, 404, "not_found"},
		{"demo account", f.token(demo.ID), 403, "forbidden"}, {"demo account's agent", demoAgent, 403, "forbidden"},
		{"agent without access", agent, 403, "forbidden"}, {"agent without a connection", f.mcp, 403, "forbidden"},
	} {
		f.want(c.tok, http.MethodPost, path, sqlBody("select 1"), c.status, c.code)
		f.want(c.tok, http.MethodGet, runs, "", c.status, c.code)
		f.want(c.tok, http.MethodGet, tables, "", c.status, c.code)
		f.want(c.tok, http.MethodGet, run, "", 404, "not_found")
	}
	if status, _, _ := pkCall(t, f.world, "", http.MethodPost, path, sqlBody("select 1")); status != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", status)
	}
	for _, bad := range []string{`{"sql":"select 1","mode":"write"}`, `{"sql":"select 1","mode":"dump"}`, `{"sql":"select 1"}`, sqlBody(""), sqlBody("delete from orders"),
		sqlBody("select 1; COMMIT and chain"), sqlBody(strings.Repeat("select 1;", 21)), sqlBody("select '" + strings.Repeat("x", 20000) + "'")} {
		f.want(f.tok, http.MethodPost, path, bad, 400, "bad_request")
	}
	if msg := f.want(f.tok, http.MethodPost, path, sqlBody("select 1; delete from orders"), 400, "bad_request")["msg"].(string); !strings.Contains(msg, "statement 2 starts with DELETE") {
		t.Fatalf("message %q", msg)
	}
	f.want(f.tok, http.MethodPost, f.path("/none/sql"), sqlBody("select 1"), 404, "not_found")

	// One at a time, then the hourly limit, then the passkey check.
	f.want(f.tok, http.MethodPost, path, sqlBody("select 1"), 202, "ok")
	f.want(f.tok, http.MethodPost, path, sqlBody("select 1"), 409, "conflict")
	f.sweep()
	setLimits(t, f.srv, map[string]string{limits.SQLRuns: "5"})
	for range 3 {
		f.ask(f.tok, "select 1")
	}
	f.want(f.tok, http.MethodPost, path, sqlBody("select 1"), 429, "rate_limited")
	f.later(6 * time.Minute)
	f.want(f.tok, http.MethodPost, path, sqlBody("select 1"), 403, "step_up_required")
	f.want(f.tok, http.MethodGet, tables, "", 403, "step_up_required")
}

// TestSQLJobToken: the two routes without a session give nothing away.
func TestSQLJobToken(t *testing.T) {
	f := newSQLFixture(t)
	other, _, _ := secret.NewToken()
	for _, token := range []string{"", "x", other, f.tok} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			if status, body := f.job(method, token, `{"v":1}`); status != http.StatusNotFound {
				t.Errorf("%s: %d %s", method, status, body)
			}
		}
	}
	for _, c := range []struct{ name, raw string }{
		{"not JSON", "x"}, {"unknown field", `{"v":1,"mode":"change"}`}, {"more statements than sent", `{"v":1,"statements":[{"ms":1},{"ms":1}]}`},
		{"too long", `{"v":1,"message":"` + strings.Repeat("x", backup.MaxAnswerBody) + `"}`},
	} {
		f.mu.Lock()
		f.raw = c.raw
		f.mu.Unlock()
		if got := f.read(f.tok, f.ask(f.tok, "select 1")); noteCode(got["reason"]) != reasonSQLAnswer || len(got["results"].([]any)) != 0 {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// A container that never reads its statement, and one that never answers.
	for _, read := range []bool{false, true} {
		f.onDeploy(func(task map[string]any) map[string]any {
			if read {
				f.job(http.MethodGet, bkEnv(task)[backup.EnvAPIToken].(string), "")
			}
			return bkFailed(string(backup.ReasonConnect))(task)
		})
		got := f.read(f.tok, f.ask(f.tok, "select 1"))
		if got["state"] != "failed" || noteCode(got["reason"]) != string(backup.ReasonConnect) {
			t.Fatalf("no answer: %v", got)
		}
	}
}

// TestSQLError: a refused statement says where, and the page learns that the
// login is privileged.
func TestSQLError(t *testing.T) {
	f := newSQLFixture(t)
	f.answers(func(backup.Query) backup.Answer {
		return backup.Answer{Reason: backup.ReasonFailed, Code: "42703", Statement: 1, Message: "column x does not exist" + strings.Repeat("!", 700), Position: 8, Privileged: true}
	})
	got := f.read(f.tok, f.ask(f.tok, "select x"))
	e := got["error"].(map[string]any)
	if noteCode(got["reason"]) != "failed" || e["code"] != "42703" || e["position"] != float64(8) || len([]rune(e["message"].(string))) != maxSQLMessage+1 || got["privileged"] != true {
		t.Fatalf("run %v", got)
	}
}

// TestSQLWaits: what keeps a run from starting, and what ends it.
func TestSQLWaits(t *testing.T) {
	f := newSQLFixture(t)
	f.onDeploy(hostBusy)
	run := f.ask(f.tok, "select 1")
	if got := f.read(f.tok, run); got["state"] != "queued" || noteCode(got["wait"]) != waitHostBusy {
		t.Fatalf("busy host: %v", got)
	}
	f.later(sqlWaitLimit + time.Second)
	f.sweep()
	if got := f.read(f.tok, run); noteCode(got["reason"]) != reasonRunWaited {
		t.Fatalf("waited: %v", got)
	}
	f.onDeploy(f.box)
	status, env := passkeyCheck(t, f.world, f.tok, f.phone)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	// The login changes between the request and the start.
	id := f.want(f.tok, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 202, "ok")["run_id"].(string)
	yes := true
	putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "PASSWORD", "another", &yes)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); noteCode(got["reason"]) != reasonSQLChanged {
		t.Fatalf("changed login: %v", got)
	}

	// Nobody reads the rows in time.
	run = f.ask(f.tok, "select 1")
	f.later(sqlResultTTL + time.Second)
	f.sweep()
	if got := f.read(f.tok, run); got["rows_gone"] != true {
		t.Fatalf("old rows: %v", got)
	}
}

// TestSQLAccess: an agent reads after the person's passkey, through its own
// connection, for 30 minutes, and sees no secret of the project.
func TestSQLAccess(t *testing.T) {
	f := newSQLFixture(t)
	mine := f.ask(f.tok, "select 'typed by the person'")
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	other, _ := f.connect(t, f.owner.ID, "Other", f.at)
	f.want(f.tok, http.MethodPost, f.requests(), `{"kind":"access","database":"shop","reason":"x"}`, 403, "forbidden")
	for _, bad := range []string{`{"kind":"change","database":"shop","reason":"x"}`, `{"kind":"change","database":"shop","sql":"commit","reason":"x"}`, `{"kind":"access","database":"shop","sql":"select 1","reason":"x"}`, `{"kind":"access","database":"shop","reason":" "}`} {
		f.want(agent, http.MethodPost, f.requests(), bad, 400, "bad_request")
	}
	path := f.request(agent)
	page := f.want(f.tok, http.MethodGet, path+"/page", "", 200, "ok")
	if page["state"] != "pending" || page["database"] != "shop" || page["blocked"] != "" || page["login"].(map[string]any)["privileged"] != false || page["client"].(map[string]any)["new"] != true {
		t.Fatalf("page %v", page)
	}
	for _, step := range []string{"/page", "/challenge", "/approve", "/decline", "/end"} {
		method := http.MethodPost
		if step == "/page" {
			method = http.MethodGet
		}
		f.want(agent, method, path+step, "", 403, "forbidden")
	}
	f.want(f.tok, http.MethodPost, path+"/approve", `{}`, 403, "step_up_required")
	f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
	f.approve(path)
	f.want(f.tok, http.MethodPost, path+"/approve", `{}`, 409, "conflict")

	// bkPassword is a saved secret, and so is the start of it at a cut.
	long := strings.Repeat("y", backup.MaxValueChars-8) + bkPassword[:8] + "…"
	f.answers(func(q backup.Query) backup.Answer {
		if !q.RefusePrivileged || !q.RefuseDeploybot {
			t.Errorf("query %+v", q)
		}
		a := sqlRow("pw="+bkPassword, long, "fine")
		a.Statements[0].Columns[2] = bkPassword
		return a
	})
	run := f.ask(agent, "select '"+bkPassword+"'")
	f.want(f.tok, http.MethodGet, run, "", 404, "not_found")
	f.want(other, http.MethodGet, run, "", 404, "not_found")
	f.want(agent, http.MethodGet, mine, "", 404, "not_found")
	status, env, raw := pkCall(t, f.world, agent, http.MethodGet, run, "")
	if status != 200 || strings.Contains(raw, bkPassword[:8]) {
		t.Fatalf("a secret reached the agent: %s", raw)
	}
	got := env.Payload.(map[string]any)
	row := got["results"].([]any)[0].(map[string]any)["rows"].([]any)[0].([]any)
	if row[0] != "pw=[REDACTED]" || row[2] != "fine" || got["sql"] != "select '[REDACTED]'" || got["client_name"] != "Claude" {
		t.Fatalf("run %v", got)
	}
	list := f.want(agent, http.MethodGet, f.path("/shop/sql-runs"), "", 200, "ok")
	if raw, _ := json.Marshal(list); len(list["items"].([]any)) != 1 || strings.Contains(string(raw), "typed by the person") || strings.Contains(string(raw), bkPassword) {
		t.Fatalf("the agent's history: %s", raw)
	}
	f.want(other, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
	for _, mode := range []string{"try", "change"} {
		f.want(agent, http.MethodPost, f.path("/shop/sql"), `{"sql":"select 1","mode":"`+mode+`"}`, 403, "forbidden")
	}

	access := f.want(f.tok, http.MethodGet, f.path("/shop/sql-runs"), "", 200, "ok")["access"].([]any)[0].(map[string]any)
	if access["client_name"] != "Claude" {
		t.Fatalf("open access %v", access)
	}
	f.want(f.tok, http.MethodPost, "/v1/sql-requests/"+access["id"].(string)+"/end", "", 204, "")
	f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
	f.want(agent, http.MethodGet, run, "", 403, "forbidden")
	if f.state(agent, path) != "ended" {
		t.Fatal("not ended")
	}

	// It is over after 30 minutes, whatever it was used for.
	path = f.request(agent)
	f.approve(path)
	f.later(29 * time.Minute)
	f.ask(agent, "select 1")
	f.later(time.Minute)
	f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
}

func changed(q backup.Query) backup.Answer {
	n := int64(3)
	return backup.Answer{Kept: q.Kind == backup.QueryChange, Statements: []backup.Statement{{Affected: &n, MS: 2}}}
}

// keep answers the prompt for keeping a change on shop.
func (f *sqlFixture) keep() string {
	f.t.Helper()
	_, _, raw := pkCall(f.t, f.world, f.tok, http.MethodPost, "/v1/me/passkey-prompt", `{"action":"sql_change","target":"`+f.sc.project.ID.String()+`/shop"}`)
	return string(f.phone.Assert(optionsOf(f.t, raw)))
}

// TestSQLChange: a person tries statements and then keeps them, each kept run
// with a passkey of its own, through the login that may write.
func TestSQLChange(t *testing.T) {
	f := newSQLFixture(t)
	f.answers(changed)
	const text = "delete from orders"
	body := func(mode, credential string) string {
		if credential != "" {
			credential = `,"credential":` + credential
		}
		return `{"sql":"` + text + `","mode":"` + mode + `"` + credential + `}`
	}
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), body("read", ""), 400, "bad_request")
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), `{"sql":"commit","mode":"change"}`, 400, "bad_request")
	id := f.want(f.tok, http.MethodPost, f.path("/shop/sql"), body("try", ""), 202, "ok")["run_id"].(string)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); got["state"] != "succeeded" || got["kind"] != "try" || got["login"] != "full" || got["statements"].([]any)[0].(map[string]any)["affected"] != 3.0 {
		t.Fatalf("try %v", got)
	}
	// The check of the session does not count.
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), body("change", ""), 403, "step_up_required")
	credential := f.keep()
	// A refusal that was known before does not use the answer up.
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 202, "ok")
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), body("change", credential), 409, "conflict")
	f.sweep()
	id = f.want(f.tok, http.MethodPost, f.path("/shop/sql"), body("change", credential), 202, "ok")["run_id"].(string)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); got["state"] != "succeeded" || got["kind"] != "change" {
		t.Fatalf("change %v", got)
	}
	if status, _, _ := pkCall(t, f.world, f.tok, http.MethodPost, f.path("/shop/sql"), body("change", credential)); status == 202 {
		t.Fatal("one passkey answer kept two changes")
	}
	// A prompt for another database is no answer for this one.
	_, _, raw := pkCall(t, f.world, f.tok, http.MethodPost, "/v1/me/passkey-prompt", `{"action":"sql_change","target":"`+f.sc.project.ID.String()+`/other"}`)
	if status, _, _ := pkCall(t, f.world, f.tok, http.MethodPost, f.path("/shop/sql"), body("change", string(f.phone.Assert(optionsOf(t, raw))))); status == 202 {
		t.Fatal("the prompt of another database was taken")
	}
	f.want(f.tok, http.MethodPost, "/v1/me/passkey-prompt", `{"action":"sql_change","target":"shop"}`, 400, "bad_request")
	if len(f.queries) != 3 {
		t.Fatalf("%d runs reached the host", len(f.queries))
	}
}

// TestSQLChangeUnknown: when the answer of a change never comes, nobody says
// that nothing was kept.
func TestSQLChangeUnknown(t *testing.T) {
	f := newSQLFixture(t)
	f.raw = "not an answer"
	id := f.want(f.tok, http.MethodPost, f.path("/shop/sql"), `{"sql":"delete from orders","mode":"change","credential":`+f.keep()+`}`, 202, "ok")["run_id"].(string)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); got["state"] != "failed" || got["reason"].(map[string]any)["code"] != "unknown" {
		t.Fatalf("an answer that is none: %v", got)
	}
	ctx := context.Background()
	db, err := f.srv.Store.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, read := range []bool{false, true} {
		run := store.SQLRun{ID: uuid.New(), DatabaseID: db.ID, UserID: &f.owner.ID, Via: "console", Kind: backup.QueryChange, SQL: "delete from orders", Login: "full", SeenHash: "x", HostID: db.HostID, CreatedAt: f.srv.now()}
		if err := f.srv.Store.QueueSQLRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		now, task, end := f.srv.now(), uuid.New(), f.srv.now().Add(time.Minute)
		if err := f.srv.Store.StartSQLRun(ctx, run.ID, db.HostID, store.SQLStart{JobHash: secret.Hash("job"), TaskID: &task, StartedAt: &now, DeadlineAt: &end}); err != nil {
			t.Fatal(err)
		}
		if read {
			if _, err := f.srv.Store.TakeSQLJob(ctx, secret.Hash("job"), now, end); err != nil {
				t.Fatal(err)
			}
		}
		f.srv.finishSQL(run, nil, store.SQLFinish{Reason: reasonRunNoResult})
		got, err := f.srv.Store.GetSQLRun(ctx, run.ID)
		if want := map[bool]string{false: reasonRunNoResult, true: "unknown"}[read]; err != nil || got.Reason != want {
			t.Fatalf("read %v: %q %v, want %q", read, got.Reason, err, want)
		}
	}
}

// TestSQLChangeKeysDown: a change that was made while its rows can't be sealed
// ends with its counts and without the rows.
func TestSQLChangeKeysDown(t *testing.T) {
	f := newSQLFixture(t)
	f.answers(func(q backup.Query) backup.Answer {
		k, aws := kmsBox(t)
		aws.Fail("DisabledException")
		f.srv.Secrets = k
		return changed(q)
	})
	id := f.want(f.tok, http.MethodPost, f.path("/shop/sql"), `{"sql":"delete from orders","mode":"change","credential":`+f.keep()+`}`, 202, "ok")["run_id"].(string)
	f.sweep()
	run, err := f.srv.Store.GetSQLRun(t.Context(), uuid.MustParse(id))
	if err != nil || run.State != store.RunSucceeded || run.Reason != "" || len(run.Statements) != 1 || *run.Statements[0].Affected != 3 {
		t.Fatalf("%+v %v", run, err)
	}
	if rows, err := f.srv.takeSQLRows(t.Context(), run.ID); rows != nil || err != nil {
		t.Fatalf("rows %v %v", rows, err)
	}
}

func TestSQLRequestsAnHour(t *testing.T) {
	f := newSQLFixture(t)
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	setLimits(t, f.srv, map[string]string{limits.SQLRequests: "2"})
	const change = `{"kind":"change","database":"shop","sql":"delete from orders","reason":"old rows"}`
	for range 2 {
		f.want(agent, http.MethodPost, f.requests(), change, http.StatusCreated, "ok")
	}
	f.want(agent, http.MethodPost, f.requests(), change, http.StatusTooManyRequests, "rate_limited")
}

// TestSQLProposal: an agent proposes statements, the person tries them, and
// they run once, as the person, after a passkey.
func TestSQLProposal(t *testing.T) {
	f := newSQLFixture(t)
	f.answers(changed)
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	propose := func(sql string) string {
		b, _ := json.Marshal(map[string]string{"kind": "change", "database": "shop", "sql": sql, "reason": "old rows"})
		return "/v1/sql-requests/" + f.want(agent, http.MethodPost, f.requests(), string(b), 201, "ok")["request_id"].(string)
	}
	// The person must see what runs: no text that hides or turns a part of it.
	for _, hidden := range []string{"delete from orders -- \u202e", "delete from ord\u200bers", "delete from orders\x1b[2K",
		"delete from orders\rwhere true", "delete from orders\r\r\nwhere true", "delete from ord\u3164ers", "delete from ord\ufe0fers"} {
		b, _ := json.Marshal(map[string]string{"kind": "change", "database": "shop", "sql": hidden, "reason": "old rows"})
		f.want(agent, http.MethodPost, f.requests(), string(b), 400, "bad_request")
	}
	text := "delete from orders\n\twhere note = '" + bkPassword + "'"
	path := propose(text)
	page := f.want(f.tok, http.MethodGet, path+"/page", "", 200, "ok")
	if page["sql"] != text || page["kind"] != "change" || page["login"].(map[string]any)["which"] != "full" || page["run"] != nil {
		t.Fatalf("page %v", page)
	}
	f.want(agent, http.MethodPost, path+"/try", "", 403, "forbidden")
	id := f.want(f.tok, http.MethodPost, path+"/try", "", 202, "ok")["run_id"].(string)
	f.sweep()
	if got := f.read(f.tok, "/v1/sql-runs/"+id); got["kind"] != "try" || got["state"] != "succeeded" {
		t.Fatalf("try %v", got)
	}
	if f.state(agent, path) != "pending" {
		t.Fatal("a try answered the proposal")
	}
	f.want(f.tok, http.MethodPost, path+"/approve", `{}`, 403, "step_up_required")
	f.approve(path)
	f.want(f.tok, http.MethodPost, path+"/approve", `{}`, 409, "conflict")
	f.sweep()
	f.sweep()
	status, env, raw := pkCall(t, f.world, agent, http.MethodGet, path, "")
	got, _ := env.Payload.(map[string]any)
	run, _ := got["run"].(map[string]any)
	if status != 200 || got["state"] != "approved" || run["state"] != "succeeded" || run["statements"].([]any)[0].(map[string]any)["affected"] != 3.0 || strings.Contains(raw, bkPassword) {
		t.Fatalf("the agent reads %s", raw)
	}
	// The run is the person's: its rows are not for the agent.
	f.want(agent, http.MethodGet, "/v1/sql-runs/"+run["id"].(string), "", 404, "not_found")
	if got := f.read(f.tok, "/v1/sql-runs/"+run["id"].(string)); got["via"] != "console" || got["client_name"] != "Claude" {
		t.Fatalf("the person reads %v", got)
	}
	f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
	kinds := []string{}
	for _, q := range f.queries {
		kinds = append(kinds, q.Kind)
		if q.SQL != text {
			t.Errorf("ran %q", q.SQL)
		}
	}
	if !slices.Equal(kinds, []string{"try", "change"}) {
		t.Fatalf("runs %v", kinds)
	}

	// Declined, and void once the settings changed.
	path = propose("drop table orders")
	f.want(f.tok, http.MethodPost, path+"/decline", "", 200, "ok")
	path = propose("drop table orders")
	yes := true
	putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", "postgres://reader:x@127.0.0.1:5432/shop", &yes)
	f.put(`,"read_url_ref":"db.READ"`)
	if page := f.want(f.tok, http.MethodGet, path+"/page", "", 200, "ok"); page["blocked"] == "" {
		t.Fatal("a proposal outlived the settings it was shown with")
	}
	f.want(f.tok, http.MethodPost, path+"/try", "", 409, "conflict")
	f.want(f.tok, http.MethodPost, path+"/challenge", "", 409, "conflict")
	if len(f.queries) != 2 {
		t.Fatal("something ran")
	}
	if !sqlReadable("delete from orders -- old\r\n\twhere note = '\u65e7'") {
		t.Fatal("a Windows line end was refused")
	}
}

// TestSQLProposalOwnDatabase: in Deploybot's own database the agent gets an
// error's code and statement, and the person its message too.
func TestSQLProposalOwnDatabase(t *testing.T) {
	for _, own := range []bool{false, true} {
		f := newSQLFixture(t)
		if own {
			f.srv.OwnDatabase.Name, f.srv.ServerHostID = "shop", f.sc.host.ID
		}
		f.answers(func(backup.Query) backup.Answer {
			return backup.Answer{Reason: backup.ReasonFailed, Code: "22P02", Message: "invalid input: marker-value", Statement: 1}
		})
		agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
		path := "/v1/sql-requests/" + f.want(agent, http.MethodPost, f.requests(), `{"kind":"change","database":"shop","sql":"delete from orders","reason":"x"}`, 201, "ok")["request_id"].(string)
		f.approve(path)
		f.sweep()
		for tok, hidden := range map[string]bool{agent: own, f.tok: false} {
			got := f.want(tok, http.MethodGet, path, "", 200, "ok")["run"].(map[string]any)["error"].(map[string]any)
			if got["code"] != "22P02" || got["statement"] != 1.0 || (got["message"] == "") != hidden {
				t.Errorf("own %v, agent %v: %v", own, tok == agent, got)
			}
		}
		// The history of the same connection, which may read by now.
		f.answers(nil)
		yes := true
		putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", "postgres://reader:x@127.0.0.1:5432/shop", &yes)
		f.put(`,"read_url_ref":"db.READ"`)
		f.approve(f.request(agent))
		for tok, hidden := range map[string]bool{agent: own, f.tok: false} {
			items := f.want(tok, http.MethodGet, f.path("/shop/sql-runs"), "", 200, "ok")["items"].([]any)
			if len(items) != 1 {
				t.Fatalf("own %v, agent %v: history %v", own, tok == agent, items)
			}
			got := items[0].(map[string]any)["error"].(map[string]any)
			if got["code"] != "22P02" || (got["message"] == "") != hidden {
				t.Errorf("own %v, agent %v: history %v", own, tok == agent, got)
			}
		}
	}
}

// TestSQLAccessEnds: everything that ends an access early.
func TestSQLAccessEnds(t *testing.T) {
	yes := true
	ctx := context.Background()
	for name, end := range map[string]func(f *sqlFixture, grant uuid.UUID){
		"a changed secret": func(f *sqlFixture, _ uuid.UUID) {
			putKey(f.t, f.world, f.tok, f.sc.project.ID.String(), "db", "PASSWORD", "another", &yes)
		},
		"changed settings": func(f *sqlFixture, _ uuid.UUID) {
			putKey(f.t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", "postgres://reader:x@127.0.0.1:5432/shop", &yes)
			f.put(`,"read_url_ref":"db.READ"`)
		},
		"signing out everywhere": func(f *sqlFixture, _ uuid.UUID) {
			f.srv.endUserSQLAccess(ctx, principal{User: f.owner}, "signout_all")
		},
		"the connection's removal": func(f *sqlFixture, grant uuid.UUID) {
			if err := f.srv.Auth.DeleteGrant(ctx, f.owner.ID, grant); err != nil {
				f.t.Fatal(err)
			}
		},
		"a login that became privileged": func(f *sqlFixture, _ uuid.UUID) {
			f.answers(func(backup.Query) backup.Answer {
				return backup.Answer{Reason: backup.ReasonPrivileged, Privileged: true}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSQLFixture(t)
			agent, grant := f.connect(t, f.owner.ID, "Claude", f.at)
			path := f.request(agent)
			f.approve(path)
			end(f, grant)
			status, env, _ := pkCall(t, f.world, agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"))
			if status == http.StatusAccepted {
				f.sweep()
				if status, _, _ = pkCall(t, f.world, agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1")); status == http.StatusAccepted {
					t.Fatal("still open")
				}
			} else if name == "a login that became privileged" {
				t.Fatalf("refused before the run: %d %v", status, env)
			}
			id, _ := strings.CutPrefix(path, "/v1/sql-requests/")
			req, err := f.mem.GetSQLRequest(ctx, secret.Hash(id))
			if err == nil && req.StateAt(f.at) != store.UnlockEnded {
				t.Fatalf("state %s", req.StateAt(f.at))
			}
		})
	}
	t.Run("a lost role", func(t *testing.T) {
		f := newSQLFixture(t)
		admin := f.user("second@ex.com", "Second")
		if _, err := seedOrgMember(ctx, f.mem, f.sc.project.OrgID, admin.ID, store.OrgRoleMember, f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		if _, err := f.mem.AddMember(ctx, f.sc.project.ID, admin.ID, "admin", f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		agent, _ := f.connect(t, admin.ID, "Claude", f.at)
		id, _ := strings.CutPrefix(f.request(agent), "/v1/sql-requests/")
		if _, err := f.mem.ApproveSQLAccess(ctx, secret.Hash(id), admin.ID, f.at); err != nil {
			t.Fatal(err)
		}
		f.ask(agent, "select 1")
		if _, err := f.mem.UpdateMemberRole(ctx, f.sc.project.ID, admin.ID, "viewer", f.owner.ID); err != nil {
			t.Fatal(err)
		}
		f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
		if req, err := f.mem.GetSQLRequest(ctx, secret.Hash(id)); err != nil || req.EndedAt == nil {
			t.Fatalf("still open: %+v %v", req, err)
		}
	})
}

// TestSQLPrivilegedLogin: no agent reads through a login that can leave the
// database (D7); a read login opens it, and the person is not held back.
func TestSQLPrivilegedLogin(t *testing.T) {
	f := newSQLFixture(t)
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	f.answers(func(q backup.Query) backup.Answer {
		if q.RefusePrivileged {
			return backup.Answer{Reason: backup.ReasonPrivileged, Privileged: true}
		}
		a := sqlRow("1")
		a.Privileged = true
		return a
	})
	f.swept(func() {
		msg := f.want(agent, http.MethodPost, f.requests(), `{"kind":"access","database":"shop","reason":"x"}`, 403, "forbidden")["msg"].(string)
		if !strings.Contains(msg, "read_url_ref") {
			t.Errorf("message %q", msg)
		}
	})
	if got := f.read(f.tok, f.ask(f.tok, "select 1")); got["state"] != "succeeded" || got["privileged"] != true {
		t.Fatalf("the person's run %v", got)
	}

	yes := true
	putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", "postgres://reader:marker-reader@127.0.0.1:5432/shop", &yes)
	f.put(`,"read_url_ref":"db.READ"`)
	f.answers(nil)
	f.request(agent)
	list := f.want(f.tok, http.MethodGet, f.path("/shop/sql-runs"), "", 200, "ok")
	if login := list["login"].(map[string]any); login["which"] != "read" || login["ref"] != "db.READ" || login["privileged"] != false {
		t.Fatalf("login %v", login)
	}
	tasks := f.deploys()
	if got := bkEnv(tasks[len(tasks)-1])[backup.EnvDatabaseURL]; got != "postgres://reader:marker-reader@127.0.0.1:5432/shop" {
		t.Fatal("the run used another login")
	}
	// Settings without the field keep it, an empty one removes it.
	f.put("")
	if db := f.want(f.tok, http.MethodGet, f.path("/shop"), "", 200, "ok"); db["read_url_ref"] != "db.READ" {
		t.Fatalf("lost the read login: %v", db)
	}
	f.want(f.tok, http.MethodPut, f.path("/shop"), f.settings(`,"read_url_ref":"db.NONE"`), 400, "bad_request")
	f.put(`,"read_url_ref":""`)
	if db := f.want(f.tok, http.MethodGet, f.path("/shop"), "", 200, "ok"); db["read_url_ref"] != "" {
		t.Fatalf("kept the read login: %v", db)
	}
	f.want(f.tok, http.MethodPut, f.path("/shop-sql"), f.settings(""), 400, "bad_request")
}

// TestSQLOwnDatabase: agents read Deploybot's own database only through a
// read login.
func TestSQLOwnDatabase(t *testing.T) {
	f := newSQLFixture(t)
	f.srv.OwnDatabase.Name, f.srv.ServerHostID = "shop", f.sc.host.ID
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	f.want(agent, http.MethodPost, f.requests(), `{"kind":"access","database":"shop","reason":"x"}`, 403, "forbidden")
	yes := true
	putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", "postgres://reader:marker-reader@127.0.0.1:5432/shop", &yes)
	f.put(`,"read_url_ref":"db.READ"`)
	f.approve(f.request(agent))
	f.ask(agent, "select 1")
	// The program looks at what the read login can read, and its refusal ends
	// the access.
	if q := f.queries[len(f.queries)-1]; !q.RefusePrivileged || !q.RefuseDeploybot {
		t.Fatalf("query %+v", q)
	}
	f.answers(func(q backup.Query) backup.Answer {
		if q.RefuseDeploybot {
			return backup.Answer{Reason: backup.ReasonDeploybot}
		}
		return sqlRow("1")
	})
	run := f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 202, "ok")["run_id"].(string)
	f.sweep()
	f.want(agent, http.MethodGet, "/v1/sql-runs/"+run, "", 403, "forbidden")
	f.want(agent, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 403, "forbidden")
	f.want(f.tok, http.MethodPost, f.path("/shop/sql"), sqlBody("select 1"), 202, "ok")
}

// TestSQLSameLogin: the full login under another name is no read login, for
// nobody.
func TestSQLSameLogin(t *testing.T) {
	f := newSQLFixture(t)
	agent, _ := f.connect(t, f.owner.ID, "Claude", f.at)
	if msg := f.want(f.tok, http.MethodPut, f.path("/shop"), f.settings(`,"read_url_ref":"db.URL"`), 400, "bad_request")["msg"]; msg != msgDatabaseReadSame {
		t.Fatalf("the same secret: %v", msg)
	}
	yes := true
	set := func(value string) {
		putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", "READ", value, &yes)
	}
	set("${URL}")
	f.put(`,"read_url_ref":"db.READ"`)
	full, _, err := f.srv.databaseURL(t.Context(), store.Database{ProjectID: f.sc.project.ID, DatabaseSettings: store.DatabaseSettings{URLSet: "db", URLKey: "URL"}})
	if err != nil || urlLogin(full) == "" {
		t.Fatalf("the full login: %v", err)
	}
	for _, value := range []string{"${URL}", full + "?application_name=x", "postgres://127.0.0.1/shop", "postgres://reader:x@127.0.0.1/shop?user=" + urlLogin(full),
		"postgres://" + urlLogin(full) + ".project:x@pooler.example.com/shop"} {
		set(value)
		for _, tok := range []string{f.tok, agent} {
			path, body := f.path("/shop/sql"), sqlBody("select 1")
			if tok == agent {
				path, body = f.requests(), `{"kind":"access","database":"shop","reason":"x"}`
			}
			if msg := f.want(tok, http.MethodPost, path, body, 409, "conflict")["msg"].(string); !strings.Contains(msg, "same login") {
				t.Errorf("message %q", msg)
			}
		}
	}
	set("postgres://reader:x@127.0.0.1/shop")
	f.approve(f.request(agent))
}

// TestSQLRowsForOneSignIn: the rows go to the sign-in that made the passkey
// check, not to another one of the same person.
func TestSQLRowsForOneSignIn(t *testing.T) {
	f := newSQLFixture(t)
	run := f.ask(f.tok, "select 1")
	other := f.token(f.owner.ID)
	if got := f.read(other, run); got["state"] != "succeeded" || got["rows_gone"] != true || len(got["results"].([]any)) != 0 {
		t.Fatalf("another sign-in %v", got)
	}
	if got := f.read(f.tok, run); got["rows_gone"] != false || len(got["results"].([]any)) != 1 {
		t.Fatalf("the sign-in that asked %v", got)
	}
}

// TestSQLRoleAtStart: a waiting run of somebody who lost the role never
// starts.
func TestSQLRoleAtStart(t *testing.T) {
	f := newSQLFixture(t)
	admin := f.user("second@ex.com", "Second")
	ctx := t.Context()
	if _, err := seedOrgMember(ctx, f.mem, f.sc.project.OrgID, admin.ID, store.OrgRoleMember, f.owner.ID, f.at); err != nil {
		t.Fatal(err)
	}
	if _, err := f.mem.AddMember(ctx, f.sc.project.ID, admin.ID, "admin", f.owner.ID, f.at); err != nil {
		t.Fatal(err)
	}
	db, err := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	_, seen, _, err := f.srv.sqlSeen(ctx, db, false)
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"admin": "", "viewer": reasonSQLRole} {
		run := f.srv.newSQLRun(principal{User: admin, Session: store.Session{ID: uuid.New(), Kind: store.KindConsole}}, db, backup.QueryRead, "select 1", seen)
		if err := f.mem.QueueSQLRun(ctx, run); err != nil {
			t.Fatal(err)
		}
		if _, err := f.mem.UpdateMemberRole(ctx, f.sc.project.ID, admin.ID, role, f.owner.ID); err != nil {
			t.Fatal(err)
		}
		f.sweep()
		if got, err := f.mem.GetSQLRun(ctx, run.ID); err != nil || got.Reason != want || got.FinishedAt == nil {
			t.Errorf("%s: %+v %v", role, got, err)
		}
	}
}

func TestMaskSQL(t *testing.T) {
	forms := secretForms([]string{"hunter2hunter2"})
	for in, want := range map[string]string{
		"":                           "",
		"a hunter2hunter2 b":         "a [REDACTED] b",
		"hunter2hu…":                 "[REDACTED]…",
		"hunt…":                      "hunt…",
		"hunter2hu":                  "hunter2hu",
		"x hunter2hunter2 hunter2h…": "x [REDACTED] [REDACTED]…",
	} {
		if got := maskSQL(in, forms); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if maskSQL("x", []secretForm{hideAll}) != redactedMarker {
		t.Error("nothing hidden")
	}
}
