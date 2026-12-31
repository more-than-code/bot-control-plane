package db

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// The age limit of logs (api-v1 v1.153, migration 0092).
const (
	logLimitMigration = "0092_log_limits.sql"
	logLimitDown      = "0092_log_limits.down.sql"
)

// dropLogLimits runs the 0092 down script on conn (already deploybot_owner) and
// forgets 0092, so Migrate applies it again. Tests that take down an older
// migration whose table or check 0092 changed call it first.
func dropLogLimits(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	var applied bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app.schema_migrations WHERE name = $1)`, logLimitMigration).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if !applied {
		return
	}
	down, err := migrations.FS.ReadFile(logLimitDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+logLimitMigration+"'") {
		t.Fatalf("0092 down script: %v", err)
	}
	for _, sql := range []string{string(down), `DELETE FROM app.schema_migrations WHERE name = '` + logLimitMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0092 down: %v", err)
		}
	}
}

func logLimitScenario(w backupWorld) {
	t, st, at := w.t, w.st, w.at
	_, _, err := st.PutHostAccess(w.ctx, w.host, w.project, "deploy", w.user, at)
	w.must(err)
	other := w.parity.project(w.org, w.user, "bko")
	_, _, err = st.PutHostAccess(w.ctx, w.host, other.ID, "metrics", w.user, at)
	w.must(err)
	project, err := st.GetProject(w.ctx, w.project)
	if err != nil || project.LogLimit != nil {
		t.Fatalf("a new project: %+v %v", project.LogLimit, err)
	}

	limit := store.LogLimit{Days: 30, Hour: 3, TZ: "Pacific/Auckland"}
	now, before, err := st.SetLogLimit(w.ctx, w.project, &limit)
	if err != nil || before != nil || now.LogLimit == nil || *now.LogLimit != limit || now.ID != w.project {
		t.Fatalf("set: %+v %+v %v", now.LogLimit, before, err)
	}
	for _, id := range []uuid.UUID{other.ID} {
		_, _, err = st.SetLogLimit(w.ctx, id, &store.LogLimit{Days: 7, TZ: "UTC"})
		w.must(err)
	}
	if _, _, err := st.SetLogLimit(w.ctx, uuid.New(), &limit); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no project: %v", err)
	}
	// Only deploy access counts.
	if rows, err := st.ListHostLogLimits(w.ctx, w.host); err != nil || len(rows) != 1 || rows[0] != (store.HostLogLimit{ProjectID: w.project, Slug: project.Slug, LogLimit: limit}) {
		t.Fatalf("host limits %+v %v", rows, err)
	}

	check := func(slug string, at time.Time, days int, reason string) (bool, error) {
		t.Helper()
		entry := ""
		if reason != "" {
			entry = "web"
		}
		id, saved, err := st.SaveLogCheck(w.ctx, w.host, slug, store.LogCheck{Days: days, At: &at, Entry: entry, Reason: reason})
		if err == nil && (slug == "") != (id == nil) || slug != "" && err == nil && *id != w.project {
			t.Fatalf("check of %q names %v", slug, id)
		}
		return saved, err
	}
	kept := func() store.HostLogChecks {
		t.Helper()
		rows, err := st.ListLogChecks(w.ctx, w.project)
		if err != nil || len(rows) != 1 || rows[0].HostID != w.host {
			t.Fatalf("checks %+v %v", rows, err)
		}
		return rows[0]
	}
	if got := kept(); got.Apps.At != nil || got.Web.At != nil {
		t.Fatalf("before any: %+v", got)
	}
	for _, slug := range []string{other.Slug, "nobody", ""} { // too little access, no project, no web server yet
		if _, err := check(slug, at, 30, ""); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%q: %v", slug, err)
		}
	}
	_, err = st.SetHostEdgeEnabled(w.ctx, w.host, true, at)
	w.must(err)

	day := 24 * time.Hour
	for i, c := range []struct {
		slug   string
		after  time.Duration
		days   int
		reason string
		saved  bool
		since  time.Duration // -1 for none
	}{
		{project.Slug, 0, 30, "", true, 0},
		{project.Slug, 0, 30, "", false, 0},       // the same once more
		{project.Slug, day, 30, "", true, 0},      // holds since the first
		{project.Slug, 2 * day, 20, "", true, -2}, // a shorter one from now
		{project.Slug, 3 * day, 30, "", true, -2}, // a longer one held already
		{project.Slug, day, 30, "busy", false, -2},
		{project.Slug, 4 * day, 30, "busy", true, -1},
		{project.Slug, 5 * day, 30, "", true, 5 * day},
		{project.Slug, 9 * day, 30, "", true, 9 * day}, // nobody looked for four days
		{"", day, 20, "", true, day},
		{"", 2 * day, 20, "failed", true, -1},
	} {
		saved, err := check(c.slug, at.Add(c.after), c.days, c.reason)
		if err != nil || saved != c.saved {
			t.Fatalf("%d: saved %v, %v", i, saved, err)
		}
		got := kept().Apps
		if c.slug == "" {
			got = kept().Web
		}
		want := c.since
		if want == -2 {
			want = 2 * day
		}
		if (got.Since == nil) != (want == -1) || got.Since != nil && !got.Since.Equal(at.Add(want)) {
			t.Fatalf("%d: since %v", i, got.Since)
		}
		if c.saved && (!got.At.Equal(at.Add(c.after)) || got.Days != c.days || got.Reason != c.reason || (got.Entry == "web") != (c.reason != "")) {
			t.Fatalf("%d: %+v", i, got)
		}
	}

	// The lines saved with deploys: past the server's 30 days, past the
	// project's own limit, and by the age of the oldest line.
	entry, err := st.CreateCatalogEntry(w.ctx, w.project, store.CatalogWrite{Name: "web", Kind: "image", ImageRaw: json.RawMessage(`{"kind":"service","image":"nginx"}`),
		SpecHash: strings.Repeat("a", 64), CommandDisplay: "nginx", Actor: w.user, At: at})
	w.must(err)
	row := func(outcome string, at time.Time, since *time.Time) uuid.UUID {
		t.Helper()
		saved, inserted, err := st.RecordAutoAction(w.ctx, store.AutoAction{ID: uuid.New(), EntryID: entry.ID, HostID: w.host, Outcome: outcome, At: at,
			LogTail: []string{"visitor 203.0.113.9"}, LogTailSince: since})
		if err != nil || !inserted || saved.Outcome != outcome {
			t.Fatalf("%s: %+v %v", outcome, saved, err)
		}
		return saved.ID
	}
	oldLine := at.Add(-31 * day)
	rows := []struct {
		id         uuid.UUID
		at30, at10 bool // the lines are still there
	}{
		{row("auto_log_limit", at.Add(-31*day), nil), false, false},
		{row("auto_log_limit_failed", at.Add(-29*day), nil), true, false},
		{row("auto_restarted", at.Add(-9*day), nil), true, true},
		{row("auto_restarted", at.Add(-day), &oldLine), false, false},
	}
	has := func(id uuid.UUID) bool {
		t.Helper()
		d, err := st.GetImageDeploy(w.ctx, entry.ID, w.host, id)
		w.must(err) // the row stays
		return len(d.LogTail) > 0
	}
	forget := func(days int) {
		t.Helper()
		_, err := st.ForgetLogTails(w.ctx, at, days)
		w.must(err)
	}
	forget(365)
	for i, r := range rows {
		if has(r.id) != r.at30 {
			t.Fatalf("row %d after the project's 30 days: %v", i, has(r.id))
		}
	}
	_, before, err = st.SetLogLimit(w.ctx, w.project, nil)
	if err != nil || before == nil || *before != limit {
		t.Fatalf("off: %+v %v", before, err)
	}
	if got := kept(); got.Apps.At != nil || got.Web.At == nil {
		t.Fatalf("checks after off: %+v", got)
	}
	if _, err := check(project.Slug, at.Add(20*day), 30, ""); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a check without a limit: %v", err)
	}
	forget(30)
	if !has(rows[1].id) {
		t.Fatal("29 days old, and gone after 30")
	}
	forget(10)
	for i, r := range rows {
		if has(r.id) != r.at10 {
			t.Fatalf("row %d after 10 days: %v", i, has(r.id))
		}
	}
}

func TestParityLogLimits(t *testing.T) {
	runParity(t, func(p parity) { logLimitScenario(newBackupWorld(p)) })
}

// TestLogLimitsAsAPIRole runs the scenario through a deploybot_api login, so a
// missing grant fails here.
func TestLogLimitsAsAPIRole(t *testing.T) {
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
	logLimitScenario(w)
}

// TestLogLimitsMigration runs 0092 down and up again: the limits are gone, the
// history of deploys stays without the rows of the limit.
func TestLogLimitsMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	lockMigrations(t)
	body, err := migrations.FS.ReadFile(logLimitMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if !numberedSQL(logLimitMigration) || numberedSQL(logLimitDown) {
		t.Fatal("numbering")
	}
	w := newBackupWorld(parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Second), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
	logLimitScenario(w)
	limit := store.LogLimit{Days: 30, Hour: 3, TZ: "UTC"}
	_, _, err = d.SetLogLimit(ctx, w.project, &limit)
	w.must(err)
	_, err = d.OpenProblem(ctx, store.ProblemOpen{Kind: store.ProblemLogLimit, Subject: w.host.String() + ":web", OrgID: w.org, HostID: &w.host, Level: store.ProblemHeadsUp, Title: "t"}, w.at)
	w.must(err)
	for _, bad := range []string{
		`UPDATE app.projects SET log_days = 6 WHERE id = $1::uuid`, `UPDATE app.projects SET log_hour = 24 WHERE id = $1::uuid`,
		`UPDATE app.projects SET log_tz = NULL WHERE id = $1::uuid`, `UPDATE app.projects SET log_tz = '' WHERE id = $1::uuid`,
	} {
		if _, err := d.pool.Exec(ctx, bad, w.project.String()); err == nil {
			t.Fatal("accepted: " + bad)
		}
	}
	columns := func() (n int) {
		t.Helper()
		w.must(d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app'
AND (table_name = 'projects' AND column_name IN ('log_days', 'log_hour', 'log_tz')
  OR table_name IN ('host_access', 'host_edges') AND column_name LIKE 'log\_limit\_%' OR column_name = 'log_tail_since')`).Scan(&n))
		return n
	}
	if n := columns(); n != 14 {
		t.Fatalf("%d columns", n)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0092: %v", err)
		}
	})
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropLogLimits(t, ctx, conn)
	if n := columns(); n != 0 {
		t.Fatalf("%d columns after down", n)
	}
	for range 2 {
		w.must(Migrate(ctx, url))
	}
	if n := columns(); n != 14 {
		t.Fatalf("%d columns after up again", n)
	}
	if p, err := d.GetProject(ctx, w.project); err != nil || p.LogLimit != nil {
		t.Fatalf("after down: %+v %v", p.LogLimit, err)
	}
	var limits, all int
	w.must(d.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome LIKE 'auto_log_limit%'), count(*) FROM app.image_deploys x
JOIN app.catalog_entries e ON e.id = x.entry_id WHERE e.project_id = $1::uuid`, w.project.String()).Scan(&limits, &all))
	if limits != 0 || all != 2 {
		t.Fatalf("after down %d rows of the limit, %d rows", limits, all)
	}
	assertNewestProblemsSchema(t, ctx, d)
	logLimitScenario(newBackupWorld(parity{t: t, st: d, ctx: ctx, at: w.at, tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}))
}
