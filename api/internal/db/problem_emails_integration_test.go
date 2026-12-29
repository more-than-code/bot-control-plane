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
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Emails about host problems (api-v1 v1.95, migration 0058).

const problemEmailsMigration = "0058_problem_emails.sql"

func TestProblemEmailsMigrationText(t *testing.T) {
	if !numberedSQL(problemEmailsMigration) || numberedSQL("0058_problem_emails.down.sql") {
		t.Fatal("0058 numbering")
	}
	body, err := migrations.FS.ReadFile(problemEmailsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The column, the table, the revoke and the grant.
	if stmts := splitSQL(string(body)); len(stmts) != 4 {
		t.Fatalf("0058 splits into %d statements, want 4", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0058_problem_emails.down.sql")
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+problemEmailsMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

// TestProblemEmailsMigration runs 0058 up, down, and up again on a test database.
func TestProblemEmailsMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	schema := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT (to_regclass('app.problem_emails') IS NOT NULL)::int
     + (SELECT count(*)::int FROM information_schema.columns
        WHERE table_schema = 'app' AND table_name = 'users' AND column_name = 'problem_emails')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	restore := func(ctx context.Context) error {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = $1`, problemEmailsMigration); err != nil {
			return err
		}
		return Migrate(ctx, url)
	}
	assertUp := func() {
		t.Helper()
		if schema() != 2 {
			t.Fatal("0058 not applied")
		}
		assertTablePrivs(t, d, ctx, "problem_emails", true, true, true, true,
			[]string{"kind", "problem_id", "sent_at", "subject", "tried_at", "tries", "user_id"})
	}
	assertUp()
	u, err := testuser.Google(ctx, d, testuser.Person{Subject: uuid.NewString(), Email: uuid.NewString() + "@example.com", Name: "x", At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetProblemEmails(ctx, u.ID, false); err != nil {
		t.Fatal(err)
	}

	down, err := migrations.FS.ReadFile("0058_problem_emails.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	t.Cleanup(func() {
		if restored {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := restore(ctx); err != nil {
			t.Error(err)
		}
	})
	if _, err := d.pool.Exec(ctx, "SET ROLE deploybot_owner;\n"+string(down)+"\nRESET ROLE;"); err != nil {
		t.Fatalf("down: %v", err)
	}
	if schema() != 0 {
		t.Fatal("down left something behind")
	}
	if err := restore(ctx); err != nil {
		t.Fatalf("up again: %v", err)
	}
	restored = true
	assertUp()
	if on, err := d.ProblemEmailsOn(ctx, u.ID); err != nil || !on {
		t.Fatalf("on by default after up again: %v %v", on, err)
	}
}

func TestParityProblemEmails(t *testing.T) {
	runParity(t, checkProblemEmails)
}

// checkProblemEmails covers every method of ProblemEmailStore.
func checkProblemEmails(p parity) {
	t := p.t
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, admin, member, off, gone := p.user("eo"), p.user("ea"), p.user("em"), p.user("ef"), p.user("eg")
	unproven := p.signUp(p.st.Accounts(store.AccountHooks{Now: func() time.Time { return p.at }}), "eu", false)
	org, err := p.st.CreateOrg(p.ctx, owner.ID, "Mail", "mail-"+p.tag, "", p.at)
	must(err)
	other, err := p.st.CreateOrg(p.ctx, owner.ID, "Mail2", "mail2-"+p.tag, "", p.at)
	must(err)
	for id, role := range map[uuid.UUID]string{admin.ID: "admin", member.ID: "member", off.ID: "admin", gone.ID: "admin", unproven: "admin"} {
		_, _, err := p.st.AddOrgMember(p.ctx, org.ID, id, role, owner.ID, p.at)
		must(err)
	}
	// No code path disables a user yet, so only the database can hold one.
	if d, ok := p.st.(*DB); ok {
		_, err := d.pool.Exec(p.ctx, `UPDATE app.users SET disabled_at = now() WHERE id = $1`, gone.ID.String())
		must(err)
	} else {
		must(p.st.SetProblemEmails(p.ctx, gone.ID, false))
	}

	if on, err := p.st.ProblemEmailsOn(p.ctx, off.ID); err != nil || !on {
		t.Fatalf("default %v %v", on, err)
	}
	must(p.st.SetProblemEmails(p.ctx, off.ID, false))
	if on, err := p.st.ProblemEmailsOn(p.ctx, off.ID); err != nil || on {
		t.Fatalf("switched off %v %v", on, err)
	}
	if err := p.st.SetProblemEmails(p.ctx, uuid.New(), false); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown user %v", err)
	}
	if _, err := p.st.ProblemEmailsOn(p.ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown user %v", err)
	}

	got, err := p.st.ListProblemRecipients(p.ctx, []uuid.UUID{org.ID})
	must(err)
	want := []store.ProblemRecipient{{OrgID: org.ID, UserID: owner.ID, Email: owner.Email}, {OrgID: org.ID, UserID: admin.ID, Email: admin.Email}}
	slices.SortFunc(want, func(a, b store.ProblemRecipient) int { return strings.Compare(a.UserID.String(), b.UserID.String()) })
	if !slices.Equal(got, want) {
		t.Fatalf("recipients %+v, want %+v", got, want)
	}
	if got, err = p.st.ListProblemRecipients(p.ctx, []uuid.UUID{org.ID, other.ID}); err != nil || len(got) != 3 {
		t.Fatalf("two orgs %+v %v", got, err)
	}
	// 0051 down deletes unproven sign-ups, and a real one is in no org.
	_, err = p.st.RemoveOrgMember(p.ctx, org.ID, unproven, time.Now())
	must(err)
	if got, err = p.st.ListProblemRecipients(p.ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no org %+v %v", got, err)
	}

	first, sent := uuid.New(), p.at.Add(time.Second)
	rows := []store.ProblemEmail{
		{UserID: owner.ID, Kind: "host_offline", Subject: "host:a", ProblemID: first, Tries: 1, TriedAt: p.at},
		{UserID: owner.ID, Kind: "host_resource", Subject: "host:a:mem", ProblemID: first, Tries: 1, TriedAt: p.at.Add(-48 * time.Hour), SentAt: &sent},
	}
	must(p.st.RecordProblemEmails(p.ctx, rows))
	rows[0].Tries, rows[0].ProblemID, rows[0].SentAt = 2, uuid.New(), &sent
	must(p.st.RecordProblemEmails(p.ctx, rows[:1]))
	list, err := p.st.ListProblemEmails(p.ctx, []uuid.UUID{owner.ID, admin.ID})
	must(err)
	if len(list) != 2 {
		t.Fatalf("rows %+v", list)
	}
	for i, e := range list {
		w := rows[i]
		if e.UserID != w.UserID || e.Kind != w.Kind || e.Subject != w.Subject || e.ProblemID != w.ProblemID || e.Tries != w.Tries ||
			!e.TriedAt.Equal(w.TriedAt) || e.SentAt == nil || !e.SentAt.Equal(sent) {
			t.Fatalf("row %d %+v, want %+v", i, e, w)
		}
	}
	must(p.st.PruneProblemEmails(p.ctx, p.at.Add(-24*time.Hour)))
	if list, err = p.st.ListProblemEmails(p.ctx, []uuid.UUID{owner.ID}); err != nil || len(list) != 1 || list[0].Kind != "host_offline" {
		t.Fatalf("after the prune %+v %v", list, err)
	}
}

// TestProblemEmailsAsAPIRole runs the same store code as deploybot_api: the
// test login owns the tables, so it would not notice a missing grant.
func TestProblemEmailsAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	openCopyTestDB(t, ctx)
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
	checkProblemEmails(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}
