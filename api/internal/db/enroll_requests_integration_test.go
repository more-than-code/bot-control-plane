package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

const enrollMigration = "0044_enroll_requests.sql"

// TestEnrollRequestsAsAPIRole runs every enrol request store call as
// deploybot_api, so a missing grant in 0044 fails here (api-v1 v1.70).
func TestEnrollRequestsAsAPIRole(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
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
	api, err := Open(ctx, apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q %v", role, err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "enr-api-"+tag, at)
	proj := catalogProject(t, d, ctx, owner.ID, "EnrApi", "enrapi"+tag, at)
	proj2, err := d.CreateProject(ctx, proj.OrgID, owner.ID, "EnrApi2", "enrapi2"+tag, at)
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) (store.EnrollRequest, []byte) {
		t.Helper()
		_, hash, _ := secret.NewToken()
		r, created, err := api.OpenEnrollRequest(ctx, store.EnrollRequest{
			ID: uuid.New(), Hash: hash, UserCode: enrollCode(t), Hostname: name + "-" + tag, OS: "linux", Arch: "arm64",
			AgentVersion: "0.2.22", AlwaysOn: true, RemoteAddr: "192.0.2." + tag[:2], CreatedAt: at, ExpiresAt: at.Add(15 * time.Minute),
		})
		if err != nil || !created {
			t.Fatalf("open as deploybot_api: %v", err)
		}
		return r, hash
	}
	r, hash := open("a")
	if _, _, err := api.CountEnrollRequests(ctx, r.RemoteAddr, at.Add(-time.Minute), at); err != nil {
		t.Fatalf("count as deploybot_api: %v", err)
	}
	if _, err := api.EnrollRequestByCode(ctx, r.UserCode); err != nil {
		t.Fatalf("by code as deploybot_api: %v", err)
	}
	if _, err := api.ApproveEnrollRequest(ctx, r.UserCode, store.EnrollApproval{
		OrgID: proj.OrgID, By: owner.ID, Grants: []store.TokenGrant{{ProjectID: proj.ID, Level: "metrics"}, {ProjectID: proj2.ID, Level: "deploy"}},
	}, at); err != nil {
		t.Fatalf("approve as deploybot_api: %v", err)
	}
	_, cred, _ := secret.NewToken()
	if host, _, err := api.ConsumeEnrollRequest(ctx, hash, store.EnrollInput{NodeType: "pi", OS: "linux", Arch: "arm64", AgentVersion: "0.2.22"}, uuid.New(), cred, at); err != nil || len(host.Grants) != 2 {
		t.Fatalf("consume as deploybot_api: %+v %v", host.Grants, err)
	}
	r2, _ := open("b")
	if err := api.DenyEnrollRequest(ctx, r2.UserCode, owner.ID, at); err != nil {
		t.Fatalf("deny as deploybot_api: %v", err)
	}
	if err := api.DeleteOldEnrollRequests(ctx, at.Add(time.Hour)); err != nil {
		t.Fatalf("sweep as deploybot_api: %v", err)
	}
	if _, err := api.EnrollRequestByCode(ctx, r2.UserCode); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("swept as deploybot_api: %v", err)
	}
}

// TestEnrollRequestsMigration: 0044 refuses a malformed row, its down
// script drops the table, and up again restores it.
func TestEnrollRequestsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	lockMigrations(t)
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
	t.Cleanup(func() { restoreEnrollMigration(url) })
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	at := time.Now().UTC()
	insert := func(status string, decided bool) error {
		_, hash, _ := secret.NewToken()
		var decidedAt *time.Time
		if decided {
			decidedAt = &at
		}
		_, err := d.pool.Exec(ctx, `
INSERT INTO app.enroll_requests (id, secret_hash, user_code, hostname, os, arch, agent_version, always_on, remote_addr,
    created_at, expires_at, status, decided_at)
VALUES ($1::uuid, $2, $3, 'h', 'linux', 'arm64', '1', true, '192.0.2.1', $4, $4, $5, $6)
`, uuid.NewString(), hash, enrollCode(t), at, status, decidedAt)
		return err
	}
	if err := insert("pending", false); err != nil {
		t.Fatalf("pending row: %v", err)
	}
	if err := insert("bogus", false); !checkViolation(err) {
		t.Fatalf("bad status %v", err)
	}
	if err := insert("approved", true); !checkViolation(err) {
		t.Fatalf("approved without org %v", err)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropGrantsSchema(t, ctx, conn)
	down, err := migrations.FS.ReadFile("0044_enroll_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+enrollMigration+"'") {
		t.Fatal("down script does not document the schema_migrations delete")
	}
	for _, stmt := range splitSQL(string(down)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	if err := insert("pending", false); err == nil {
		t.Fatal("table still there after down")
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+enrollMigration+`'`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if err := insert("pending", false); err != nil {
		t.Fatalf("pending row after up again: %v", err)
	}
}

// restoreEnrollMigration re-applies 0044 when a failed run left it down.
func restoreEnrollMigration(url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, err := Open(ctx, url)
	if err != nil {
		return
	}
	defer d.Close()
	if !onTestDatabase(ctx, d) {
		return
	}
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.enroll_requests') IS NOT NULL`).Scan(&exists); err != nil || exists {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+enrollMigration+`'`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}

// dropEnrollSchema runs the 0044 down script on conn (already
// deploybot_owner) and forgets 0044, so Migrate applies it again. Older
// down scripts that drop app.orgs or app.hosts call it first.
func dropEnrollSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropGrantsSchema(t, ctx, conn)
	body, err := migrations.FS.ReadFile("0044_enroll_requests.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0044 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+enrollMigration+`'`); err != nil {
		t.Fatal(err)
	}
}
