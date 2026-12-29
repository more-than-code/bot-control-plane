package db

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/feedback/feedbacktest"
	"github.com/more-than-code/product-kit/server/oauth/connect"
	"github.com/more-than-code/product-kit/server/oauth/connect/connecttest"
)

// Reports about Deploybot itself (api-v1 v1.115, migration 0071).

const reportsMigration = "0071_reports.sql"

func TestReportsMigrationText(t *testing.T) {
	if !numberedSQL(reportsMigration) || numberedSQL("0071_reports.down.sql") {
		t.Fatal("0071 numbering")
	}
	body, err := migrations.FS.ReadFile(reportsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// Three tables, three indexes, the row, the revoke and five grants.
	if stmts := splitSQL(string(body)); len(stmts) != 13 {
		t.Fatalf("0071 splits into %d statements, want 13", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0071_reports.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+reportsMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

// reportStores opens the test database as its owner and as deploybot_api.
func reportStores(t *testing.T) (ctx context.Context, owner, api *DB) {
	t.Helper()
	url, apiURL := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL"), os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if url == "" {
		t.Skip("DEPLOYBOT_TEST_DATABASE_URL is not set")
	}
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	owner, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(owner.Close)
	if !onTestDatabase(ctx, owner) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if api, err = Open(ctx, apiURL); err != nil {
		t.Fatal("api login connect failed")
	}
	t.Cleanup(api.Close)
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %s %v", role, err)
	}
	return ctx, owner, api
}

// TestReportsAsAPIRole runs the kit's contracts of both stores, and what
// Deploybot adds, with the grants the API has.
func TestReportsAsAPIRole(t *testing.T) {
	ctx, owner, api := reportStores(t)
	h := feedbacktest.Harness[pgx.Tx]{
		New: func(t *testing.T) feedback.Store[pgx.Tx] {
			if _, err := owner.pool.Exec(ctx, `DELETE FROM app.reports`); err != nil {
				t.Fatal(err)
			}
			return api.FeedbackReports()
		},
		UserID: func(t *testing.T) string {
			return parity{t: t, st: api, ctx: ctx, at: time.Now().UTC(), tag: newTag()}.user("reporter").ID.String()
		},
	}
	t.Run("feedback", func(t *testing.T) { feedbacktest.Run(t, h) })
	t.Run("follow-ups", func(t *testing.T) { feedbacktest.RunFollowUps(t, h) })
	t.Run("connection", func(t *testing.T) {
		connecttest.Run(t, func(t *testing.T) connect.Store {
			if _, err := owner.pool.Exec(ctx, `UPDATE app.feedback_connection SET state_hash = NULL, attempt_client_id = NULL, sealed_verifier = NULL,
  attempt_expires_at = NULL, id = NULL, client_id = NULL, sealed_token = NULL, fields = NULL, connected_at = NULL, ended = false`); err != nil {
				t.Fatal(err)
			}
			return api.FeedbackConnection()
		})
	})
	t.Run("reads", func(t *testing.T) {
		reportReads(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
	})
	t.Run("a deleted account takes its reports along", func(t *testing.T) {
		var rule string
		if err := owner.pool.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint WHERE conname = 'reports_user_fk'`).Scan(&rule); err != nil || rule != "c" {
			t.Fatalf("on delete %q %v", rule, err)
		}
	})
}

func TestParityReports(t *testing.T) { runParity(t, reportReads) }

func (p parity) report(user uuid.UUID, id, code string, at time.Time) {
	p.t.Helper()
	row := feedback.Row{
		UserID: user.String(), Source: "deploybot-web", Reference: code, ItemID: "DEF-" + id, CreatedAt: at,
		Report: feedback.Report{ID: id, Draft: feedback.Draft{Kind: feedback.KindDefect, Title: "T " + id, Details: "D"}, Client: feedback.ClientWeb, Route: "/hosts/{id}", AppVersion: "v1"},
	}
	var err error
	switch st := p.st.(type) {
	case *DB:
		err = saveReport(p.ctx, st.FeedbackReports(), row)
	case *memstore.Mem:
		err = saveReport(p.ctx, st.FeedbackReports(), row)
	}
	if err != nil {
		p.t.Fatal(err)
	}
}

func saveReport[Tx any](ctx context.Context, st feedback.Store[Tx], row feedback.Row) error {
	return st.Locked(ctx, row.UserID, func(ctx context.Context, tx Tx) error {
		_, err := st.Save(ctx, tx, row)
		return err
	})
}

func (p parity) addition(user uuid.UUID, reportID, note string, at time.Time) (id string) {
	p.t.Helper()
	id = uuid.NewString()
	row := feedback.AdditionRow{UserID: user.String(), Addition: feedback.Addition{ID: id, ReportID: reportID, Note: note}, CreatedAt: at}
	var err error
	switch st := p.st.(type) {
	case *DB:
		err = saveAddition(p.ctx, st.FeedbackReports(), row)
	case *memstore.Mem:
		err = saveAddition(p.ctx, st.FeedbackReports(), row)
	}
	if err != nil {
		p.t.Fatal(err)
	}
	return id
}

func saveAddition[Tx any](ctx context.Context, st feedback.FollowUpStore[Tx], row feedback.AdditionRow) error {
	return st.Locked(ctx, row.UserID, func(ctx context.Context, tx Tx) error { return st.SaveAddition(ctx, tx, row) })
}

func eraseReport[Tx any](ctx context.Context, st feedback.FollowUpStore[Tx], userID, id string) error {
	return st.Locked(ctx, userID, func(ctx context.Context, tx Tx) error { return st.Erase(ctx, tx, userID, id) })
}

func reportReads(p parity) {
	mine, theirs := p.user("mine"), p.user("theirs")
	code := strings.ToUpper(p.tag[:4] + "-" + p.tag[4:])
	var ids []string // newest first
	for i := range 5 {
		id := uuid.NewString()
		p.report(mine.ID, id, "", p.at.Add(-time.Duration(i)*time.Minute))
		ids = append(ids, id)
	}
	shared := uuid.NewString()
	p.report(theirs.ID, shared, code, p.at)
	p.report(mine.ID, shared, code, p.at.Add(-time.Hour)) // the same id from two people
	p.addition(mine.ID, ids[1], "first", p.at.Add(time.Minute))
	p.addition(mine.ID, shared, "", p.at.Add(2*time.Minute)) // pictures only, on the second page
	p.addition(mine.ID, ids[1], "second", p.at.Add(3*time.Minute))
	p.addition(mine.ID, ids[2], "deleted below", p.at.Add(4*time.Minute))
	p.addition(theirs.ID, shared, "not mine", p.at.Add(5*time.Minute))

	got, err := p.st.GetReport(p.ctx, mine.ID, ids[1])
	if err != nil || got.ID != ids[1] || got.Title != "T "+ids[1] || got.Route != "/hosts/{id}" || got.AppVersion != "v1" ||
		got.Source != "deploybot-web" || got.ItemID != "DEF-"+ids[1] || !got.CreatedAt.Equal(p.at.Add(-time.Minute)) || got.Deleted {
		p.t.Fatalf("%+v %v", got, err)
	}
	if _, err := p.st.GetReport(p.ctx, theirs.ID, ids[1]); !errors.Is(err, store.ErrNotFound) {
		p.t.Fatalf("another person's report: %v", err)
	}
	switch st := p.st.(type) {
	case *DB:
		err = eraseReport(p.ctx, st.FeedbackReports(), mine.ID.String(), ids[2])
	case *memstore.Mem:
		err = eraseReport(p.ctx, st.FeedbackReports(), mine.ID.String(), ids[2])
	}
	if err != nil {
		p.t.Fatal(err)
	}
	if got, err := p.st.GetReport(p.ctx, mine.ID, ids[2]); err != nil || !got.Deleted || got.Title != "" || got.Details != "" || got.Route != "" {
		p.t.Fatalf("erased %+v %v", got, err)
	}
	var seen []string
	added := map[string][]store.ReportAddition{}
	var cursor *store.Cursor
	for range 4 {
		page, next, err := p.st.ListReports(p.ctx, mine.ID, 2, cursor)
		if err != nil {
			p.t.Fatal(err)
		}
		for _, r := range page {
			seen = append(seen, r.ID)
			for _, a := range r.Additions {
				added[r.ID] = append(added[r.ID], store.ReportAddition{Note: a.Note, CreatedAt: a.CreatedAt.UTC()})
			}
		}
		if cursor = next; next == nil {
			break
		}
	}
	if want := []string{ids[0], ids[1], ids[3], ids[4], shared}; strings.Join(seen, " ") != strings.Join(want, " ") {
		p.t.Fatalf("listed %v, want %v", seen, want)
	}
	if want := map[string][]store.ReportAddition{
		ids[1]: {{Note: "first", CreatedAt: p.at.Add(time.Minute)}, {Note: "second", CreatedAt: p.at.Add(3 * time.Minute)}},
		shared: {{CreatedAt: p.at.Add(2 * time.Minute)}},
	}; !reflect.DeepEqual(added, want) {
		p.t.Fatalf("additions %v, want %v", added, want)
	}
	found, err := p.st.ReportsByCode(p.ctx, code)
	if err != nil || len(found) != 2 || found[0].UserEmail != theirs.Email || found[1].UserEmail != mine.Email || found[0].UserName != theirs.Name || found[0].UserID != theirs.ID {
		p.t.Fatalf("by code %+v %v", found, err)
	}
	for _, none := range []string{"", "ZZZZ-ZZZZ"} {
		if found, err := p.st.ReportsByCode(p.ctx, none); err != nil || len(found) != 0 {
			p.t.Fatalf("code %q: %v %v", none, found, err)
		}
	}
}

// TestReportsMigration runs 0071 up, down, and up again on a test database.
func TestReportsMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0071: %v", err)
		}
	})
	applied := func(want bool) {
		t.Helper()
		var tables int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
WHERE table_schema = 'app' AND table_name IN ('reports', 'report_additions', 'feedback_connection')`).Scan(&tables); err != nil || (tables == 3) != want || (tables == 0) == want {
			t.Fatalf("0071 applied %v: %d tables, %v", want, tables, err)
		}
		if !want {
			return
		}
		assertTablePrivs(t, d, ctx, "reports", true, true, false, false, []string{"app_version", "deleted_at", "details", "route", "title"})
		assertTablePrivs(t, d, ctx, "report_additions", true, true, false, false, []string{"note"})
		assertTablePrivs(t, d, ctx, "feedback_connection", true, false, false, false, []string{"attempt_client_id", "attempt_expires_at", "client_id",
			"connected_at", "ended", "fields", "id", "sealed_token", "sealed_verifier", "state_hash"})
		var rows int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.feedback_connection`).Scan(&rows); err != nil || rows != 1 {
			t.Fatalf("%d connection rows, %v", rows, err)
		}
	}
	applied(true)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropPicturesSchema(t, ctx, conn) // 0084 references the tables of 0071
	body, err := migrations.FS.ReadFile("0071_reports.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0071 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+reportsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	applied(false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(true)
}
