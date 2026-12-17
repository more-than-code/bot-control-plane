package db

import (
	"bytes"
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

// api-v1 v1.66: a delegated clone is a catalog write plan with action
// "clone" (migration 0043), committed against the source's spec_hash, and
// its private keys are stored as copies (EnvKeyCreate.Copied).

const cloneMigration = "0043_catalog_clone_confirmations.sql"

// forgetCatalogWriteMigrations forgets 0013 and the migrations that changed
// its table since (0043, 0050), so a re-created table is migrated whole again.
const forgetCatalogWriteMigrations = `DELETE FROM app.schema_migrations WHERE name IN ('0013_catalog_write_confirmations.sql', '` + cloneMigration + `', '` + removeContainersMigration + `')`

// cloneCommitChecks runs the clone commit cases on st. ownerSt creates the
// source entry (the API role cannot create users, but can write entries).
func cloneCommitChecks(t *testing.T, ctx context.Context, st store.Store, owner, projectID uuid.UUID, at time.Time) {
	t.Helper()
	src := dbImageWrite(t, "web", `{"kind":"service","image":"nginx"}`, owner, at)
	src.Private = &store.PrivateEnv{Keys: []string{"SIGNING", "TOKEN"}, Add: []store.EnvKeyCreate{
		{Key: "SIGNING", Secret: true, Generated: true, Nonce: bytes.Repeat([]byte{1}, 12), Ciphertext: []byte("sealed-source-value"), KeyVersion: 1},
		{Key: "TOKEN", Secret: true, Nonce: bytes.Repeat([]byte{1}, 12), Ciphertext: []byte("sealed-empty-value"), KeyVersion: 1},
	}}
	source, err := st.CreateCatalogEntry(ctx, projectID, src)
	if err != nil {
		t.Fatal(err)
	}
	put := func(name, base, body, key string) []byte {
		t.Helper()
		_, hash, err := secret.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		if err := st.PutCatalogWriteConfirmation(ctx, hash, store.CatalogWriteConfirmation{
			UserID: owner, ProjectID: projectID, Action: "clone", EntryName: name, BaseSpecHash: base,
			Body: []byte(body), RequestHash: bytes.Repeat([]byte{2}, 32), IdempotencyKey: key,
			CreatedAt: at, ExpiresAt: at.Add(5 * time.Minute),
		}); err != nil {
			t.Fatalf("put clone plan: %v", err)
		}
		return hash
	}
	body := `{"source":"web"}`
	clone := dbImageWrite(t, "web-2", `{"kind":"service","image":"nginx"}`, owner, at)
	clone.PlanBody = []byte(body)
	clone.Private = &store.PrivateEnv{Keys: []string{"SIGNING", "TOKEN"}, Add: []store.EnvKeyCreate{
		{Key: "SIGNING", Secret: true, Generated: true, Copied: true, Nonce: bytes.Repeat([]byte{3}, 12), Ciphertext: []byte("sealed-copy-value-1"), KeyVersion: 1},
		{Key: "TOKEN", Secret: true, NeedsValue: true, Copied: true, Nonce: bytes.Repeat([]byte{3}, 12), Ciphertext: []byte("sealed-empty-copy-value"), KeyVersion: 1},
	}}

	stale := put("web-2", strings.Repeat("0", 64), body, "clone-stale")
	if _, _, err := st.CommitCatalogWrite(ctx, stale, owner, at, clone); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale source %v", err)
	}
	if row, err := st.GetCatalogWriteConfirmation(ctx, stale); err != nil || row.UsedAt != nil || row.Action != "clone" || row.BaseSpecHash != strings.Repeat("0", 64) {
		t.Fatalf("stale plan %+v %v", row, err)
	}
	missing := put("web-2", source.SpecHash, `{"source":"nope"}`, "clone-missing")
	gone := clone
	gone.PlanBody = []byte(`{"source":"nope"}`)
	if _, _, err := st.CommitCatalogWrite(ctx, missing, owner, at, gone); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("missing source %v", err)
	}
	good := put("web-2", source.SpecHash, body, "clone-good")
	if _, _, err := st.CommitCatalogWrite(ctx, good, owner, at, gone); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("body mismatch %v", err)
	}
	_, entry, err := st.CommitCatalogWrite(ctx, good, owner, at, clone)
	if err != nil || entry.Name != "web-2" || entry.Kind != "image" {
		t.Fatalf("clone commit %+v %v", entry, err)
	}
	if row, err := st.GetCatalogWriteConfirmation(ctx, good); err != nil || row.UsedAt == nil {
		t.Fatalf("applied clone left the plan unmarked %+v %v", row, err)
	}
	if _, _, err := st.CommitCatalogWrite(ctx, good, owner, at, clone); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second commit %v", err)
	}
	mats, err := st.ListEnvMaterial(ctx, projectID, "@web-2")
	if err != nil || len(mats) != 2 {
		t.Fatalf("copied material %+v %v", mats, err)
	}
	if m := mats[0]; m.Key != "SIGNING" || !m.IsSecret || !m.Generated || m.NeedsValue || string(m.Ciphertext) != "sealed-copy-value-1" {
		t.Fatalf("SIGNING %+v", m)
	}
	if m := mats[1]; m.Key != "TOKEN" || !m.IsSecret || m.Generated || !m.NeedsValue || string(m.Ciphertext) != "sealed-empty-copy-value" {
		t.Fatalf("TOKEN %+v", m)
	}
	set, err := st.GetEnvSet(ctx, projectID, "@web-2")
	if err != nil || len(set.Keys) != 2 || set.Keys[0].RevealPending || !set.Keys[0].Generated || set.Keys[1].RevealPending || !set.Keys[1].NeedsValue {
		t.Fatalf("copied set %+v %v", set, err)
	}
	// The source keeps its own set.
	if src, err := st.ListEnvMaterial(ctx, projectID, "@web"); err != nil || len(src) != 2 || string(src[0].Ciphertext) != "sealed-source-value" {
		t.Fatalf("source material %+v %v", src, err)
	}
	// Private sets block the 0039 down test, which runs on the same database: delete both entries (and their sets).
	for _, name := range []string{"web-2", "web"} {
		if _, err := st.DeleteCatalogEntry(ctx, projectID, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.GetEnvSet(ctx, projectID, "@web-2"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("clone's private set after delete: %v", err)
	}
}

func TestParityCatalogClone(t *testing.T) {
	runParity(t, func(p parity) {
		owner := p.user("cl")
		project := p.project(p.org(owner.ID), owner.ID, "clone")
		cloneCommitChecks(p.t, p.ctx, p.st, owner.ID, project.ID, p.at)
	})
}

// TestCatalogCloneAsAPIRole runs the clone plan and commit as deploybot_api.
func TestCatalogCloneAsAPIRole(t *testing.T) {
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
		t.Fatalf("api login is %q (%v), want deploybot_api", role, err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "clone-api-"+tag, at)
	proj := catalogProject(t, d, ctx, owner.ID, "Clone", "clone-"+tag, at)
	cloneCommitChecks(t, ctx, api, owner.ID, proj.ID, at)
}

// TestCatalogCloneMigration: 0043 accepts a clone plan only with a body and
// a base hash; its down script deletes clone plans and restores the checks;
// up again accepts them.
func TestCatalogCloneMigration(t *testing.T) {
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
	t.Cleanup(func() {
		restoreCloneMigration(url)
		restoreRemoveContainers(url)
	})
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "clone-mig-"+tag, at)
	proj := catalogProject(t, d, ctx, owner.ID, "CloneMig", "clonemig-"+tag, at)
	plan := func(base, body string) error {
		_, hash, err := secret.NewToken()
		if err != nil {
			t.Fatal(err)
		}
		var raw []byte
		if body != "" {
			raw = []byte(body)
		}
		return d.PutCatalogWriteConfirmation(ctx, hash, store.CatalogWriteConfirmation{
			UserID: owner.ID, ProjectID: proj.ID, Action: "clone", EntryName: "web-2", BaseSpecHash: base,
			Body: raw, RequestHash: bytes.Repeat([]byte{2}, 32), IdempotencyKey: "mig-" + uuid.NewString()[:8],
			CreatedAt: at, ExpiresAt: at.Add(5 * time.Minute),
		})
	}
	base := strings.Repeat("a", 64)
	if err := plan(base, `{"source":"web"}`); err != nil {
		t.Fatalf("clone plan: %v", err)
	}
	if err := plan("", `{"source":"web"}`); !checkViolation(err) {
		t.Fatalf("clone without base %v", err)
	}
	if err := plan(base, ""); !checkViolation(err) {
		t.Fatalf("clone without body %v", err)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	// 0050 changed the same checks after 0043: down and forget it first.
	dropRemoveContainers(t, ctx, conn)
	down, err := migrations.FS.ReadFile("0043_catalog_clone_confirmations.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+cloneMigration+"'") {
		t.Fatal("down script does not document the schema_migrations delete")
	}
	for _, stmt := range splitSQL(string(down)) {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("down: %v", err)
		}
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.catalog_write_confirmations WHERE project_id = $1::uuid`, proj.ID.String()).Scan(&n); err != nil || n != 0 {
		t.Fatalf("down kept clone plans %d %v", n, err)
	}
	// The store writes host_id (0050), which is down too: insert directly.
	if _, err := d.pool.Exec(ctx, `
INSERT INTO app.catalog_write_confirmations (token_hash, user_id, project_id, action, entry_name, base_spec_hash, body, request_hash, idempotency_key, created_at, expires_at)
VALUES ($1, $2::uuid, $3::uuid, 'clone', 'web-2', $4, '{"source":"web"}'::jsonb, $5, 'mig-down', $6, $7)
`, bytes.Repeat([]byte{9}, 32), owner.ID.String(), proj.ID.String(), base, bytes.Repeat([]byte{2}, 32), at, at.Add(5*time.Minute)); !checkViolation(err) {
		t.Fatalf("clone plan after down %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+cloneMigration+`'`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	if err := plan(base, `{"source":"web"}`); err != nil {
		t.Fatalf("clone plan after up again: %v", err)
	}
}

// restoreCloneMigration re-applies 0043 when a failed run left it down.
func restoreCloneMigration(url string) {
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
	var def string
	if err := d.pool.QueryRow(ctx, `
SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'catalog_write_confirmations_action_chk'
`).Scan(&def); err != nil || strings.Contains(def, "clone") {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+cloneMigration+`'`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}
