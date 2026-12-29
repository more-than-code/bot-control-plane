package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const testToken = "marker-token"

// fakeAPI hands out one run's statements and takes its answer.
type fakeAPI struct {
	*httptest.Server
	mu    sync.Mutex
	query Query
	raw   []byte
	calls []string
	code  func(call string, n int) int // may refuse a call
}

func newFakeAPI(t *testing.T, q Query) *fakeAPI {
	q.V = 1
	a := &fakeAPI{query: q}
	a.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.calls = append(a.calls, r.Method)
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.URL.String() != "/v1/sql-jobs/current" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if a.code != nil {
			if c := a.code(r.Method, len(a.calls)); c != 0 {
				w.WriteHeader(c)
				return
			}
		}
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(a.query)
			return
		}
		a.raw, _ = io.ReadAll(r.Body)
	}))
	t.Cleanup(a.Close)
	return a
}

type sqlWorld struct {
	t      *testing.T
	url    string
	limits sqlLimits
}

// run does one SQL run and returns the checked answer, the raw answer and
// the output.
func (w sqlWorld) run(ctx context.Context, q Query) (Answer, string, string) {
	w.t.Helper()
	api := newFakeAPI(w.t, q)
	code, out := w.runWith(ctx, api)
	if code != 0 {
		w.t.Fatalf("exit %d: %s", code, out)
	}
	var a Answer
	if err := json.Unmarshal(api.raw, &a); err != nil {
		w.t.Fatal(err)
	}
	// With the list of keywords off, a text has more statements than allowed.
	if !w.limits.unchecked {
		if _, err := ParseAnswer(api.raw, q); err != nil {
			w.t.Fatalf("%v: %s", err, api.raw[:min(len(api.raw), 2000)])
		}
	}
	return a, string(api.raw), out
}

func (w sqlWorld) runWith(ctx context.Context, api *fakeAPI) (int, string) {
	w.t.Helper()
	env := map[string]string{EnvMode: ModeQuery, EnvDatabaseURL: w.url, EnvTimeoutSec: "90", EnvAPILink: api.URL + "/v1/sql-jobs/current", EnvAPIToken: testToken}
	var out bytes.Buffer
	code := run(ctx, func(k string) string { return env[k] }, &out, func(j *job) {
		j.storage.client.Transport = api.Client().Transport
		j.storage.pause = time.Millisecond
		if w.limits != (sqlLimits{}) {
			j.sql = w.limits
		}
	})
	if strings.Contains(out.String(), "marker") {
		w.t.Fatalf("the output holds a value it must not: %s", out.String())
	}
	return code, out.String()
}

func (w sqlWorld) unchecked() sqlWorld {
	w.limits = sqlLimits{statement: StatementLimit, run: RunLimit, lock: LockLimit, unchecked: true}
	return w
}

const accountsSQL = `
CREATE ROLE app LOGIN PASSWORD 'marker-password'; CREATE ROLE files LOGIN NOINHERIT; CREATE ROLE filers; GRANT pg_read_server_files TO filers; GRANT filers TO files;
CREATE ROLE boss SUPERUSER; CREATE ROLE deputy LOGIN NOINHERIT; GRANT boss TO deputy;
CREATE ROLE reader LOGIN; REVOKE TEMP ON DATABASE accounts FROM PUBLIC; GRANT TEMP ON DATABASE accounts TO app;
CREATE SCHEMA own AUTHORIZATION app; CREATE SCHEMA hidden; CREATE TABLE hidden.t (x int);
SET ROLE app;
CREATE TABLE own.t (id int PRIMARY KEY, name text); CREATE SEQUENCE own.s;
CREATE TABLE own.later (id int UNIQUE DEFERRABLE INITIALLY DEFERRED);
INSERT INTO own.t SELECT i, 'n' || i FROM generate_series(1, 1000) i;
CREATE FUNCTION own.write() RETURNS int LANGUAGE sql AS 'INSERT INTO own.t VALUES (-1, ''f'') RETURNING id';
CREATE FUNCTION own.del(int) RETURNS int LANGUAGE sql AS 'DELETE FROM own.t WHERE id = $1 RETURNING id';
CREATE PROCEDURE own.ends() LANGUAGE plpgsql AS 'BEGIN DELETE FROM own.t; COMMIT; END';
GRANT USAGE ON SCHEMA own TO reader; GRANT SELECT (id) ON own.t TO reader; GRANT DELETE ON own.t TO reader;
RESET ROLE;`

// accounts is a database whose owner is not privileged. same fails the test
// when its table changed.
func accounts(t *testing.T) (w sqlWorld, s *server, admin *pgx.Conn, same func(what string)) {
	t.Helper()
	s = startServer(t)
	admin = s.newDB(t, "accounts", accountsSQL)
	return sqlWorld{t: t, url: s.url("app", "accounts")}, s, admin, func(what string) {
		t.Helper()
		var got string
		if err := admin.QueryRow(t.Context(), `SELECT count(*) || ' ' || sum(id) || ' ' || count(DISTINCT name) || ' ' || (SELECT count(*) FROM own.later) || ' ' ||
			(SELECT count(*) FROM pg_class WHERE relnamespace = 'own'::regnamespace) FROM own.t`).Scan(&got); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got != "1000 500500 1000 0 5" {
			t.Fatalf("%s: the tables changed: %s", what, got)
		}
	}
}

func text(rows [][]*string) string {
	var b strings.Builder
	for _, row := range rows {
		for _, v := range row {
			if v == nil {
				b.WriteString("NULL,")
				continue
			}
			b.WriteString(*v + ",")
		}
		b.WriteString(";")
	}
	return b.String()
}

func TestReadShowsRows(t *testing.T) {
	t.Parallel()
	w, s, _, same := accounts(t)
	a, _, out := w.run(t.Context(), Query{Kind: QueryRead, SQL: `select id, name, null as "No", 1.50::numeric, '{1,2}'::int[], now() is not null from own.t order by id limit 2;
		show transaction_read_only; select 1 where false; explain select 1; table own.later; with x as (values (7)) table x`})
	if a.Reason != "" || a.Privileged || a.Kept || len(a.Statements) != 6 {
		t.Fatalf("%+v", a)
	}
	first := a.Statements[0]
	if got := text(first.Rows); got != "1,n1,NULL,1.50,{1,2},t,;2,n2,NULL,1.50,{1,2},t,;" || strings.Join(first.Columns, ",") != "id,name,No,numeric,int4,?column?" || *first.Affected != 2 || first.Cut {
		t.Fatalf("%+v %s", first, got)
	}
	if got := text(a.Statements[1].Rows); got != "on,;" {
		t.Fatalf("read only: %s", got)
	}
	if e := a.Statements[2]; len(e.Columns) != 1 || len(e.Rows) != 0 || *e.Affected != 0 {
		t.Fatalf("%+v", e)
	}
	if out != "step fetch\nstep run\nstep send\nresult {\"v\":1,\"ok\":true,\"mode\":\"query\"}\n" {
		t.Fatalf("output %q", out)
	}
	same("a read")

	s.gone(t, "application_name = $1", "deploybot-sql")
}

// Postgres refuses every write in a read, with the list of keywords off.
func TestReadCannotWrite(t *testing.T) {
	t.Parallel()
	w, _, _, same := accounts(t)
	for _, sql := range []string{
		"insert into own.t values (-1, 'x')", "update own.t set name = ''", "delete from own.t", "truncate own.t", "drop table own.t",
		"create table own.n (i int)", "alter table own.t add x int", "select * from own.t for update", "select nextval('own.s')",
		"do $$ begin delete from own.t; end $$", "with x as (delete from own.t returning 1) select * from x", "select own.write()",
		"call own.ends()", "explain analyze delete from own.t", "select * into own.n from own.t", "grant select on own.t to reader",
		"select set_config('transaction_read_only', 'off', false)", "set transaction read write",
	} {
		a, _, _ := w.unchecked().run(t.Context(), Query{Kind: QueryRead, SQL: sql})
		if a.Reason != ReasonFailed || a.Code != "25006" && a.Code != "25001" {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}
	// Postgres lets these two make a table in a read-only transaction. The
	// rollback at the end is what removes it.
	for _, sql := range []string{"explain analyze create table own.n as select * from own.t", "explain analyze select * into own.n from own.t"} {
		a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: sql + "; select count(*) from own.n"})
		if a.Reason != "" || text(a.Statements[1].Rows) != "1000,;" {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}
	// What the server lets a read-only transaction end or restart.
	for _, sql := range []string{
		"commit and chain; set transaction read write; insert into own.t values (-1, 'x'); commit and chain",
		"rollback and chain; set transaction read write; delete from own.t; commit",
		"commit; begin; delete from own.t; commit", "rollback; delete from own.t", "abort; begin; delete from own.t; end",
	} {
		a, _, _ := w.unchecked().run(t.Context(), Query{Kind: QueryRead, SQL: sql})
		if a.Reason != ReasonEnded || a.Statement != 1 || len(a.Statements) != 0 {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}
	// And with the check of the marker's place in between only: the program's
	// own query pins the snapshot again, so the second statement fails too.
	conn, err := pgx.Connect(t.Context(), w.url)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	for i, sql := range []string{"BEGIN READ ONLY", markerSQL, "COMMIT AND CHAIN", markerSQL, "SET TRANSACTION READ WRITE"} {
		_, err := conn.PgConn().ExecParams(t.Context(), sql, nil, nil, nil, nil).Close()
		if (err != nil) != (i == 4) {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

// No transaction command, however it is written, reaches the server.
func TestForbiddenStatementsAreNotSent(t *testing.T) {
	t.Parallel()
	w, _, _, same := accounts(t)
	for _, kind := range []string{QueryRead, QueryTry, QueryChange} {
		for _, sql := range []string{"commit", "commit and chain", "rollback and chain", "set transaction read write", "copy own.t to stdout"} {
			for _, text := range disguises(sql) {
				if kind != QueryRead {
					text = "delete from own.t;" + text
				}
				if strings.Contains(text, "\x00") {
					continue // JSON carries it, but the test's API would, too
				}
				a, _, _ := w.run(t.Context(), Query{Kind: kind, SQL: text})
				if a.Reason != ReasonNotAllowed || a.Statement == 0 || len(a.Statements) != 0 {
					t.Errorf("%s of %q: %+v", kind, text, a)
				}
			}
		}
	}
	same("a refused text")
}

func TestTryIsRolledBack(t *testing.T) {
	t.Parallel()
	w, s, _, same := accounts(t)
	a, _, _ := w.run(t.Context(), Query{Kind: QueryTry, SQL: `delete from own.t where id <= 700 returning id; select count(*) from own.t;
		create table own.n (i int); insert into own.n values (1), (2); drop table own.later; do $$ begin delete from own.t; end $$; truncate own.t`})
	if a.Reason != "" || a.Kept || a.Unguarded || len(a.Statements) != 7 {
		t.Fatalf("%+v", a)
	}
	// A change's rows are cut, its count is not.
	if d := a.Statements[0]; *d.Affected != 700 || len(d.Rows) != MaxAnswerRows || !d.Cut {
		t.Fatalf("%d rows, %+v", len(d.Rows), d.Affected)
	}
	if n := a.Statements[1]; !n.Cut || len(n.Rows) != 0 { // the rows of the run are used up
		t.Fatalf("%+v", n)
	}
	if a.Statements[2].Affected != nil || *a.Statements[3].Affected != 2 {
		t.Fatalf("%+v", a.Statements)
	}
	same("a try")

	// Each way to end the transaction, with the list of keywords off.
	for _, sql := range []string{
		"delete from own.t; commit", "delete from own.t; end", "delete from own.t; commit and chain", "delete from own.t; rollback",
		"delete from own.t; rollback and chain", "delete from own.t; commit; select 1",
	} {
		a, _, _ := w.unchecked().run(t.Context(), Query{Kind: QueryTry, SQL: sql})
		if a.Reason != ReasonEnded || a.Statement != 2 {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}
	for _, sql := range []string{"delete from own.t; set constraints all immediate", "delete from own.t; call own.ends()", "do $$ begin delete from own.t; commit; end $$"} {
		if a, _, _ := w.unchecked().run(t.Context(), Query{Kind: QueryTry, SQL: sql}); a.Reason != ReasonFailed {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}

	// A login that may not create the guard: the marker still sees the end.
	w.url = s.url("reader", "accounts")
	a, _, _ = w.run(t.Context(), Query{Kind: QueryTry, SQL: "delete from own.t"})
	if a.Reason != "" || !a.Unguarded || *a.Statements[0].Affected != 1000 {
		t.Fatalf("%+v", a)
	}
	same("a try without the guard")
	a, _, _ = w.unchecked().run(t.Context(), Query{Kind: QueryTry, SQL: "select 1; commit and chain; delete from own.t; commit"})
	if a.Reason != ReasonEnded || a.Statement != 2 {
		t.Fatalf("%+v", a)
	}
	same("a chained commit without the guard")
}

// Another client encoding can hide the end of a comment from the check.
func TestClientEncodingIsPinned(t *testing.T) {
	t.Parallel()
	w, _, _, same := accounts(t)
	const hidden = "/* \u00c1*/ select 1 -- */ commit" // in SJIS the letter's last byte takes the star
	for _, kind := range []string{QueryRead, QueryTry, QueryChange} {
		q := Query{Kind: kind, SQL: "select set_config('client_encoding', 'SJIS', false);" + hidden}
		if a, _, _ := w.run(t.Context(), q); a.Reason != ReasonEncoding || a.Statement != 1 || a.Kept {
			t.Fatalf("%s: %+v", kind, a)
		}
	}
	same("another encoding")
}

func TestChangeIsKeptOnlyWhole(t *testing.T) {
	t.Parallel()
	w, _, admin, same := accounts(t)
	for sql, want := range map[string]Answer{
		"delete from own.t; insert into own.t values (1, 'a'); insert into own.t values (1, 'b')": {Reason: ReasonFailed, Code: "23505", Statement: 3},
		"insert into own.later values (1); insert into own.later values (1)":                      {Reason: ReasonFailed, Code: "23505"}, // at the commit
		"delete from own.t; selec 1": {Reason: ReasonNotAllowed, Statement: 2},
	} {
		a, _, _ := w.run(t.Context(), Query{Kind: QueryChange, SQL: sql})
		if a.Reason != want.Reason || a.Code != want.Code || a.Statement != want.Statement || a.Kept {
			t.Errorf("%s: %+v", sql, a)
		}
		same(sql)
	}
	a, _, _ := w.run(t.Context(), Query{Kind: QueryChange, SQL: "update own.t set name = 'kept' where id < 4 returning id; create table own.kept (i int)"})
	if a.Reason != "" || !a.Kept || *a.Statements[0].Affected != 3 || text(a.Statements[0].Rows) != "1,;2,;3,;" {
		t.Fatalf("%+v", a)
	}
	var n int
	if err := admin.QueryRow(t.Context(), `SELECT count(*) FROM own.t, (SELECT count(*) FROM own.kept) k WHERE name = 'kept'`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("%d rows kept, %v", n, err)
	}
}

// A select computes a row when it is fetched, so one that writes has to be
// fetched to its end, also after the answer is full.
func TestWritingSelectRunsToItsEnd(t *testing.T) {
	t.Parallel()
	w, _, admin, same := accounts(t)
	q := Query{Kind: QueryTry, SQL: "select own.del(i) from generate_series(1, 1000) i; select count(*) from own.t"}
	a, _, _ := w.run(t.Context(), q)
	if a.Reason != "" || !a.Statements[0].Cut || *a.Statements[0].Affected != 1000 {
		t.Fatalf("try: %+v", a)
	}
	same("a try")
	q.Kind = QueryChange
	if a, _, _ = w.run(t.Context(), q); a.Reason != "" || !a.Kept || len(a.Statements[0].Rows) != MaxAnswerRows || *a.Statements[0].Affected != 1000 {
		t.Fatalf("change: %+v", a)
	}
	var left int
	if err := admin.QueryRow(t.Context(), `SELECT count(*) FROM own.t`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d of 1000 rows left, %v", left, err)
	}
}

func TestErrorsNameTheirPlace(t *testing.T) {
	t.Parallel()
	w, s, _, _ := accounts(t)
	const sql = "select 'é';\n -- c\n select nope from own.t"
	a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: sql})
	if a.Reason != ReasonFailed || a.Code != "42703" || a.Statement != 2 || len(a.Statements) != 1 || !strings.Contains(a.Message, "nope") {
		t.Fatalf("%+v", a)
	}
	if at := string([]rune(sql)[a.Position-1:]); !strings.HasPrefix(at, "nope") {
		t.Fatalf("position %d is %q", a.Position, at)
	}
	a, _, _ = w.run(t.Context(), Query{Kind: QueryRead, SQL: "select repeat('é', 3000)::int"})
	if a.Reason != ReasonFailed || len([]rune(a.Message)) != MaxValueChars+1 {
		t.Fatalf("%+v", a)
	}

	// No connection: a fixed reason, and nothing about where to.
	for url, want := range map[string]Reason{
		"postgres://marker-user:marker-pw@127.0.0.1:" + freePort(t) + "/marker-db?sslmode=disable": ReasonConnect,
		s.url("marker_user", "accounts"): ReasonLogin,
		s.url("app", "marker_db"):        ReasonConnect,
	} {
		a, raw, _ := sqlWorld{t: t, url: url}.run(t.Context(), Query{Kind: QueryRead, SQL: "select 1"})
		if a.Reason != want || strings.Contains(raw, "marker") {
			t.Errorf("%s: %s", want, raw)
		}
	}
}

func TestPrivilegedLogins(t *testing.T) {
	t.Parallel()
	w, s, admin, _ := accounts(t)
	// A login's own search_path must not get in front of the check.
	if _, err := admin.Exec(t.Context(), `CREATE FUNCTION own.pg_has_role(name, oid, text) RETURNS bool LANGUAGE sql AS 'SELECT false';
		CREATE FUNCTION own.never(name, name) RETURNS bool LANGUAGE sql AS 'SELECT false'; CREATE OPERATOR own.= (LEFTARG = name, RIGHTARG = name, FUNCTION = own.never);
		ALTER ROLE files SET search_path = own, pg_catalog; ALTER ROLE deputy SET search_path = own, pg_catalog`); err != nil {
		t.Fatal(err)
	}
	for user, want := range map[string]bool{"postgres": true, "files": true, "deputy": true, "app": false, "reader": false} {
		w.url = s.url(user, "accounts")
		a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: "select 1"})
		if a.Privileged != want || a.Reason != "" {
			t.Errorf("%s: %+v", user, a)
		}
		for _, q := range []Query{{Kind: QueryRead, SQL: "select 1"}, {Kind: QueryTables}} {
			q.RefusePrivileged = true
			a, _, _ := w.run(t.Context(), q)
			if want != (a.Reason == ReasonPrivileged) || want && len(a.Statements)+len(a.Tables) > 0 {
				t.Errorf("%s, agent's %s: %+v", user, q.Kind, a)
			}
		}
	}
}

// TestDeploybotDatabase: an agent's run through the full login stops there,
// also when that login may see neither table.
func TestDeploybotDatabase(t *testing.T) {
	t.Parallel()
	w, s, admin, _ := accounts(t)
	run := func(user string, want Reason) {
		t.Helper()
		w.url = s.url(user, "accounts")
		for _, q := range []Query{{Kind: QueryRead, SQL: "select 1"}, {Kind: QueryTables}} {
			if a, _, _ := w.run(t.Context(), q); a.Reason != "" {
				t.Errorf("%s, a person's %s: %+v", user, q.Kind, a)
			}
			q.RefuseDeploybot = true
			if a, _, _ := w.run(t.Context(), q); a.Reason != want || want != "" && len(a.Statements)+len(a.Tables) > 0 {
				t.Errorf("%s, an agent's %s: %+v, want %q", user, q.Kind, a, want)
			}
		}
	}
	if _, err := admin.Exec(t.Context(), `CREATE SCHEMA IF NOT EXISTS app; CREATE TABLE app.instance (id int)`); err != nil {
		t.Fatal(err)
	}
	run("reader", "")
	if _, err := admin.Exec(t.Context(), `CREATE TABLE app.database_runs (id int); REVOKE ALL ON SCHEMA app FROM PUBLIC`); err != nil {
		t.Fatal(err)
	}
	run("reader", ReasonDeploybot)
	run("postgres", ReasonDeploybot)

	// What the login can read decides: a read login by name that reads an
	// address or a sign-in, by itself or through a role, stays out.
	exec := func(sql string) {
		t.Helper()
		if _, err := admin.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE app.users (id int, email text); CREATE TABLE app.sessions (id int, token_hash bytea);
		GRANT USAGE ON SCHEMA app TO reader; GRANT SELECT (id) ON app.users, app.sessions TO reader`)
	run("reader", "")
	for grant, revoke := range map[string]string{
		"GRANT SELECT ON app.users TO reader":                                                "REVOKE SELECT ON app.users FROM reader; GRANT SELECT (id) ON app.users TO reader",
		"GRANT SELECT (email) ON app.users TO reader":                                        "REVOKE SELECT (email) ON app.users FROM reader",
		"GRANT SELECT (token_hash) ON app.sessions TO PUBLIC":                                "REVOKE SELECT (token_hash) ON app.sessions FROM PUBLIC",
		"GRANT pg_read_all_data TO reader":                                                   "REVOKE pg_read_all_data FROM reader",
		"GRANT SELECT ON app.users TO app; ALTER ROLE reader NOINHERIT; GRANT app TO reader": "REVOKE app FROM reader",
	} {
		exec(grant)
		run("reader", ReasonDeploybot)
		exec(revoke)
		run("reader", "")
	}
}

func TestTimeLimits(t *testing.T) {
	t.Parallel()
	w, s, admin, same := accounts(t)
	w.limits = sqlLimits{statement: time.Second, run: 2500 * time.Millisecond, lock: 200 * time.Millisecond}
	const lift = "select set_config('statement_timeout', '0', true), set_config('lock_timeout', '0', true); "
	for sql, want := range map[string]Answer{
		"select pg_sleep(20)":                             {Reason: ReasonStatementTimeout, Code: "57014", Statement: 1},
		lift + "select pg_sleep(20)":                      {Reason: ReasonStatementTimeout, Statement: 2},
		lift + strings.Repeat("select pg_sleep(0.9);", 4): {Reason: ReasonTimeout, Statement: 4},
	} {
		began := time.Now()
		a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: sql})
		if a.Reason != want.Reason || a.Code != want.Code || a.Statement != want.Statement || time.Since(began) > 8*time.Second {
			t.Errorf("%s: %+v after %s", sql, a, time.Since(began))
		}
		s.gone(t, "application_name = $1", "deploybot-sql")
	}

	tx, err := admin.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM own.t WHERE id = 1 FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	a, _, _ := w.run(t.Context(), Query{Kind: QueryTry, SQL: "delete from own.t"})
	if a.Reason != ReasonFailed || a.Code != "55P03" {
		t.Errorf("lock: %+v", a)
	}
	_ = tx.Rollback(t.Context())
	same("time limits")

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond) // as docker stop does
	defer cancel()
	if a, _, _ := w.run(ctx, Query{Kind: QueryChange, SQL: "delete from own.t; select pg_sleep(20)"}); a.Reason != ReasonStopped || a.Kept {
		t.Errorf("stopped: %+v", a)
	}
	same("a stopped run")

	// The server ends the session.
	w.limits = sqlLimits{}
	if a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: "select pg_terminate_backend(pg_backend_pid())"}); a.Reason != ReasonLost {
		t.Errorf("ended session: %+v", a)
	}
}

func TestAnswersAreCut(t *testing.T) {
	t.Parallel()
	w, _, _, _ := accounts(t)
	began := time.Now()
	a, _, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: "select generate_series(1, 2000000000); select 1; select 1 where false"})
	if a.Reason != "" || len(a.Statements[0].Rows) != MaxAnswerRows || !a.Statements[0].Cut || !a.Statements[1].Cut || a.Statements[2].Cut || time.Since(began) > 10*time.Second {
		t.Fatalf("%d rows, %+v after %s", len(a.Statements[0].Rows), a.Reason, time.Since(began))
	}
	if a, _, _ = w.run(t.Context(), Query{Kind: QueryRead, SQL: "select * from own.t order by id limit 500"}); a.Statements[0].Cut || len(a.Statements[0].Rows) != 500 || *a.Statements[0].Affected != 500 {
		t.Fatalf("500 rows are not cut: %d", len(a.Statements[0].Rows))
	}
	a, raw, _ := w.run(t.Context(), Query{Kind: QueryRead, SQL: `select repeat('é', 2000), repeat('é', 2001), repeat(E'\x01', 1999) from generate_series(1, 400)`})
	s := a.Statements[0]
	if !s.Cut || len(s.Rows) == 0 || len(raw) > MaxAnswerBody || len([]rune(*s.Rows[0][0])) != 2000 || len([]rune(*s.Rows[0][1])) != 2001 || !strings.HasSuffix(*s.Rows[0][1], "é…") {
		t.Fatalf("%d rows, %d bytes", len(s.Rows), len(raw))
	}
	if a, _, _ = w.run(t.Context(), Query{Kind: QueryRead, SQL: "select repeat('x', 9000000)"}); a.Reason != ReasonRowTooBig {
		t.Fatalf("%+v", a)
	}
}

func TestTablesOfTheLogin(t *testing.T) {
	t.Parallel()
	w, s, admin, _ := accounts(t)
	a, _, _ := w.run(t.Context(), Query{Kind: QueryTables})
	if len(a.Tables) != 2 || a.Tables[0].Name != "later" || a.Tables[1].Schema != "own" || strings.Join(a.Tables[1].Columns, ",") != "id,name" {
		t.Fatalf("%+v", a)
	}
	w.url = s.url("reader", "accounts")
	if a, _, _ = w.run(t.Context(), Query{Kind: QueryTables}); len(a.Tables) != 1 || strings.Join(a.Tables[0].Columns, ",") != "id" {
		t.Fatalf("%+v", a)
	}
	if _, err := admin.Exec(t.Context(), `DO $$ BEGIN FOR i IN 1..600 LOOP EXECUTE 'CREATE TABLE own.x' || i || ' (i int)'; END LOOP; END $$; ALTER SCHEMA own OWNER TO postgres`); err != nil {
		t.Fatal(err)
	}
	w.url = s.url("postgres", "accounts")
	if a, _, _ = w.run(t.Context(), Query{Kind: QueryTables}); len(a.Tables) != MaxTables || !a.TablesCut {
		t.Fatalf("%d tables", len(a.Tables))
	}
}

func TestQueryDelivery(t *testing.T) {
	t.Parallel()
	w, _, _, same := accounts(t)
	for name, c := range map[string]struct {
		code   func(string, int) int
		reason Reason
		calls  string
	}{
		"API busy":       {func(_ string, n int) int { return map[int]int{1: 503, 3: 502}[n] }, "", "GET GET PUT PUT"},
		"used token":     {func(string, int) int { return 404 }, ReasonAPIRefused, "GET"},
		"redirect":       {func(string, int) int { return 302 }, ReasonAPIRefused, "GET"},
		"answer refused": {func(m string, _ int) int { return map[string]int{"PUT": 404}[m] }, ReasonAPIRefused, "GET PUT"},
		"API down":       {func(string, int) int { return 500 }, ReasonAPI, "GET GET GET"},
	} {
		api := newFakeAPI(t, Query{Kind: QueryRead, SQL: "select 1"})
		api.code = c.code
		code, out := w.runWith(t.Context(), api)
		res, err := ParseResult(strings.Split(strings.TrimSpace(out), "\n"))
		if err != nil || res.Reason != c.reason || res.OK != (c.reason == "") || (code == 0) != res.OK || strings.Join(api.calls, " ") != c.calls {
			t.Errorf("%s: %s, calls %v", name, out, api.calls)
		}
	}
	api := newFakeAPI(t, Query{Kind: "write", SQL: "delete from own.t"})
	if code, out := w.runWith(t.Context(), api); code == 0 || !strings.Contains(out, `"reason":"config"`) {
		t.Errorf("unknown kind: %s", out)
	}
	same("a wrong kind")

	for _, l := range []apiLink{
		{"http://api.example/v1", "x"}, {"https://api.example/v1?token=x", "x"}, {"https://u:p@api.example/v1", "x"},
		{"https://api.example/v1", ""}, {"https://api.example/v1", "a b"}, {"https://api.example/v1", "a\nb"},
	} {
		if l.valid() {
			t.Errorf("%+v is taken", l)
		}
	}
}

func TestParseAnswerChecksTheShape(t *testing.T) {
	t.Parallel()
	read := Query{Kind: QueryRead, SQL: "select 1"}
	rows := func(n int) string { return strings.TrimSuffix(strings.Repeat(`["x"],`, n), ",") }
	good := `{"v":1,"statements":[{"columns":["a"],"rows":[["x"],[null]],"ms":3}]}`
	if _, err := ParseAnswer([]byte(good), read); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAnswer([]byte(`{"v":1,"statements":[{"columns":["a"],"rows":[`+rows(500)+`],"ms":3}]}`), read); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		body string
		q    Query
	}{
		"not JSON":              {`x`, read},
		"two answers":           {good + good, read},
		"unknown field":         {`{"v":1,"kind":"change","statements":[{"ms":1}]}`, read},
		"other version":         {`{"v":2,"statements":[{"ms":1}]}`, read},
		"unknown reason":        {`{"v":1,"reason":"marker"}`, read},
		"no statement":          {`{"v":1}`, read},
		"more statements":       {`{"v":1,"statements":[{"ms":1},{"ms":1}]}`, read},
		"501 rows":              {`{"v":1,"statements":[{"columns":["a"],"rows":[` + rows(501) + `],"ms":3}]}`, read},
		"wider row":             {`{"v":1,"statements":[{"columns":["a"],"rows":[["x","y"]],"ms":3}]}`, read},
		"long value":            {`{"v":1,"statements":[{"columns":["a"],"rows":[["` + strings.Repeat("x", 2001) + `"]],"ms":3}]}`, read},
		"long message":          {`{"v":1,"reason":"failed","message":"` + strings.Repeat("x", 2001) + `"}`, read},
		"too much":              {`{"v":1,"statements":[{"columns":["a"],"rows":[` + strings.TrimSuffix(strings.Repeat(`["`+strings.Repeat("x", 1900)+`"],`, 145), ",") + `],"ms":3}]}`, read},
		"body too big":          {good + strings.Repeat(" ", MaxAnswerBody), read},
		"kept read":             {`{"v":1,"kept":true,"statements":[{"ms":1}]}`, read},
		"message without cause": {`{"v":1,"reason":"timeout","message":"x"}`, read},
		"tables in a read":      {`{"v":1,"statements":[{"ms":1}],"tables":[{"schema":"a","name":"b","columns":[]}]}`, read},
		"deploybot unasked":     {`{"v":1,"reason":"deploybot"}`, Query{Kind: QueryRead, SQL: "select 1"}},
		"privileged agent":      {`{"v":1,"privileged":true,"statements":[{"ms":1}]}`, Query{Kind: QueryRead, SQL: "select 1", RefusePrivileged: true}},
		"change not kept":       {`{"v":1,"statements":[{"ms":1}]}`, Query{Kind: QueryChange, SQL: "select 1"}},
		"a later statement":     {`{"v":1,"reason":"failed","statement":2}`, read},
		"failed and succeeded":  {`{"v":1,"reason":"failed","statement":1,"statements":[{"ms":1}]}`, read},
		"stopped in between":    {`{"v":1,"reason":"failed","statements":[{"ms":1}]}`, Query{Kind: QueryRead, SQL: "select 1; select 2"}},
		"text of its own":       {`{"v":1,"reason":"not_allowed","statement":1}`, read},
		"refused text ran":      {`{"v":1}`, Query{Kind: QueryRead, SQL: "commit"}},
		"refused text failed":   {`{"v":1,"reason":"failed","statement":1}`, Query{Kind: QueryRead, SQL: "commit"}},
		"tables at a statement": {`{"v":1,"reason":"failed","statement":1}`, Query{Kind: QueryTables}},
		"long column":           {`{"v":1,"statements":[{"columns":["` + strings.Repeat("x", 2001) + `"],"ms":1}]}`, read},
		"long table":            {`{"v":1,"tables":[{"schema":"a","name":"` + strings.Repeat("x", 2001) + `","columns":[]}]}`, Query{Kind: QueryTables}},
		"negative count":        {`{"v":1,"statements":[{"affected":-1,"ms":1}]}`, read},
	} {
		if _, err := ParseAnswer([]byte(c.body), c.q); err == nil {
			t.Errorf("%s (%s) is taken", name, strconv.Itoa(len(c.body)))
		}
	}
}
