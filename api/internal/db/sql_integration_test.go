package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// SQL runs and requests (api-v1 v1.129 and v1.130, migration 0081).

const sqlMigration = "0081_sql_runs.sql"

func hasSQLSchema(t *testing.T, ctx context.Context, d *DB) bool {
	t.Helper()
	var tables, columns int
	if err := d.pool.QueryRow(ctx, `
SELECT (SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app' AND table_name IN ('sql_runs', 'sql_requests')),
       (SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'project_databases' AND column_name IN ('read_url_set', 'read_url_key'))`).Scan(&tables, &columns); err != nil {
		t.Fatal(err)
	}
	if tables != columns || tables == 1 {
		t.Fatalf("%d tables, %d columns", tables, columns)
	}
	return tables == 2
}

func dropSQLSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropSealedSchema(t, ctx, conn) // 0086 added a column
	body, err := migrations.FS.ReadFile("0081_sql_runs.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0081 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+sqlMigration+`')`); err != nil {
		t.Fatal(err)
	}
}

// TestSQLMigration runs 0081 up, down and up again on a test database.
func TestSQLMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	body, err := migrations.FS.ReadFile(sqlMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(sqlMigration) || numberedSQL("0081_sql_runs.down.sql") {
		t.Fatal("0081 numbering")
	}
	d, url := openCopyTestDB(t, ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0081: %v", err)
		}
	})
	assertUp := func() {
		t.Helper()
		if !hasSQLSchema(t, ctx, d) {
			t.Fatal("0081 is not up")
		}
		assertTablePrivs(t, d, ctx, "sql_requests", true, true, false, true, []string{"state", "expires_at", "done_at", "allowed_until", "ended_at"})
		// The text, the kind and the person of a run are written once.
		assertTablePrivs(t, d, ctx, "sql_runs", true, true, false, true, []string{
			"state", "wait", "host_id", "job_hash", "job_read_at", "task_id", "started_at", "deadline_at", "finished_at", "reason", "code", "message",
			"error_statement", "error_position", "privileged", "unguarded", "statements", "result_nonce", "result_ciphertext", "result_key_version", "result_until", "cleanup"})
	}
	assertUp()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropSQLSchema(t, ctx, conn)
	if hasSQLSchema(t, ctx, d) {
		t.Fatal("0081 after down")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatal(err)
	}
	assertUp()
}

type sqlWorld struct {
	backupWorld
	db    store.Database
	agent store.OAuthGrant
}

func newSQLWorld(p parity) sqlWorld {
	w := newBackupWorld(p)
	in := w.database("main", p.at)
	in.ReadURLSet, in.ReadURLKey = "app", "DATABASE_READ_URL"
	db, _, err := p.st.PutDatabase(p.ctx, in)
	w.must(err)
	return sqlWorld{backupWorld: w, db: db, agent: p.grant(w.user, "sql")}
}

func (w sqlWorld) is(err, want error) {
	w.t.Helper()
	if !errors.Is(err, want) {
		w.t.Fatalf("got %v, want %v", err, want)
	}
}

func (w sqlWorld) run(kind, sql string, grant *uuid.UUID, at time.Time) store.SQLRun {
	r := store.SQLRun{ID: uuid.New(), DatabaseID: w.db.ID, UserID: &w.user, GrantID: grant, Via: "console", Kind: kind, SQL: sql,
		Login: store.SQLLoginRead, SeenHash: "seen", HostID: w.host, CreatedAt: at}
	if grant != nil {
		r.Via = "mcp"
	}
	return r
}

// started queues and starts a run and returns its token's hash.
func (w sqlWorld) started(r store.SQLRun, at time.Time) (job []byte, task uuid.UUID) {
	w.t.Helper()
	w.must(w.st.QueueSQLRun(w.ctx, r))
	_, job, _ = secret.NewToken()
	task, end := uuid.New(), at.Add(time.Minute)
	w.must(w.st.StartSQLRun(w.ctx, r.ID, w.host, store.SQLStart{JobHash: job, TaskID: &task, StartedAt: &at, DeadlineAt: &end}))
	return job, task
}

func (w sqlWorld) request(kind, sql string, grant uuid.UUID, at time.Time) []byte {
	w.t.Helper()
	_, hash, _ := secret.NewToken()
	w.must(w.st.CreateSQLRequest(w.ctx, hash, store.SQLRequest{
		RequestMeta: store.RequestMeta{UserID: w.user, ProjectID: w.project, Reason: "find a slow query", CreatedAt: at, ExpiresAt: at.Add(store.SQLRequestTTL)},
		DatabaseID:  w.db.ID, GrantID: grant, Kind: kind, SQL: sql, Login: store.SQLLoginRead, SeenHash: "seen",
	}))
	return hash
}

func sqlRunScenario(w sqlWorld) {
	st, ctx, at := w.st, w.ctx, w.at
	yes, no, affected := true, false, int64(3)

	got, err := st.DatabaseByID(ctx, w.db.ID)
	w.must(err)
	if got.ReadURLSet != "app" || got.ReadURLKey != "DATABASE_READ_URL" {
		w.t.Fatalf("read login %+v", got.DatabaseSettings)
	}
	got.ReadURLSet, got.ReadURLKey = "", ""
	if got, _, err = st.PutDatabase(ctx, got); err != nil || got.ReadURLSet != "" || got.ReadURLKey != "" {
		w.t.Fatalf("read login after a change %+v %v", got.DatabaseSettings, err)
	}

	// One at a time, for a database that is there and stays.
	first := w.run("read", "SELECT 1", nil, at)
	signIn := uuid.New()
	first.SessionID = &signIn
	w.must(st.QueueSQLRun(ctx, first))
	w.is(st.QueueSQLRun(ctx, w.run("read", "SELECT 2", nil, at)), store.ErrConflict)
	other := w.run("read", "SELECT 2", nil, at)
	other.DatabaseID = uuid.New()
	w.is(st.QueueSQLRun(ctx, other), store.ErrNotFound)

	// Waiting, starting, back to waiting, starting again.
	w.must(st.SetSQLRunWait(ctx, first.ID, "memory"))
	if r, err := st.GetSQLRun(ctx, first.ID); err != nil || r.Wait != "memory" || r.State != store.RunQueued || r.UserEmail == "" || r.Agent() || r.SessionID == nil || *r.SessionID != signIn {
		w.t.Fatalf("waiting %+v %v", r, err)
	}
	_, job, _ := secret.NewToken()
	task, end := uuid.New(), at.Add(time.Minute)
	start := store.SQLStart{JobHash: job, TaskID: &task, StartedAt: &at, DeadlineAt: &end}
	w.must(st.StartSQLRun(ctx, first.ID, w.host, start))
	w.is(st.StartSQLRun(ctx, first.ID, w.host, start), store.ErrNotFound)
	w.is(st.SetSQLRunWait(ctx, first.ID, "memory"), store.ErrNotFound)
	w.must(st.RequeueSQLRun(ctx, first.ID, "busy"))
	_, err = st.TakeSQLJob(ctx, job, at, end)
	w.is(err, store.ErrNotFound)
	w.must(st.StartSQLRun(ctx, first.ID, w.host, start))
	if active, err := st.ListActiveSQLRuns(ctx); err != nil || !slices.ContainsFunc(active, func(r store.SQLRun) bool { return r.ID == first.ID }) {
		w.t.Fatalf("active %v", err)
	}
	if clean, err := st.ListSQLCleanups(ctx); err != nil || slices.ContainsFunc(clean, func(r store.SQLRun) bool { return r.ID == first.ID }) {
		w.t.Fatalf("a running container is not cleaned up: %v", err)
	}

	// The token reads once, before the end, and writes only after it read.
	_, wrong, _ := secret.NewToken()
	for _, token := range [][]byte{wrong, nil, {}} {
		_, err = st.TakeSQLJob(ctx, token, at, end)
		w.is(err, store.ErrNotFound)
	}
	_, err = st.TakeSQLJob(ctx, job, end, end.Add(time.Minute))
	w.is(err, store.ErrNotFound)
	_, err = st.SQLRunByJob(ctx, job, at)
	w.is(err, store.ErrNotFound)
	w.is(st.FinishSQLRun(ctx, first.ID, job, store.SQLFinish{}, at), store.ErrNotFound)
	end = at.Add(90 * time.Second)
	if r, err := st.TakeSQLJob(ctx, job, at, end); err != nil || r.ID != first.ID || r.SQL != "SELECT 1" || !r.DeadlineAt.Equal(end) {
		w.t.Fatalf("job %+v %v", r, err)
	}
	_, err = st.TakeSQLJob(ctx, job, at, end)
	w.is(err, store.ErrNotFound)
	w.is(st.RequeueSQLRun(ctx, first.ID, "busy"), store.ErrNotFound)
	_, err = st.SQLRunByJob(ctx, job, end)
	w.is(err, store.ErrNotFound)
	if r, err := st.SQLRunByJob(ctx, job, at); err != nil || r.ID != first.ID {
		w.t.Fatalf("by job %v", err)
	}
	if r, err := st.SQLRunByTask(ctx, w.host, task); err != nil || r.ID != first.ID {
		w.t.Fatalf("by task %v", err)
	}
	_, err = st.SQLRunByTask(ctx, uuid.New(), task)
	w.is(err, store.ErrNotFound)

	// One write, which ends the run, and one read of the rows.
	done := store.SQLFinish{Privileged: &yes, Unguarded: true, Statements: []store.SQLStatement{{Rows: 2, Cut: true, MS: 4}, {Affected: &affected, MS: 1}},
		Result: &store.SealedResult{Nonce: []byte{1}, Ciphertext: []byte{2}, KeyVersion: 1, Until: at.Add(10 * time.Minute)}}
	w.is(st.FinishSQLRun(ctx, first.ID, wrong, done, at), store.ErrNotFound)
	w.is(st.FinishSQLRun(ctx, first.ID, job, done, end), store.ErrNotFound)
	w.must(st.FinishSQLRun(ctx, first.ID, job, done, at))
	w.is(st.FinishSQLRun(ctx, first.ID, job, done, at), store.ErrNotFound)
	w.is(st.FinishSQLRun(ctx, first.ID, nil, store.SQLFinish{Reason: "timeout"}, at), store.ErrNotFound)
	r, err := st.GetSQLRun(ctx, first.ID)
	w.must(err)
	if r.State != store.RunSucceeded || r.JobHash != nil || r.Result != nil || !*r.Privileged || !r.Unguarded || len(r.Statements) != 2 ||
		r.Statements[0] != done.Statements[0] || *r.Statements[1].Affected != 3 || !r.Cleanup || !r.FinishedAt.Equal(at) {
		w.t.Fatalf("ended %+v", r)
	}
	_, err = st.TakeSQLResult(ctx, first.ID, at.Add(10*time.Minute))
	w.is(err, store.ErrNotFound)
	if res, err := st.TakeSQLResult(ctx, first.ID, at); err != nil || res.Nonce[0] != 1 || res.Ciphertext[0] != 2 {
		w.t.Fatalf("result %v", err)
	}
	_, err = st.TakeSQLResult(ctx, first.ID, at)
	w.is(err, store.ErrNotFound)

	// What the newest run says about the login counts.
	second := w.run("read", "SELECT 2", &w.agent.ID, at.Add(time.Second))
	w.started(second, at)
	w.must(st.FinishSQLRun(ctx, second.ID, nil, store.SQLFinish{Reason: "sql_error", Code: "42P01", Message: "no table", Statement: 1, Position: 15}, at))
	if r, err := st.GetSQLRun(ctx, second.ID); err != nil || r.State != store.RunFailed || r.Reason != "sql_error" || r.Code != "42P01" || r.Message != "no table" ||
		r.Statement != 1 || r.Position != 15 || !r.Agent() || r.ClientName != "sql" || *r.GrantID != w.agent.ID || len(r.Statements) != 0 {
		w.t.Fatalf("failed %+v %v", r, err)
	}
	if p, err := st.LoginPrivileged(ctx, w.db.ID, "seen"); err != nil || p == nil || !*p {
		w.t.Fatalf("privileged %v %v", p, err)
	}
	tables := w.run("tables", "", nil, at.Add(2*time.Second))
	w.started(tables, at)
	w.must(st.FinishSQLRun(ctx, tables.ID, nil, store.SQLFinish{Privileged: &no, Result: done.Result}, at))
	if p, err := st.LoginPrivileged(ctx, w.db.ID, "seen"); err != nil || p == nil || *p {
		w.t.Fatalf("privileged %v %v", p, err)
	}
	if p, err := st.LoginPrivileged(ctx, w.db.ID, "changed"); err != nil || p != nil {
		w.t.Fatalf("privileged after a change %v %v", p, err)
	}

	// The list leaves the tables out, and an agent sees its own.
	list := func(grant *uuid.UUID, limit int) []uuid.UUID {
		w.t.Helper()
		runs, err := st.ListSQLRuns(ctx, w.db.ID, grant, limit)
		w.must(err)
		ids := []uuid.UUID{}
		for _, r := range runs {
			ids = append(ids, r.ID)
		}
		return ids
	}
	if got := list(nil, 10); !slices.Equal(got, []uuid.UUID{second.ID, first.ID}) {
		w.t.Fatalf("list %v", got)
	}
	if got := list(nil, 1); !slices.Equal(got, []uuid.UUID{second.ID}) {
		w.t.Fatalf("list of one %v", got)
	}
	if got := list(&w.agent.ID, 10); !slices.Equal(got, []uuid.UUID{second.ID}) {
		w.t.Fatalf("the agent's list %v", got)
	}
	for agents, want := range map[bool]int{false: 2, true: 1} {
		if n, err := st.CountSQLRuns(ctx, w.db.ID, agents, at); err != nil || n != want {
			w.t.Fatalf("count agents=%v %d %v", agents, n, err)
		}
	}
	if n, err := st.CountSQLRuns(ctx, w.db.ID, false, at.Add(time.Second)); err != nil || n != 1 {
		w.t.Fatalf("count since %d %v", n, err)
	}

	// Rows nobody read are forgotten, runs with a container are kept.
	w.must(st.ForgetSQLResults(ctx, at.Add(10*time.Minute)))
	_, err = st.TakeSQLResult(ctx, tables.ID, at)
	w.is(err, store.ErrNotFound)
	w.must(st.SQLRunCleaned(ctx, first.ID))
	if clean, err := st.ListSQLCleanups(ctx); err != nil || slices.ContainsFunc(clean, func(r store.SQLRun) bool { return r.ID == first.ID }) ||
		!slices.ContainsFunc(clean, func(r store.SQLRun) bool { return r.ID == second.ID }) {
		w.t.Fatalf("cleanups %v", err)
	}
	w.must(st.PruneSQLRuns(ctx, at.Add(time.Hour)))
	if got := list(nil, 10); !slices.Equal(got, []uuid.UUID{second.ID}) {
		w.t.Fatalf("after pruning %v", got)
	}

	// A restore keeps runs out.
	storage := w.storage(at)
	w.must(st.SetBackupStorage(ctx, storage))
	backup, err := w.queue(w.db.ID, store.RunBySchedule, at)
	w.must(err)
	w.start(backup, storage.ID, at)
	w.must(st.FinishRun(ctx, backup, store.RunFinish{}, at))
	restore := store.DatabaseRun{ID: uuid.New(), DatabaseID: w.db.ID, Kind: store.RunRestore, Trigger: store.RunByPerson, HostID: w.host,
		CreatedAt: at, RequestedBy: &w.user, Via: "session", SourceRunID: &backup, SourceAt: &at}
	w.must(st.QueueRun(ctx, restore))
	w.is(st.QueueSQLRun(ctx, w.run("read", "SELECT 3", nil, at)), store.ErrDatabaseReplaced)
	w.must(st.FinishRun(ctx, restore.ID, store.RunFinish{Reason: "waited"}, at))
	third := w.run("read", "SELECT 3", nil, at)
	w.must(st.QueueSQLRun(ctx, third))

	// A removed database stays while a run or a container of it is there.
	w.must(st.RemoveDatabase(ctx, w.project, "main", w.user, at))
	w.is(st.QueueSQLRun(ctx, w.run("read", "SELECT 4", nil, at)), store.ErrNotFound)
	w.must(st.RunFilesGone(ctx, backup))
	w.must(st.RunCleaned(ctx, backup))
	there := func(want bool) {
		w.t.Helper()
		w.must(st.PruneDatabases(ctx, at.Add(time.Hour)))
		if _, err := st.DatabaseByID(ctx, w.db.ID); want != (err == nil) || err != nil && !errors.Is(err, store.ErrNotFound) {
			w.t.Fatalf("database there: %v", err)
		}
	}
	there(true)
	w.must(st.FinishSQLRun(ctx, third.ID, nil, store.SQLFinish{Reason: "database_gone"}, at))
	there(true)
	w.must(st.SQLRunCleaned(ctx, second.ID))
	w.must(st.SQLRunCleaned(ctx, tables.ID))
	there(false)
	_, err = st.GetSQLRun(ctx, third.ID)
	w.is(err, store.ErrNotFound)
}

func sqlAccessScenario(w sqlWorld) {
	st, ctx, at := w.st, w.ctx, w.at
	second := w.grant(w.user, "sql2")
	stranger := w.parity.user("sqlx").ID
	state := func(hash []byte, at time.Time) string {
		w.t.Helper()
		r, err := st.GetSQLRequest(ctx, hash)
		w.must(err)
		return r.StateAt(at)
	}
	want := func(hash []byte, at time.Time, want string) {
		w.t.Helper()
		if got := state(hash, at); got != want {
			w.t.Fatalf("state %s, want %s", got, want)
		}
	}
	open := func(grant uuid.UUID, at time.Time) error {
		_, err := st.OpenSQLAccess(ctx, w.db.ID, grant, at)
		return err
	}

	// A new ask replaces the connection's open one of the same kind only.
	first := w.request(store.SQLRequestAccess, "", w.agent.ID, at)
	change := w.request(store.SQLRequestChange, "DELETE FROM a", w.agent.ID, at)
	replaced := first
	first = w.request(store.SQLRequestAccess, "", w.agent.ID, at)
	want(replaced, at, store.RequestExpired)
	want(change, at, store.RequestPending)
	want(first, at, store.RequestPending)
	r, err := st.GetSQLRequest(ctx, change)
	w.must(err)
	if r.SQL != "DELETE FROM a" || r.DatabaseName != "main" || r.ClientName != "sql" || r.Login != store.SQLLoginRead || r.SeenHash != "seen" || r.Gone || r.GrantRevoked {
		w.t.Fatalf("request %+v", r)
	}

	// Approving is the person's, once, in time, and opens 30 minutes.
	_, err = st.ApproveSQLAccess(ctx, first, stranger, at)
	w.is(err, store.ErrNotFound)
	_, err = st.ApproveSQLAccess(ctx, first, w.user, at.Add(store.SQLRequestTTL))
	w.is(err, store.ErrRequestExpired)
	_, err = st.ApproveSQLAccess(ctx, change, w.user, at)
	w.is(err, store.ErrInvalid)
	w.is(open(w.agent.ID, at), store.ErrNotFound)
	if r, err = st.ApproveSQLAccess(ctx, first, w.user, at); err != nil || !r.AllowedUntil.Equal(at.Add(store.SQLAccessFor)) || r.StateAt(at) != store.RequestApproved {
		w.t.Fatalf("approved %+v %v", r, err)
	}
	_, err = st.ApproveSQLAccess(ctx, first, w.user, at)
	w.is(err, store.ErrRequestUsed)
	w.is(st.DeclineSQLRequest(ctx, first, w.user, at), store.ErrRequestUsed)
	last := at.Add(store.SQLAccessFor - time.Microsecond)
	w.must(open(w.agent.ID, last))
	w.is(open(w.agent.ID, at.Add(store.SQLAccessFor)), store.ErrNotFound)
	w.is(open(second.ID, at), store.ErrNotFound)
	want(first, at.Add(store.SQLAccessFor), store.UnlockEnded)

	// The next access of the same connection ends the one before.
	next := w.request(store.SQLRequestAccess, "", w.agent.ID, at)
	want(first, at, store.RequestApproved)
	_, err = st.ApproveSQLAccess(ctx, next, w.user, at.Add(time.Minute))
	w.must(err)
	want(first, at.Add(time.Minute), store.UnlockEnded)
	theirs := w.request(store.SQLRequestAccess, "", second.ID, at)
	_, err = st.ApproveSQLAccess(ctx, theirs, w.user, at)
	w.must(err)
	if list, err := st.ListSQLAccess(ctx, w.db.ID, at.Add(time.Minute)); err != nil || len(list) != 2 || list[0].GrantID != second.ID || list[1].GrantID != w.agent.ID {
		w.t.Fatalf("list %+v %v", list, err)
	}

	// Ending one, declining, ending all of a person.
	w.must(st.EndSQLAccess(ctx, theirs, at.Add(time.Minute)))
	w.is(st.EndSQLAccess(ctx, theirs, at.Add(time.Minute)), store.ErrNotFound)
	w.is(open(second.ID, at.Add(time.Minute)), store.ErrNotFound)
	w.is(st.DeclineSQLRequest(ctx, change, stranger, at), store.ErrNotFound)
	w.must(st.DeclineSQLRequest(ctx, change, w.user, at))
	want(change, at, store.RequestDeclined)
	if ended, err := st.EndUserSQLAccess(ctx, stranger, at.Add(time.Minute)); err != nil || len(ended) != 0 {
		w.t.Fatalf("ended of a stranger %v %v", ended, err)
	}
	if ended, err := st.EndUserSQLAccess(ctx, w.user, at.Add(time.Minute)); err != nil || len(ended) != 1 || ended[0].GrantID != w.agent.ID || ended[0].EndedAt == nil {
		w.t.Fatalf("ended %+v %v", ended, err)
	}
	want(next, at.Add(time.Minute), store.UnlockEnded)

	// A removed connection takes its access and its asks with it.
	access := w.request(store.SQLRequestAccess, "", second.ID, at)
	_, err = st.ApproveSQLAccess(ctx, access, w.user, at)
	w.must(err)
	pending := w.request(store.SQLRequestAccess, "", second.ID, at)
	w.must(st.RevokeUserGrant(ctx, w.user, second.ID, at))
	w.is(open(second.ID, at), store.ErrNotFound)
	want(access, at, store.UnlockEnded)
	want(pending, at, store.RequestExpired)
	_, err = st.ApproveSQLAccess(ctx, pending, w.user, at)
	w.is(err, store.ErrRequestExpired)

	// So does a removed database.
	access = w.request(store.SQLRequestAccess, "", w.agent.ID, at)
	_, err = st.ApproveSQLAccess(ctx, access, w.user, at)
	w.must(err)
	w.must(st.RemoveDatabase(ctx, w.project, "main", w.user, at))
	w.is(open(w.agent.ID, at), store.ErrNotFound)
	want(access, at, store.UnlockEnded)
	_, hash, _ := secret.NewToken()
	w.is(st.CreateSQLRequest(ctx, hash, store.SQLRequest{RequestMeta: store.RequestMeta{UserID: w.user, ProjectID: w.project, Reason: "r", CreatedAt: at, ExpiresAt: at.Add(time.Hour)},
		DatabaseID: w.db.ID, GrantID: w.agent.ID, Kind: store.SQLRequestAccess, Login: store.SQLLoginRead, SeenHash: "seen"}), store.ErrNotFound)
}

// sqlChangeScenario: an agent's proposal and the run that the person's yes
// starts (api-v1 v1.130).
func sqlChangeScenario(w sqlWorld) {
	st, ctx, at := w.st, w.ctx, w.at
	stranger := w.parity.user("sqlc").ID
	run := func() store.SQLRun {
		r := w.run("change", "DELETE FROM a", nil, at)
		r.GrantID = &w.agent.ID
		return r
	}
	want := func(hash []byte, state string) {
		w.t.Helper()
		if r, err := st.GetSQLRequest(ctx, hash); err != nil || r.StateAt(at) != state {
			w.t.Fatalf("state %s, want %s (%v)", r.StateAt(at), state, err)
		}
	}
	change := w.request(store.SQLRequestChange, "DELETE FROM a", w.agent.ID, at)
	r := run()
	r.RequestHash = change
	_, err := st.ApproveSQLChange(ctx, change, stranger, r, at)
	w.is(err, store.ErrNotFound)
	_, err = st.ApproveSQLChange(ctx, change, w.user, r, at.Add(store.SQLRequestTTL))
	w.is(err, store.ErrRequestExpired)
	elsewhere := r
	elsewhere.DatabaseID = uuid.New()
	_, err = st.ApproveSQLChange(ctx, change, w.user, elsewhere, at)
	w.is(err, store.ErrInvalid)
	access := w.request(store.SQLRequestAccess, "", w.agent.ID, at)
	_, err = st.ApproveSQLChange(ctx, access, w.user, r, at)
	w.is(err, store.ErrInvalid)

	// While another run is going, neither the yes nor the run is saved.
	busy := w.run("read", "SELECT 1", nil, at)
	w.started(busy, at)
	_, err = st.ApproveSQLChange(ctx, change, w.user, r, at)
	w.is(err, store.ErrConflict)
	want(change, store.RequestPending)
	_, err = st.SQLRunByRequest(ctx, change)
	w.is(err, store.ErrNotFound)
	w.must(st.FinishSQLRun(ctx, busy.ID, nil, store.SQLFinish{Reason: "timeout"}, at))

	req, err := st.ApproveSQLChange(ctx, change, w.user, r, at)
	if err != nil || req.State != store.RequestApproved || req.AllowedUntil != nil {
		w.t.Fatalf("approved %+v %v", req, err)
	}
	want(change, store.RequestApproved)
	if got, err := st.SQLRunByRequest(ctx, change); err != nil || got.ID != r.ID || got.State != store.RunQueued || got.Agent() || !got.Writes() || got.ClientName != "sql" {
		w.t.Fatalf("run %+v %v", got, err)
	}
	// A lost end of a change is unknown once its text was read.
	for _, read := range []bool{false, true} {
		reason := "no_result"
		if !read {
			w.must(st.FinishSQLRun(ctx, r.ID, nil, store.SQLFinish{Reason: reason}, at))
		} else {
			r = run()
			job, _ := w.started(r, at)
			_, err := st.TakeSQLJob(ctx, job, at, at.Add(time.Minute))
			w.must(err)
			w.must(st.FinishSQLRun(ctx, r.ID, nil, store.SQLFinish{Reason: reason}, at))
			reason = store.SQLUnknown
		}
		if got, err := st.GetSQLRun(ctx, r.ID); err != nil || got.Reason != reason || got.State != store.RunFailed {
			w.t.Fatalf("read %v: %+v %v", read, got, err)
		}
	}
	// It runs once, and it opens no reading.
	_, err = st.ApproveSQLChange(ctx, change, w.user, run(), at)
	w.is(err, store.ErrRequestUsed)
	_, err = st.OpenSQLAccess(ctx, w.db.ID, w.agent.ID, at)
	w.is(err, store.ErrNotFound)
}

func TestParitySQLChange(t *testing.T) {
	runParity(t, func(p parity) { sqlChangeScenario(newSQLWorld(p)) })
}

func TestParitySQLRuns(t *testing.T) {
	runParity(t, func(p parity) { sqlRunScenario(newSQLWorld(p)) })
}

func TestParitySQLAccess(t *testing.T) {
	runParity(t, func(p parity) { sqlAccessScenario(newSQLWorld(p)) })
}

// TestSQLAsAPIRole runs the scenarios through a deploybot_api login, so a
// missing grant fails here.
func TestSQLAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	for _, scenario := range []func(sqlWorld){sqlRunScenario, sqlAccessScenario, sqlChangeScenario} {
		w := newSQLWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
		w.st = api
		scenario(w)
	}
}
