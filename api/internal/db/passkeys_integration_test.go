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
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Passkeys, passkey removals and the reveal-again reads (api-v1 v1.81,
// migration 0049, DD 2j8w).

const passkeysMigration = "0049_passkeys.sql"

func TestPasskeysMigrationFiles(t *testing.T) {
	if !numberedSQL(passkeysMigration) || numberedSQL("0049_passkeys.down.sql") {
		t.Fatal("0049 numbering")
	}
	down, err := migrations.FS.ReadFile("0049_passkeys.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(down)
	for _, want := range []string{
		"DELETE FROM app.schema_migrations WHERE name = '" + passkeysMigration + "'",
		"DROP TABLE IF EXISTS app.passkeys;", "DROP TABLE IF EXISTS app.passkey_removals;",
		"DROP INDEX IF EXISTS app.audit_log_passkey_actor_idx;",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("down script lacks %s", want)
		}
	}
	if !strings.Contains(text, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(text), "COMMIT;") {
		t.Fatal("down script transaction")
	}
}

// TestParityPasskeys runs the passkey scenario on memstore and Postgres.
func TestParityPasskeys(t *testing.T) {
	runParity(t, passkeyScenario)
}

// TestPasskeysAsAPIRole runs the scenario through a deploybot_api login,
// the way the server connects, so a missing grant fails here.
func TestPasskeysAsAPIRole(t *testing.T) {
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
		t.Fatalf("api login is %s %v", role, err)
	}
	passkeyScenario(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}

func passkeyScenario(p parity) {
	t := p.t
	owner, other := p.user("pk"), p.user("pko")
	n := 0
	mk := func(u uuid.UUID, name string) store.Passkey {
		t.Helper()
		n++
		id := make([]byte, 32)
		copy(id, uuid.New().String())
		pk, err := p.st.CreatePasskey(p.ctx, store.Passkey{
			UserID: u, CredentialID: id, PublicKey: []byte("cose-key"), SignCount: 1,
			Transports: []string{"internal"}, BackupEligible: true, BackedUp: true, Name: name, CreatedAt: p.at.Add(time.Duration(n) * time.Second),
		})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		return pk
	}
	first := mk(owner.ID, "Phone")
	if first.ID == uuid.Nil || first.Name != "Phone" || first.LastUsedAt != nil || !first.BackupEligible || first.Transports[0] != "internal" {
		t.Fatalf("created %+v", first)
	}
	// A known credential id, for anyone, is a conflict.
	dup := first
	dup.UserID = other.ID
	if _, err := p.st.CreatePasskey(p.ctx, dup); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate credential %v", err)
	}
	// Bad names and ids are refused before the database.
	bad := first
	bad.CredentialID, bad.Name = []byte("x"), strings.Repeat("n", 41)
	if _, err := p.st.CreatePasskey(p.ctx, bad); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("long name %v", err)
	}
	for i := 1; i < store.MaxPasskeys; i++ {
		mk(owner.ID, "Key")
	}
	if _, err := p.st.CreatePasskey(p.ctx, store.Passkey{UserID: owner.ID, CredentialID: []byte("eleventh-" + p.tag), PublicKey: []byte("k"), Name: "X", CreatedAt: p.at}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("11th %v", err)
	}
	keys, err := p.st.ListPasskeys(p.ctx, owner.ID)
	if err != nil || len(keys) != store.MaxPasskeys || keys[0].ID != first.ID {
		t.Fatalf("list %d %v", len(keys), err)
	}
	// Touch records use; another user's delete is not found.
	if err := p.st.TouchPasskey(p.ctx, first.ID, 7, false, p.at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := p.st.TouchPasskey(p.ctx, uuid.New(), 1, false, p.at); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("touch missing %v", err)
	}
	keys, _ = p.st.ListPasskeys(p.ctx, owner.ID)
	if keys[0].SignCount != 7 || keys[0].BackedUp || keys[0].LastUsedAt == nil || !keys[0].LastUsedAt.Equal(p.at.Add(time.Minute)) {
		t.Fatalf("touched %+v", keys[0])
	}
	if _, err := p.st.DeletePasskey(p.ctx, other.ID, first.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("delete by another %v", err)
	}
	gone, err := p.st.DeletePasskey(p.ctx, owner.ID, first.ID)
	if err != nil || gone.Name != "Phone" {
		t.Fatalf("delete %+v %v", gone, err)
	}

	// Removal: a second request keeps the time; cancel; due at 24 hours.
	if _, err := p.st.GetPasskeyRemoval(p.ctx, owner.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no removal %v", err)
	}
	// A clock not on a microsecond, as the API's: created must not depend on it.
	rm, created, err := p.st.RequestPasskeyRemoval(p.ctx, owner.ID, p.at.Add(400*time.Nanosecond))
	if err != nil || !created || !rm.RequestedAt.Equal(p.at) || !rm.EffectiveAt.Equal(p.at.Add(store.PasskeyRemovalHold)) {
		t.Fatalf("request %+v %v %v", rm, created, err)
	}
	again, created, err := p.st.RequestPasskeyRemoval(p.ctx, owner.ID, p.at.Add(time.Hour))
	if err != nil || created || !again.RequestedAt.Equal(p.at) || !again.EffectiveAt.Equal(rm.EffectiveAt) {
		t.Fatalf("second request %+v %v %v", again, created, err)
	}
	if err := p.st.CancelPasskeyRemoval(p.ctx, owner.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.st.CancelPasskeyRemoval(p.ctx, owner.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("second cancel %v", err)
	}
	if _, created, err := p.st.RequestPasskeyRemoval(p.ctx, owner.ID, p.at); err != nil || !created {
		t.Fatal(err)
	}
	mk(other.ID, "Theirs")
	applied, err := p.st.ApplyPasskeyRemovals(p.ctx, p.at.Add(store.PasskeyRemovalHold-time.Second), &owner.ID)
	if err != nil || len(applied) != 0 {
		t.Fatalf("early %v %v", applied, err)
	}
	applied, err = p.st.ApplyPasskeyRemovals(p.ctx, p.at.Add(store.PasskeyRemovalHold), &owner.ID)
	if err != nil || len(applied) != 1 || applied[0].UserID != owner.ID || len(applied[0].Passkeys) != store.MaxPasskeys-1 {
		t.Fatalf("applied %+v %v", applied, err)
	}
	if keys, _ := p.st.ListPasskeys(p.ctx, owner.ID); len(keys) != 0 {
		t.Fatalf("left %d", len(keys))
	}
	if keys, _ := p.st.ListPasskeys(p.ctx, other.ID); len(keys) != 1 {
		t.Fatal("another user's passkey went too")
	}
	if _, err := p.st.GetPasskeyRemoval(p.ctx, owner.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("removal kept %v", err)
	}

	// Audit by actor: passkey rows only, newest first, from since.
	for i, action := range []string{"passkey.add", "env_set.key_reveal", "passkey.remove"} {
		if err := p.st.InsertAudit(p.ctx, store.AuditRow{At: p.at.Add(time.Duration(i) * time.Second), ActorUserID: &owner.ID, Via: "console", Action: action, Decision: "allowed", Detail: map[string]any{"name": "Phone"}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := p.st.ListPasskeyAudit(p.ctx, owner.ID, p.at, 10)
	if err != nil || len(rows) != 2 || rows[0].Action != "passkey.remove" || rows[1].Action != "passkey.add" || !strings.Contains(string(rows[0].Detail), "Phone") {
		t.Fatalf("audit %+v %v", rows, err)
	}
	if rows, _ := p.st.ListPasskeyAudit(p.ctx, owner.ID, p.at.Add(2*time.Second), 10); len(rows) != 1 {
		t.Fatalf("since %d", len(rows))
	}

	// Sign out everywhere: console sessions only.
	session := func(kind string) uuid.UUID {
		_, hash, _ := secret.NewToken()
		s, err := p.st.CreateSession(p.ctx, owner.ID, hash, kind, p.at.Add(time.Hour), p.at)
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	c1, c2 := session(store.KindConsole), session(store.KindConsole)
	session(store.KindDelegated)
	ids, err := p.st.DeleteConsoleSessions(p.ctx, owner.ID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("deleted %v %v", ids, err)
	}
	for _, id := range ids {
		if id != c1 && id != c2 {
			t.Fatalf("deleted %s", id)
		}
	}

	// ReadEnvSecret: a sealed value, unchanged; plain and placeholder are
	// conflict; missing is not found.
	org := p.org(owner.ID)
	pr := p.project(org, owner.ID, "pk-"+p.tag)
	box, err := seal.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	nonce, ct, err := box.Seal(seal.EnvAAD(pr.ID.String(), "svc", "TOKEN"), []byte("v"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.st.PutEnvKey(p.ctx, pr.ID, "svc", store.EnvKeyPut{Key: "TOKEN", Plain: "v", Nonce: nonce, Ciphertext: ct, KeyVersion: seal.KeyVersion}, owner.ID, p.at); err != nil {
		t.Fatal(err)
	}
	f := false
	if _, _, err := p.st.PutEnvKey(p.ctx, pr.ID, "svc", store.EnvKeyPut{Key: "HOST", Plain: "h", Secret: &f}, owner.ID, p.at); err != nil {
		t.Fatal(err)
	}
	mat, err := p.st.ReadEnvSecret(p.ctx, pr.ID, "svc", "TOKEN")
	if err != nil || !bytes.Equal(mat.Ciphertext, ct) || !bytes.Equal(mat.Nonce, nonce) || mat.KeyVersion != seal.KeyVersion {
		t.Fatalf("read %v", err)
	}
	if _, err := p.st.ReadEnvSecret(p.ctx, pr.ID, "svc", "HOST"); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("plain %v", err)
	}
	for _, miss := range [][2]string{{"svc", "NOPE"}, {"nope", "TOKEN"}} {
		if _, err := p.st.ReadEnvSecret(p.ctx, pr.ID, miss[0], miss[1]); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing %v %v", miss, err)
		}
	}
	// A second read is the same: nothing changed.
	if _, err := p.st.ReadEnvSecret(p.ctx, pr.ID, "svc", "TOKEN"); err != nil {
		t.Fatal(err)
	}
}

// TestPasskeysMigration runs 0049 up, down, and up again on a test database.
func TestPasskeysMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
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
	t.Cleanup(func() { _ = Migrate(context.Background(), url) })
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	assertPasskeySchema(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "passkeys", true, true, false, true, []string{"backed_up", "last_used_at", "sign_count"})
	assertTablePrivs(t, d, ctx, "passkey_removals", true, true, false, true, nil)

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.FS.ReadFile("0049_passkeys.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0049 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+passkeysMigration+`'`); err != nil {
		t.Fatal(err)
	}
	assertPasskeySchema(t, d, ctx, false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	assertPasskeySchema(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "passkeys", true, true, false, true, []string{"backed_up", "last_used_at", "sign_count"})
}

func assertPasskeySchema(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var keys, removals, index *string
	if err := d.pool.QueryRow(ctx, `
SELECT to_regclass('app.passkeys')::text, to_regclass('app.passkey_removals')::text,
       to_regclass('app.audit_log_passkey_actor_idx')::text`).Scan(&keys, &removals, &index); err != nil {
		t.Fatal(err)
	}
	if applied != (keys != nil) || applied != (removals != nil) || applied != (index != nil) {
		t.Fatalf("0049 applied %v: %v %v %v", applied, keys, removals, index)
	}
}
