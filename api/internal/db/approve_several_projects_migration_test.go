package db

import (
	"context"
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

// Several projects in one approval (api-v1 v1.146, migration 0088).

const (
	grantsMigration = "0088_approve_several_projects.sql"
	grantsDown      = "0088_approve_several_projects.down.sql"
)

// dropGrantsSchema runs the 0088 down script on conn (already
// deploybot_owner) and forgets 0088, so Migrate applies it again. Tests that
// take down 0044 or 0064, whose tables 0088 changes, call it first.
func dropGrantsSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile(grantsDown)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{string(body), `DELETE FROM app.schema_migrations WHERE name = '` + grantsMigration + `'`} {
		if _, err := conn.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatalf("0088 down: %v", err)
		}
	}
}

// TestGrantsMigration runs 0088 down and up again: a request with one
// project keeps it both ways, one with several is left with none, and a row
// written before 0088 reads its one project from the older columns.
func TestGrantsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	lockMigrations(t)
	body, err := migrations.FS.ReadFile(grantsMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 3 || !numberedSQL(grantsMigration) || numberedSQL(grantsDown) {
		t.Fatalf("0088 splits into %d statements, want 3", len(stmts))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "gr-"+tag, at)
	one := catalogProject(t, d, ctx, owner.ID, "Gr1", "gr1"+tag, at)
	two, err := d.CreateProject(ctx, one.OrgID, owner.ID, "Gr2", "gr2"+tag, at)
	if err != nil {
		t.Fatal(err)
	}
	single := []store.TokenGrant{{ProjectID: one.ID, Level: "deploy"}}
	several := append(slices.Clone(single), store.TokenGrant{ProjectID: two.ID, Level: "metrics"})
	p := parity{t: t, st: d, ctx: ctx, at: at, tag: tag}
	approved := func(grants []store.TokenGrant) string {
		t.Helper()
		r, _ := p.openEnroll("192.0.2.88", "gr", at)
		if _, err := d.ApproveEnrollRequest(ctx, r.UserCode, store.EnrollApproval{OrgID: one.OrgID, By: owner.ID, Grants: grants}, at); err != nil {
			t.Fatal(err)
		}
		return r.UserCode
	}
	want := func(code string, grants []store.TokenGrant) {
		t.Helper()
		if r, err := d.EnrollRequestByCode(ctx, code); err != nil || !slices.Equal(r.Grants, grants) {
			t.Fatalf("grants %+v %v, want %+v", r.Grants, err, grants)
		}
	}
	codeOne, codeSeveral := approved(single), approved(several)
	want(codeOne, single)
	want(codeSeveral, several)
	waiting, _ := p.openEnroll("192.0.2.88", "gr", at)
	_, hash, _ := secret.NewToken()
	if _, err := d.CreateHostApproval(ctx, hash, approvalRow(owner.ID, one.OrgID, single, at, waiting)); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"enroll_requests", "host_approval_requests"} {
		if _, err := d.pool.Exec(ctx, `UPDATE app.`+table+` SET grants = '{}'`); !checkViolation(err) {
			t.Fatalf("%s grants not an array: %v", table, err)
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
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0088: %v", err)
		}
	})
	dropGrantsSchema(t, ctx, conn)
	var left int
	if err := conn.QueryRow(ctx, `
SELECT count(*) FROM information_schema.columns
WHERE table_schema = 'app' AND table_name IN ('enroll_requests', 'host_approval_requests') AND column_name = 'grants'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d columns left after down: %v", left, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	want(codeOne, single)
	want(codeSeveral, nil)
	if r, err := d.GetHostApproval(ctx, hash); err != nil || !slices.Equal(r.Grants, single) {
		t.Fatalf("host approval from before 0088 %+v %v", r.Grants, err)
	}
	assertTablePrivs(t, d, ctx, "host_approval_requests", true, true, false, true, hostApprovalUpdateCols)
}
