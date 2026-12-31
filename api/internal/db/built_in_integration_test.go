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
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Built-in services off for one project (api-v1 v1.152, migration 0091).
const (
	builtInMigration = "0091_built_in_switches.sql"
	builtInDown      = "0091_built_in_switches.down.sql"
)

func builtInScenario(w backupWorld) {
	t, st, at := w.t, w.st, w.at
	other := w
	other.project = w.parity.project(w.org, w.user, "bko").ID
	db, theirs, quiet := w.database("main", at), other.database("main", at), w.database("quiet", at)
	quiet.Schedule = schedule.Rule{Every: schedule.Off}
	for _, v := range []store.Database{db, theirs, quiet} {
		_, _, err := st.PutDatabase(w.ctx, v)
		w.must(err)
	}
	scheduled := func() []uuid.UUID {
		t.Helper()
		list, err := st.ListScheduledDatabases(w.ctx)
		w.must(err)
		out := []uuid.UUID{}
		for _, v := range list {
			if v.ID == db.ID || v.ID == theirs.ID || v.ID == quiet.ID {
				out = append(out, v.ID)
			}
		}
		return out
	}
	set := func(at time.Time, on map[string]bool, want ...string) store.BuiltIn {
		t.Helper()
		p, changed, err := st.SetBuiltIn(w.ctx, w.project, on, at)
		if err != nil || !slices.Equal(changed, want) {
			t.Fatalf("set %v: changed %v, %v", on, changed, err)
		}
		return p.BuiltIn
	}
	if p, err := st.GetProject(w.ctx, w.project); err != nil || !p.BuiltIn.DatabaseJobs.On() || !p.BuiltIn.FileCopy.On() || !p.BuiltIn.Web.On() {
		t.Fatalf("a new project: %+v %v", p.BuiltIn, err)
	}
	set(at, map[string]bool{store.BuiltInWeb: true})
	off := set(at, map[string]bool{store.BuiltInDatabaseJobs: false, store.BuiltInWeb: false}, store.BuiltInWeb, store.BuiltInDatabaseJobs)
	if off.DatabaseJobs.OffAt == nil || !off.DatabaseJobs.OffAt.Equal(at) || off.Web.On() || !off.FileCopy.On() {
		t.Fatalf("off: %+v", off)
	}
	// Off once more keeps the first time.
	if again := set(at.Add(time.Hour), map[string]bool{store.BuiltInDatabaseJobs: false}); !again.DatabaseJobs.OffAt.Equal(at) {
		t.Fatalf("off again: %+v", again)
	}
	if got, err := st.GetDatabase(w.ctx, w.project, "main"); err != nil || !got.JobsOff {
		t.Fatalf("jobs off %v %v", got.JobsOff, err)
	}
	if got, err := st.GetDatabase(w.ctx, other.project, "main"); err != nil || got.JobsOff {
		t.Fatalf("the other project: %v %v", got.JobsOff, err)
	}
	if ids := scheduled(); !slices.Equal(ids, []uuid.UUID{theirs.ID}) {
		t.Fatalf("scheduled while off: %v", ids)
	}
	if p, err := st.GetProject(w.ctx, other.project); err != nil || !p.BuiltIn.DatabaseJobs.On() || !p.BuiltIn.Web.On() {
		t.Fatalf("the other project: %+v %v", p.BuiltIn, err)
	}

	back := at.Add(50 * time.Hour)
	if on := set(back, map[string]bool{store.BuiltInDatabaseJobs: true}, store.BuiltInDatabaseJobs); !on.DatabaseJobs.On() || on.Web.On() {
		t.Fatalf("on: %+v", on)
	}
	got, err := st.GetDatabase(w.ctx, w.project, "main")
	w.must(err)
	if want := got.Schedule.Next(back, got.ID.String()); got.JobsOff || got.NextRunAt == nil || !got.NextRunAt.Equal(want) || got.ScheduledSince == nil || !got.ScheduledSince.Equal(back) {
		t.Fatalf("on again: next %v since %v, want %v", got.NextRunAt, got.ScheduledSince, want)
	}
	if got, err := st.GetDatabase(w.ctx, w.project, "quiet"); err != nil || got.NextRunAt != nil || got.ScheduledSince != nil {
		t.Fatalf("quiet: %v %v", got.NextRunAt, err)
	}
	if ids := scheduled(); len(ids) != 2 || slices.Contains(ids, quiet.ID) {
		t.Fatalf("scheduled: %v", ids)
	}
	if _, _, err := st.SetBuiltIn(w.ctx, uuid.New(), map[string]bool{store.BuiltInWeb: false}, at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}

	// Who turned it off: the newest allowed row that names the service.
	user := w.user
	for i, row := range []struct{ decision, name string }{
		{"allowed", store.BuiltInWeb}, {"allowed", store.BuiltInFileCopy}, {"denied", store.BuiltInWeb},
	} {
		w.must(st.InsertAudit(w.ctx, store.AuditRow{At: at.Add(time.Duration(i) * time.Second), ActorUserID: &user, ProjectID: &w.project,
			Via: "console", Action: "project.built_in", Decision: row.decision, Detail: map[string]any{row.name: false}}))
	}
	row, err := st.LastProjectAudit(w.ctx, w.project, "project.built_in", store.BuiltInWeb)
	if err != nil || !row.At.Equal(at) || row.ActorUserID == nil || *row.ActorUserID != user {
		t.Fatalf("last audit %+v %v", row, err)
	}
	if _, err := st.LastProjectAudit(w.ctx, w.project, "project.built_in", store.BuiltInDatabaseJobs); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no audit row: %v", err)
	}
}

func TestParityBuiltIn(t *testing.T) {
	runParity(t, func(p parity) { builtInScenario(newBackupWorld(p)) })
}

// TestBuiltInAsAPIRole runs the scenario through a deploybot_api login, so a
// missing grant fails here.
func TestBuiltInAsAPIRole(t *testing.T) {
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
	w := newBackupWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	w.st = api
	builtInScenario(w)
}

// TestBuiltInMigration runs 0091 down and up again: what was off is on.
func TestBuiltInMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	lockMigrations(t)
	body, err := migrations.FS.ReadFile(builtInMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 2 || !numberedSQL(builtInMigration) || numberedSQL(builtInDown) {
		t.Fatalf("0091 splits into %d statements, want 2", len(stmts))
	}
	w := newBackupWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	if _, _, err := d.SetBuiltIn(ctx, w.project, map[string]bool{store.BuiltInWeb: false}, w.at); err != nil {
		t.Fatal(err)
	}
	columns := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'projects'
AND column_name IN ('database_jobs_off_at', 'file_copy_off_at', 'web_off_at')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0091: %v", err)
		}
	})
	down, err := migrations.FS.ReadFile(builtInDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+builtInMigration+"'") {
		t.Fatalf("0091 down script: %v", err)
	}
	for _, sql := range []string{`SET ROLE deploybot_owner`, string(down), `DELETE FROM app.schema_migrations WHERE name = '` + builtInMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0091 down: %v", err)
		}
	}
	if n := columns(); n != 0 {
		t.Fatalf("%d columns after down", n)
	}
	for range 2 {
		if err := Migrate(ctx, url); err != nil {
			t.Fatal(err)
		}
	}
	if n := columns(); n != 3 {
		t.Fatalf("%d columns after up again", n)
	}
	if p, err := d.GetProject(ctx, w.project); err != nil || !p.BuiltIn.Web.On() {
		t.Fatalf("after up again: %+v %v", p.BuiltIn, err)
	}
}
