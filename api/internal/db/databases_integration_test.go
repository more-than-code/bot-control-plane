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
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Database backups (api-v1 v1.91, migration 0055), their tests and restores
// (api-v1 v1.92, migration 0056).

const (
	backupMigration  = "0055_database_backups.sql"
	restoreMigration = "0056_database_restores.sql"
)

var testRecipient = "age1" + strings.Repeat("q", 58)

func backupTables(t *testing.T, d *DB, ctx context.Context) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM information_schema.tables WHERE table_schema = 'app'
AND table_name IN ('backup_storage', 'project_databases', 'database_runs', 'database_requests', 'instance')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// restoreColumns counts what 0056 adds.
func restoreColumns(t *testing.T, d *DB, ctx context.Context) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND ((table_name = 'project_databases' AND column_name = 'test')
OR (table_name = 'database_runs' AND column_name IN ('step', 'source_run_id', 'source_at', 'held', 'holding', 'names')))`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestDatabaseBackupsMigration runs 0055 and 0056 up, down, and up again on a
// test database.
func TestDatabaseBackupsMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	forget := func(ctx context.Context, names ...string) {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = ANY($1)`, names); err != nil {
			t.Error(err)
		}
		if err := Migrate(ctx, url); err != nil {
			t.Errorf("restore migrate: %v", err)
		}
	}
	restore := func(ctx context.Context) { forget(ctx, backupMigration, restoreMigration) }
	t.Cleanup(func() {
		// Put 0055 and 0056 back when a failed run left them rolled back.
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		switch {
		case backupTables(t, d, ctx) == 0:
			restore(ctx)
		case restoreColumns(t, d, ctx) == 0:
			forget(ctx, restoreMigration)
		}
	})
	assertUp := func() {
		t.Helper()
		if n := backupTables(t, d, ctx); n != 5 {
			t.Fatalf("%d tables", n)
		}
		assertNewestProblemsSchema(t, ctx, d)
		assertTablePrivs(t, d, ctx, "backup_storage", true, true, false, true, []string{"retired_at"})
		assertTablePrivs(t, d, ctx, "database_requests", true, true, false, true, []string{"state", "done_at", "expires_at"})
		assertTablePrivs(t, d, ctx, "instance", true, false, false, false, nil)
		// The sealed key of a database is written once.
		assertTablePrivs(t, d, ctx, "project_databases", true, true, false, true, []string{
			"host_id", "url_set", "url_key", "network", "networks", "schemas", "schedule", "schedule_at", "schedule_day", "test",
			"keep_hourly_days", "keep_daily_days", "next_run_at", "scheduled_since", "source_changed_at", "updated_at", "updated_by", "removed_at"})
		if n := restoreColumns(t, d, ctx); n != 7 {
			t.Fatalf("%d columns of 0056", n)
		}
		var rows int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.instance`).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("instance rows %d %v", rows, err)
		}
	}
	assertUp()

	for _, name := range []string{backupMigration, restoreMigration} {
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(body), "\n") {
			if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
				t.Fatalf("%s: comment contains a semicolon or an apostrophe: %s", name, trim)
			}
		}
		if !numberedSQL(name) || numberedSQL(strings.TrimSuffix(name, ".sql")+".down.sql") {
			t.Fatal(name, "numbering")
		}
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	down := func(name string) {
		t.Helper()
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// 0056 alone, with rows that 0055 does not know, then both.
	w := newBackupWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	db, source := w.tested()
	down("0056_database_restores.down.sql")
	if n := restoreColumns(t, d, ctx); n != 0 {
		t.Fatalf("%d columns after down", n)
	}
	forget(ctx, restoreMigration)
	assertUp()
	if runs, err := d.ListRuns(ctx, db, "", 10); err != nil || !slices.Equal(runIDs(runs), []uuid.UUID{source}) {
		t.Fatalf("runs after down %v %v", runs, err)
	}
	down("0056_database_restores.down.sql")
	down("0055_database_backups.down.sql")
	if n := backupTables(t, d, ctx); n != 0 {
		t.Fatalf("%d tables after down", n)
	}
	restore(ctx)
	assertUp()
}

// backupWorld is one project with a host, and the store the scenario runs on.
type backupWorld struct {
	parity
	org, user, project, host uuid.UUID
}

func newBackupWorld(p parity) backupWorld {
	owner := p.user("bk")
	org := p.org(owner.ID)
	return backupWorld{parity: p, org: org, user: owner.ID, project: p.project(org, owner.ID, "bkp").ID,
		host: p.enroll(org, nil, owner.ID, "bkh").ID}
}

func (w backupWorld) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w backupWorld) storage(at time.Time) store.BackupStorage {
	return store.BackupStorage{ID: uuid.New(), OrgID: w.org, Endpoint: "https://s3.example.com", Region: "r1", Bucket: "b", KeyID: "k",
		Nonce: []byte{1}, Ciphertext: []byte{2}, KeyVersion: 1, RecoveryRecipient: testRecipient, CreatedAt: at, CreatedBy: w.user}
}

func (w backupWorld) database(name string, at time.Time) store.Database {
	return store.Database{
		ID: uuid.New(), ProjectID: w.project, Name: name,
		DatabaseSettings: store.DatabaseSettings{
			HostID: w.host, URLSet: "app", URLKey: "DATABASE_URL", Network: store.DatabaseNetworkProject, Networks: []string{"shared"},
			Schemas: []string{"app", "public"}, Schedule: schedule.Rule{Every: schedule.Hourly}, KeepHourlyDays: 2, KeepDailyDays: 31, Test: store.TestWeekly,
		},
		Recipient: testRecipient, Nonce: []byte{3}, Ciphertext: []byte{4}, KeyVersion: 1,
		CreatedAt: at, CreatedBy: w.user, UpdatedAt: at, UpdatedBy: w.user,
	}
}

func (w backupWorld) queue(db uuid.UUID, trigger string, at time.Time) (uuid.UUID, error) {
	run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db, Kind: store.RunBackup, Trigger: trigger, HostID: w.host, CreatedAt: at, Via: "api"}
	if trigger == store.RunByPerson {
		run.RequestedBy, run.Via = &w.user, "session"
	}
	return run.ID, w.st.QueueRun(w.ctx, run)
}

func (w backupWorld) start(run, storage uuid.UUID, at time.Time) uuid.UUID {
	w.t.Helper()
	task, end := uuid.New(), at.Add(time.Minute)
	w.must(w.st.StartRun(w.ctx, run, w.host, store.RunStart{StorageID: &storage, ObjectKey: "o/p/d/" + run.String(), TaskID: &task,
		StartedAt: &at, LimitSec: 60, DeadlineAt: &end}))
	return task
}

func runIDs(runs []store.DatabaseRun) []uuid.UUID {
	out := []uuid.UUID{}
	for _, r := range runs {
		out = append(out, r.ID)
	}
	return out
}

// tested is a database with a good backup and a good test of it.
func (w backupWorld) tested() (db, source uuid.UUID) {
	w.t.Helper()
	s := w.storage(w.at)
	w.must(w.st.SetBackupStorage(w.ctx, s))
	v, _, err := w.st.PutDatabase(w.ctx, w.database("main", w.at))
	w.must(err)
	source, err = w.queue(v.ID, store.RunBySchedule, w.at)
	w.must(err)
	w.start(source, s.ID, w.at)
	w.must(w.st.FinishRun(w.ctx, source, store.RunFinish{Bytes: 5, ManifestBytes: 1}, w.at))
	test := store.DatabaseRun{ID: uuid.New(), DatabaseID: v.ID, Kind: store.RunTest, Trigger: store.RunBySchedule, HostID: w.host,
		CreatedAt: w.at.Add(time.Second), Via: "schedule", SourceRunID: &source, SourceAt: &w.at}
	w.must(w.st.QueueRun(w.ctx, test))
	w.start(test.ID, s.ID, w.at)
	w.must(w.st.FinishRun(w.ctx, test.ID, store.RunFinish{}, w.at.Add(time.Second)))
	return v.ID, source
}

// restoreScenario is the life of a restore from its request on.
func restoreScenario(w backupWorld) {
	t, st, ctx, at := w.t, w.st, w.ctx, w.at
	missing := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: %v", what, err)
		}
	}
	db, source := w.tested()
	if v, err := st.DatabaseByID(ctx, db); err != nil || v.Test != store.TestWeekly {
		t.Fatalf("test setting %+v %v", v, err)
	}
	tests, err := st.ListRuns(ctx, db, store.RunTest, 10)
	if err != nil || len(tests) != 1 || tests[0].Stored || tests[0].SourceRunID == nil || *tests[0].SourceRunID != source || !tests[0].SourceAt.Equal(at) {
		t.Fatalf("tests %+v %v", tests, err)
	}
	if runs, err := st.ListRuns(ctx, db, store.RunBackup, 10); err != nil || !slices.Equal(runIDs(runs), []uuid.UUID{source}) || runs[0].SourceAt != nil {
		t.Fatalf("backups %+v %v", runs, err)
	}
	if stored, err := st.ListStoredRuns(ctx, db); err != nil || !slices.Equal(runIDs(stored), []uuid.UUID{source}) {
		t.Fatalf("stored %v %v", stored, err)
	}
	_, err = st.GetRun(ctx, uuid.New())
	missing("unknown run", err)

	at = at.Add(time.Minute)
	ask := func() []byte {
		t.Helper()
		_, hash, _ := secret.NewToken()
		w.must(st.CreateDatabaseRequest(ctx, hash, store.DatabaseRequest{
			RequestMeta: store.RequestMeta{UserID: w.user, ProjectID: w.project, CreatedAt: at, ExpiresAt: at.Add(store.DatabaseRequestTTL)},
			Kind:        store.DatabaseRequestRestore, Name: "main", Restore: &store.DatabaseRestore{RunID: source, Services: []string{"web"}}}))
		return hash
	}
	hash := ask()
	req, err := st.GetDatabaseRequest(ctx, hash)
	if err != nil || req.Kind != store.DatabaseRequestRestore || req.Restore == nil || req.Restore.RunID != source || !slices.Equal(req.Restore.Services, []string{"web"}) {
		t.Fatalf("request %+v %v", req, err)
	}
	if open, err := st.ListOpenRequests(ctx, w.user, at, 60); err != nil || len(open) != 1 || open[0].Type != store.RequestTypeRestore || open[0].Subject != "main" {
		t.Fatalf("open %+v %v", open, err)
	}
	entry := uuid.New()
	restore := func() store.DatabaseRun {
		return store.DatabaseRun{ID: uuid.New(), DatabaseID: db, Kind: store.RunRestore, Trigger: store.RunByPerson, HostID: w.host, CreatedAt: at, RequestedBy: &w.user, Via: "session",
			SourceRunID: &source, SourceAt: &w.at, Held: []store.HeldService{{EntryID: entry, Name: "web", HostID: w.host, HostName: "h"}}, Holding: true}
	}
	wrong := restore()
	other := uuid.New()
	wrong.SourceRunID = &other
	if err := st.ApproveRestoreRequest(ctx, hash, w.user, wrong); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("approve another backup %v", err)
	}
	missing("approve as another person", st.ApproveRestoreRequest(ctx, hash, uuid.New(), restore()))
	busy, err := w.queue(db, store.RunByPerson, at)
	w.must(err)
	if err := st.ApproveRestoreRequest(ctx, hash, w.user, restore()); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("approve beside a run %v", err)
	}
	if r, _ := st.GetDatabaseRequest(ctx, hash); r.State != store.RequestPending {
		t.Fatal("answered although nothing was queued")
	}
	w.must(st.FinishRun(ctx, busy, store.RunFinish{Reason: "login"}, at))
	run := restore()
	w.must(st.ApproveRestoreRequest(ctx, hash, w.user, run))
	if err := st.ApproveRestoreRequest(ctx, hash, w.user, restore()); err == nil {
		t.Fatal("approved twice")
	}
	got, err := st.EntryHeld(ctx, entry)
	if err != nil || got.ID != run.ID || !got.Holding || got.State != store.RunQueued || len(got.Held) != 1 || got.Held[0] != run.Held[0] {
		t.Fatalf("held %+v %v", got, err)
	}
	_, err = st.EntryHeld(ctx, uuid.New())
	missing("another entry", err)
	second, _, err := st.PutDatabase(ctx, w.database("second", at))
	w.must(err)
	both := restore()
	both.DatabaseID = second.ID
	if err := st.QueueRun(ctx, both); !errors.Is(err, store.ErrServiceHeld) {
		t.Fatalf("a service held twice %v", err)
	}
	both.Held = []store.HeldService{{EntryID: uuid.New(), Name: "other", HostID: w.host, HostName: "h"}}
	w.must(st.QueueRun(ctx, both))
	w.must(st.FinishRun(ctx, both.ID, store.RunFinish{Reason: "waited"}, at))
	w.must(st.SetRunHeld(ctx, both.ID, both.Held, false))
	w.must(st.RemoveDatabase(ctx, w.project, "second", w.user, at))

	cur, err := st.GetBackupStorage(ctx, w.org)
	w.must(err)
	missing("unsettle a waiting run", st.UnsettleRun(ctx, run.ID, "unknown", ""))
	task := w.start(run.ID, cur.ID, at)
	run.Held[0].State = store.HeldStopped
	w.must(st.SetRunHeld(ctx, run.ID, run.Held, true))
	w.must(st.UnsettleRun(ctx, run.ID, "unknown", ""))
	_, err = st.RunByTask(ctx, w.host, task)
	missing("the task of an unsettled run", err)
	got, err = st.GetRun(ctx, run.ID)
	if err != nil || got.State != store.RunQueued || got.Step != store.StepSettle || got.Reason != "unknown" || !got.Stored || !got.Cleanup || got.ObjectKey == "" || got.StorageID == nil ||
		got.StartedAt == nil || got.Held[0].State != store.HeldStopped {
		t.Fatalf("unsettled %+v %v", got, err)
	}
	w.start(run.ID, cur.ID, at)
	w.must(st.UnsettleRun(ctx, run.ID, "connect", "check"))
	if got, _ := st.GetRun(ctx, run.ID); got.Reason != "unknown" || got.Wait != "check" {
		t.Fatalf("the first reason is kept: %+v", got)
	}
	holding := func() bool {
		t.Helper()
		list, err := st.ListHoldingRuns(ctx)
		w.must(err)
		return slices.Contains(runIDs(list), run.ID)
	}
	if holding() {
		t.Fatal("a run that has not ended is listed")
	}

	// Removing the database ends it; its services are still to be started.
	w.must(st.RemoveDatabase(ctx, w.project, "main", w.user, at))
	got, err = st.GetRun(ctx, run.ID)
	if err != nil || got.State != store.RunFailed || got.Reason != "unknown" || !got.Holding || !holding() {
		t.Fatalf("removed %+v %v", got, err)
	}
	w.must(st.RunFilesGone(ctx, run.ID))
	w.must(st.RunFilesGone(ctx, source))
	for _, r := range []uuid.UUID{run.ID, source, tests[0].ID} {
		w.must(st.RunCleaned(ctx, r))
	}
	w.must(st.PruneDatabases(ctx, at.Add(time.Minute)))
	if !holding() {
		t.Fatal("pruned while it holds a service")
	}
	run.Held[0].State = store.HeldStarted
	w.must(st.SetRunHeld(ctx, run.ID, run.Held, false))
	_, err = st.EntryHeld(ctx, entry)
	missing("released entry", err)
	w.must(st.PruneDatabases(ctx, at.Add(time.Minute)))
	_, err = st.DatabaseByID(ctx, db)
	missing("pruned database", err)
}

// backupScenario is the whole life of a storage, a database and its runs.
func backupScenario(w backupWorld) {
	t, st, ctx, at := w.t, w.st, w.ctx, w.at
	missing := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: %v", what, err)
		}
	}

	// Storage: one current, a change retires the one before.
	_, err := st.GetBackupStorage(ctx, w.org)
	missing("no storage", err)
	missing("retire none", st.RetireBackupStorage(ctx, w.org, at))
	old, cur := w.storage(at), w.storage(at.Add(time.Second))
	w.must(st.SetBackupStorage(ctx, old))
	w.must(st.SetBackupStorage(ctx, cur))
	got, err := st.GetBackupStorage(ctx, w.org)
	if err != nil || got.ID != cur.ID || got.Bucket != "b" || got.RecoveryRecipient != testRecipient || !got.CreatedAt.Equal(cur.CreatedAt) {
		t.Fatalf("storage %+v %v", got, err)
	}
	if got, err := st.BackupStorageByID(ctx, old.ID); err != nil || got.ID != old.ID {
		t.Fatalf("retired storage %v", err)
	}

	// Database: created, changed, read.
	in := w.database("main", at)
	db, created, err := st.PutDatabase(ctx, in)
	if err != nil || !created || db.ID != in.ID || db.OrgID != w.org || !strings.HasPrefix(db.ProjectSlug, "bkp") || db.Gone ||
		db.NextRunAt == nil || !db.NextRunAt.Equal(at) || db.ScheduledSince == nil || db.SourceChangedAt != nil ||
		!slices.Equal(db.Schemas, in.Schemas) || !slices.Equal(db.Networks, in.Networks) {
		t.Fatalf("create %+v %v %v", db, created, err)
	}
	later := at.Add(time.Minute)
	again := w.database("main", later)
	again.Schemas, again.Networks, again.Recipient = []string{"app"}, nil, "age1"+strings.Repeat("z", 58)
	db2, created, err := st.PutDatabase(ctx, again)
	if err != nil || created || db2.ID != db.ID || db2.Recipient != testRecipient || db2.SourceChangedAt == nil || !db2.SourceChangedAt.Equal(later) ||
		!db2.NextRunAt.Equal(at) || !db2.CreatedAt.Equal(at) || !db2.UpdatedAt.Equal(later) || db2.Networks == nil || len(db2.Networks) != 0 {
		t.Fatalf("change %+v %v %v", db2, created, err)
	}
	bad := w.database("Main", at)
	if _, _, err := st.PutDatabase(ctx, bad); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("bad name %v", err)
	}
	bad = w.database("other", at)
	bad.ProjectID = uuid.New()
	_, _, err = st.PutDatabase(ctx, bad)
	missing("unknown project", err)
	bad = w.database("other", at)
	bad.HostID = uuid.New()
	if _, _, err = st.PutDatabase(ctx, bad); err == nil {
		t.Fatal("unknown host")
	}
	quiet := w.database("a-quiet", at)
	quiet.Schedule = schedule.Rule{Every: schedule.Off}
	q, _, err := st.PutDatabase(ctx, quiet)
	if err != nil || q.NextRunAt != nil || q.ScheduledSince != nil {
		t.Fatalf("quiet %+v %v", q, err)
	}
	if list, err := st.ListDatabases(ctx, w.project); err != nil || len(list) != 2 || list[0].Name != "a-quiet" || list[1].Name != "main" {
		t.Fatalf("list %v %v", list, err)
	}
	if got, err := st.GetDatabase(ctx, w.project, "main"); err != nil || got.ID != db.ID {
		t.Fatalf("get %v", err)
	}
	_, err = st.GetDatabase(ctx, w.project, "nope")
	missing("unknown name", err)
	scheduled := func() []uuid.UUID {
		t.Helper()
		list, err := st.ListScheduledDatabases(ctx)
		w.must(err)
		out := []uuid.UUID{}
		for _, v := range list {
			if v.ProjectID == w.project {
				out = append(out, v.ID)
			}
		}
		return out
	}
	if ids := scheduled(); !slices.Equal(ids, []uuid.UUID{db.ID}) {
		t.Fatalf("scheduled %v", ids)
	}
	next := at.Add(time.Hour)
	w.must(st.SetNextRun(ctx, db.ID, next))
	missing("next run without a schedule", st.SetNextRun(ctx, q.ID, next))
	if got, _ := st.DatabaseByID(ctx, db.ID); !got.NextRunAt.Equal(next) {
		t.Fatal("next run")
	}

	// Runs: one active per database.
	r1, err := w.queue(db.ID, store.RunBySchedule, at)
	w.must(err)
	if _, err := w.queue(db.ID, store.RunByPerson, at); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second active %v", err)
	}
	_, err = w.queue(uuid.New(), store.RunByPerson, at)
	missing("run of nothing", err)
	w.must(st.SetRunWait(ctx, r1, "memory"))
	missing("requeue a waiting run", st.RequeueRun(ctx, r1, ""))
	task := w.start(r1, cur.ID, at)
	missing("start twice", st.StartRun(ctx, r1, w.host, store.RunStart{}))
	missing("wait of a running run", st.SetRunWait(ctx, r1, "memory"))
	run, err := st.RunByTask(ctx, w.host, task)
	if err != nil || run.ID != r1 || run.State != store.RunRunning || run.Wait != "" || !run.Stored || !run.Cleanup || run.LimitSec != 60 || *run.StorageID != cur.ID {
		t.Fatalf("running %+v %v", run, err)
	}
	_, err = st.RunByTask(ctx, uuid.New(), task)
	missing("task of another host", err)
	w.must(st.RequeueRun(ctx, r1, "host_busy"))
	runs, err := st.ListRuns(ctx, db.ID, "", 10)
	if err != nil || len(runs) != 1 || runs[0].State != store.RunQueued || runs[0].Wait != "host_busy" || runs[0].TaskID != nil || runs[0].Stored || runs[0].Cleanup {
		t.Fatalf("requeued %+v %v", runs, err)
	}
	active, err := st.ListActiveRuns(ctx)
	if err != nil || !slices.Contains(runIDs(active), r1) {
		t.Fatalf("active %v", err)
	}
	w.start(r1, cur.ID, at)
	if stored, err := st.ListStoredRuns(ctx, db.ID); err != nil || len(stored) != 0 {
		t.Fatalf("a running run is not deleted from the storage: %v %v", stored, err)
	}
	good := store.RunFinish{Bytes: 5_000_000_000, SHA256: "aa", ManifestBytes: 9, ManifestSHA256: "bb", ServerVersion: 180001, Tables: 3,
		Rows: 5_000_000_000, Skipped: 1, OtherSchemas: []string{"x"}, OtherTotal: 1, LargeObjects: 2, LogTail: []string{"line"}}
	w.must(st.FinishRun(ctx, r1, good, at.Add(time.Second)))
	missing("finish twice", st.FinishRun(ctx, r1, good, at))
	r2, err := w.queue(db.ID, store.RunByPerson, at.Add(2*time.Second))
	w.must(err)
	w.start(r2, old.ID, at.Add(2*time.Second))
	w.must(st.FinishRun(ctx, r2, store.RunFinish{Reason: "timeout"}, at.Add(3*time.Second)))
	r3, err := w.queue(db.ID, store.RunByPerson, at.Add(4*time.Second))
	w.must(err)
	w.must(st.FinishRun(ctx, r3, store.RunFinish{Reason: "no_deploy_access"}, at.Add(4*time.Second)))
	runs, err = st.ListRuns(ctx, db.ID, "", 2)
	if err != nil || !slices.Equal(runIDs(runs), []uuid.UUID{r3, r2}) || runs[1].State != store.RunFailed || runs[1].Reason != "timeout" ||
		runs[1].RequestedBy == nil || *runs[1].RequestedBy != w.user {
		t.Fatalf("runs %+v %v", runs, err)
	}
	stored, err := st.ListStoredRuns(ctx, db.ID)
	if err != nil || !slices.Equal(runIDs(stored), []uuid.UUID{r2, r1}) {
		t.Fatalf("stored %v %v", stored, err)
	}
	if f := stored[1].RunFinish; stored[1].State != store.RunSucceeded || f.Bytes != good.Bytes || f.Rows != good.Rows || f.ServerVersion != good.ServerVersion ||
		!slices.Equal(f.OtherSchemas, good.OtherSchemas) || !slices.Equal(f.LogTail, good.LogTail) {
		t.Fatalf("finish %+v", f)
	}
	if n, err := st.CountManualRuns(ctx, db.ID, at.Add(3*time.Second)); err != nil || n != 1 {
		t.Fatalf("manual %d %v", n, err)
	}
	mine := func(list []store.DatabaseRun, err error) []uuid.UUID {
		t.Helper()
		w.must(err)
		return runIDs(slices.DeleteFunc(list, func(r store.DatabaseRun) bool { return r.DatabaseID != db.ID }))
	}
	if ids := mine(st.ListRunCleanups(ctx)); !slices.Equal(ids, []uuid.UUID{r1, r2}) {
		t.Fatalf("cleanups %v", ids)
	}
	w.must(st.RunCleaned(ctx, r1))
	w.must(st.RunCleaned(ctx, r2))
	w.must(st.RunFilesGone(ctx, r2))
	missing("files of nothing", st.RunFilesGone(ctx, uuid.New()))

	// Prune: r2 and r3 go, r1 keeps its file and loses its log. The retired
	// storage had only r2.
	r4, err := w.queue(db.ID, store.RunBySchedule, at.Add(5*time.Second))
	w.must(err)
	w.must(st.PruneDatabases(ctx, at.Add(time.Minute)))
	runs, _ = st.ListRuns(ctx, db.ID, "", 10)
	if !slices.Equal(runIDs(runs), []uuid.UUID{r4, r1}) || len(runs[1].LogTail) != 0 || runs[1].Bytes != good.Bytes {
		t.Fatalf("pruned %+v", runs)
	}
	_, err = st.BackupStorageByID(ctx, old.ID)
	missing("pruned storage", err)

	// Requests: an approval stores the settings, once.
	proposal := func(name string) []byte {
		t.Helper()
		_, hash, _ := secret.NewToken()
		w.must(st.CreateDatabaseRequest(ctx, hash, store.DatabaseRequest{
			RequestMeta: store.RequestMeta{UserID: w.user, ProjectID: w.project, Reason: "why", CreatedAt: at, ExpiresAt: at.Add(store.DatabaseRequestTTL)},
			Kind:        store.DatabaseRequestSetup, Name: name, Settings: in.DatabaseSettings}))
		return hash
	}
	first, second := proposal("asked"), proposal("asked")
	if r, _ := st.GetDatabaseRequest(ctx, first); r.StateAt(at) != store.RequestExpired {
		t.Fatal("not replaced")
	}
	req, err := st.GetDatabaseRequest(ctx, second)
	if err != nil || req.Name != "asked" || req.Settings.HostID != w.host || req.Settings.Schedule != in.Schedule || !slices.Equal(req.Settings.Schemas, in.Schemas) {
		t.Fatalf("request %+v %v", req, err)
	}
	open, err := st.ListOpenRequests(ctx, w.user, at, 60)
	if err != nil || len(open) != 1 || open[0].Type != store.RequestTypeDatabase || open[0].Subject != "asked" || open[0].ProjectID != w.project {
		t.Fatalf("open %+v %v", open, err)
	}
	_, _, err = st.ApproveDatabaseRequest(ctx, second, uuid.New(), w.database("asked", at))
	missing("approve as another person", err)
	if _, _, err := st.ApproveDatabaseRequest(ctx, second, w.user, w.database("swapped", at)); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("approve another name %v", err)
	}
	if v, created, err := st.ApproveDatabaseRequest(ctx, second, w.user, w.database("asked", at)); err != nil || !created || v.Name != "asked" {
		t.Fatalf("approve %v", err)
	}
	if _, _, err := st.ApproveDatabaseRequest(ctx, second, w.user, w.database("asked", at)); err == nil {
		t.Fatal("approved twice")
	}
	third := proposal("declined")
	w.must(st.DeclineDatabaseRequest(ctx, third, w.user, at))
	if r, _ := st.GetDatabaseRequest(ctx, third); r.State != store.RequestDeclined {
		t.Fatal("not declined")
	}

	// Removed: the waiting run goes, the row stays for its file, then goes.
	w.must(st.RemoveDatabase(ctx, w.project, "main", w.user, at))
	missing("remove twice", st.RemoveDatabase(ctx, w.project, "main", w.user, at))
	_, err = w.queue(db.ID, store.RunByPerson, at)
	missing("run of a removed database", err)
	if slices.Contains(scheduled(), db.ID) {
		t.Fatal("a removed database is still scheduled")
	}
	gone := func() bool {
		t.Helper()
		list, err := st.ListGoneDatabases(ctx)
		w.must(err)
		return slices.ContainsFunc(list, func(v store.Database) bool { return v.ID == db.ID && v.Gone })
	}
	w.must(st.PruneDatabases(ctx, at.Add(time.Minute)))
	if v, err := st.DatabaseByID(ctx, db.ID); err != nil || !v.Gone || !slices.Equal(v.Ciphertext, in.Ciphertext) || !gone() {
		t.Fatalf("removed row %+v %v", v, err)
	}
	if renewed, created, err := st.PutDatabase(ctx, w.database("main", at)); err != nil || !created || renewed.ID == db.ID {
		t.Fatalf("same name again %v", err)
	}
	w.must(st.RunFilesGone(ctx, r1))
	if gone() {
		t.Fatal("gone without a file")
	}
	w.must(st.PruneDatabases(ctx, at.Add(time.Minute)))
	_, err = st.DatabaseByID(ctx, db.ID)
	missing("pruned database", err)

	w.must(st.RetireBackupStorage(ctx, w.org, at))
	_, err = st.GetBackupStorage(ctx, w.org)
	missing("retired", err)
}

func TestParityDatabases(t *testing.T) {
	runParity(t, func(p parity) { backupScenario(newBackupWorld(p)) })
}

func TestParityRestores(t *testing.T) {
	runParity(t, func(p parity) { restoreScenario(newBackupWorld(p)) })
}

// TestParityDatabasesOfDeletedProject: the project's databases are gone, and
// a file keeps the row.
func TestParityDatabasesOfDeletedProject(t *testing.T) {
	runParity(t, func(p parity) {
		w := newBackupWorld(p)
		s := w.storage(p.at)
		w.must(p.st.SetBackupStorage(p.ctx, s))
		db, _, err := p.st.PutDatabase(p.ctx, w.database("main", p.at))
		w.must(err)
		run, err := w.queue(db.ID, store.RunBySchedule, p.at)
		w.must(err)
		w.start(run, s.ID, p.at)
		w.must(p.st.FinishRun(p.ctx, run, store.RunFinish{}, p.at))
		w.must(p.st.DeleteProject(p.ctx, w.project, p.at))
		if _, err := p.st.GetDatabase(p.ctx, w.project, "main"); !errors.Is(err, store.ErrNotFound) {
			p.t.Fatalf("get %v", err)
		}
		list, err := p.st.ListGoneDatabases(p.ctx)
		if err != nil || !slices.ContainsFunc(list, func(v store.Database) bool { return v.ID == db.ID }) {
			p.t.Fatalf("gone %v", err)
		}
	})
}

// TestDatabasesAsAPIRole runs the scenario through a deploybot_api login, so
// a missing grant fails here.
func TestDatabasesAsAPIRole(t *testing.T) {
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
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %s %v", role, err)
	}
	for _, scenario := range []func(backupWorld){backupScenario, restoreScenario} {
		w := newBackupWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
		w.st = api
		scenario(w)
	}
}
