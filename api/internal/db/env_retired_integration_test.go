package db

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Retired secret values (api-v1 v1.74, migration 0048, DD 89hd).

const retiredMigration = "0048_env_retired_values.sql"

func TestEnvRetiredMigrationText(t *testing.T) {
	if !numberedSQL(retiredMigration) || numberedSQL("0048_env_retired_values.down.sql") {
		t.Fatal("0048 numbering")
	}
	body, err := migrations.FS.ReadFile(retiredMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"CREATE TABLE app.env_retired_values",
		"REFERENCES app.projects (id) ON DELETE CASCADE",
		"REVOKE ALL ON TABLE app.env_retired_values FROM deploybot_api",
		"GRANT SELECT, INSERT, DELETE ON TABLE app.env_retired_values TO deploybot_api",
		"SET search_path = pg_catalog, app",
		"REVOKE ALL ON FUNCTION app.env_values_retire() FROM PUBLIC",
		"CREATE CONSTRAINT TRIGGER env_values_retire",
		"DEFERRABLE INITIALLY DEFERRED",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("0048 missing %s", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The table, the index, the revoke and grant, the function, its revoke and the trigger.
	if stmts := splitSQL(text); len(stmts) != 7 {
		t.Fatalf("0048 splits into %d statements, want 7", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0048_env_retired_values.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+retiredMigration+"'") ||
		!strings.Contains(downText, "DROP TABLE IF EXISTS app.env_retired_values;") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestEnvRetiredMigration runs 0048 up, down, and up again on a test database.
func TestEnvRetiredMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { restoreRetired(url) })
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
	assertRetiredSchema(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "env_retired_values", true, true, false, true, []string{"nonce", "ciphertext", "key_version"})

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropRetiredSchema(t, ctx, conn)
	assertRetiredSchema(t, d, ctx, false)
	// Without the trigger, env writes work as before.
	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "retired-mig-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "RetiredMig", "retiredmig"+tag, at)
	if _, err := d.PutEnvSet(ctx, home.ID, "svc", []store.EnvSecret{{Key: "A", Plain: "a"}}, owner.ID, at, false); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteEnvSet(ctx, home.ID, "svc"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("restore migrate: %v", err)
	}
	assertRetiredSchema(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "env_retired_values", true, true, false, true, []string{"nonce", "ciphertext", "key_version"})
}

func assertRetiredSchema(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var table *string
	var triggers int
	if err := d.pool.QueryRow(ctx, `
SELECT to_regclass('app.env_retired_values')::text,
       (SELECT count(*) FROM pg_trigger WHERE tgname = 'env_values_retire' AND tgrelid = 'app.env_values'::regclass)`).Scan(&table, &triggers); err != nil {
		t.Fatal(err)
	}
	if applied != (table != nil) || applied != (triggers == 1) {
		t.Fatalf("0048 applied %v, table %v triggers %d", applied, table, triggers)
	}
}

// restoreRetired re-applies 0048 when a failed run left it rolled back.
func restoreRetired(url string) {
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
	var table *string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('app.env_retired_values')::text`).Scan(&table); err != nil || table != nil {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+retiredMigration+`'`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}

// dropRetiredSchema runs the 0048 down script on conn (already
// deploybot_owner) and forgets 0048, so Migrate applies it again. Tests that
// take down an older migration that changes app.env_values or app.projects
// call it first.
func dropRetiredSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	dropSealedSchema(t, ctx, conn) // 0086 changed the table and the function
	body, err := migrations.FS.ReadFile("0048_env_retired_values.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0048 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+retiredMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// TestParityRetiredValues: replaced and removed secret values are kept
// while a running copy may hold them, and pruned once every host the entry
// ran on has a fresh deploy (spec rules 1, 2 and 4).
func TestParityRetiredValues(t *testing.T) {
	runParity(t, retiredScenario)
}

// TestRetiredValuesAsAPIRole runs the retired scenario through a
// deploybot_api login, the way the server connects, so a missing grant
// (the trigger inserts as the writer) fails here.
func TestRetiredValuesAsAPIRole(t *testing.T) {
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
	retiredScenario(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]})
}

func retiredScenario(p parity) {
	t := p.t
	owner := p.user("rt")
	org := p.org(owner.ID)
	pr := p.project(org, owner.ID, "rt-"+p.tag)
	h1 := p.enroll(org, nil, owner.ID, "rt1")
	h2 := p.enroll(org, nil, owner.ID, "rt2")
	box, err := seal.New(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	pid := pr.ID.String()
	entry := func(name string) store.CatalogEntry {
		t.Helper()
		img, err := catalog.BuildImage(name, []byte(`{"kind":"service","image":"nginx"}`), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		e, err := p.st.CreateCatalogEntry(p.ctx, pr.ID, store.CatalogWrite{Name: name, Kind: "image", ImageRaw: json.RawMessage(catalog.SpecJSON(img)),
			SpecHash: strings.Repeat("a", 64), CommandDisplay: "nginx", Actor: owner.ID, At: p.at})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	web, idle := entry("web"), entry("idle")
	put := func(key, plain string, in store.EnvKeyPut) {
		t.Helper()
		nonce, ciphertext, err := box.Seal(seal.EnvAAD(pid, "svc", key), []byte(plain))
		if err != nil {
			t.Fatal(err)
		}
		in.Key, in.Plain, in.Nonce, in.Ciphertext, in.KeyVersion = key, plain, nonce, ciphertext, seal.KeyVersion
		if _, _, err := p.st.PutEnvKey(p.ctx, pr.ID, "svc", in, owner.ID, p.at); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	digest := "sha256:" + strings.Repeat("c", 64)
	deploy := func(h uuid.UUID, at time.Time, action string) {
		t.Helper()
		row, err := p.st.BeginImageOp(p.ctx, web.ID, h, web.SpecHash, owner.ID, "console", at, at.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.st.SetImageOpTask(p.ctx, row.ID, uuid.New(), action, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.FinishImageDeploy(p.ctx, row.ID, "succeeded", &digest, nil, at.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	live := func(e store.CatalogEntry) map[string]string {
		t.Helper()
		rows, err := p.st.ListLiveRetired(p.ctx, pr.ID, e.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, r := range rows {
			if r.SetName != "svc" {
				t.Fatalf("set %q", r.SetName)
			}
			plain, err := box.Open(seal.EnvAAD(pid, r.SetName, r.Key), r.Nonce, r.Ciphertext)
			if err != nil {
				t.Fatalf("retired %s does not open", r.Key)
			}
			flag := ""
			if r.Generated {
				flag = "+gen"
			}
			out[r.Key] = string(plain) + flag
		}
		return out
	}
	keys := func(m map[string]string) string {
		var out []string
		for k, v := range m {
			out = append(out, k+"="+v)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	prune := func(want int) {
		t.Helper()
		if n, err := p.st.PruneRetired(p.ctx, &pr.ID); err != nil || n != want {
			t.Fatalf("pruned %d %v, want %d", n, err, want)
		}
	}
	no := false
	put("TYPED", "typed-old-value", store.EnvKeyPut{})
	put("GEN", "generated-old-value", store.EnvKeyPut{Generated: true})
	put("PLAIN", "plain-old-value", store.EnvKeyPut{Secret: &no})
	put("DEL", "deleted-old-value", store.EnvKeyPut{})
	before, after := p.at.Add(-time.Hour), p.at.Add(time.Hour)
	deploy(h1.ID, before, "deploy")
	deploy(h2.ID, before, "deploy")
	if got := keys(live(web)); got != "" {
		t.Fatalf("retired before any change: %s", got)
	}

	// Rule 1: an edit, a Regenerate and a key delete retire the old secret
	// value; a plain value is never retired; a reveal (same ciphertext)
	// retires nothing.
	put("TYPED", "typed-new-value", store.EnvKeyPut{})
	put("GEN", "generated-new-value", store.EnvKeyPut{Generated: true, Regenerate: true})
	put("PLAIN", "plain-new-value", store.EnvKeyPut{Secret: &no})
	if _, err := p.st.RevealEnvKey(p.ctx, pr.ID, "svc", "GEN"); err != nil {
		t.Fatal(err)
	}
	if err := p.st.DeleteEnvKey(p.ctx, pr.ID, "svc", "DEL", owner.ID, p.at); err != nil {
		t.Fatal(err)
	}
	want := "DEL=deleted-old-value,GEN=generated-old-value+gen,TYPED=typed-old-value"
	if got := keys(live(web)); got != want {
		t.Fatalf("live %s, want %s", got, want)
	}
	// Rule 2: an entry never deployed holds nothing.
	if got := keys(live(idle)); got != "" {
		t.Fatalf("idle entry %s", got)
	}
	prune(0)
	// A deploy that starts within RetiredFreshMargin of the write may have
	// read the old value, so it is not fresh (DD inv7).
	deploy(h2.ID, after.Add(-time.Minute), "deploy")
	deploy(h1.ID, p.at.Add(2*time.Second), "deploy")
	if got := keys(live(web)); got != want {
		t.Fatalf("after a deploy inside the margin %s", got)
	}
	prune(0)
	// One host redeployed, the other rolled back: both may still run a copy
	// from before (a rollback restores older values).
	deploy(h1.ID, after, "deploy")
	deploy(h2.ID, after, "rollback")
	if got := keys(live(web)); got != want {
		t.Fatalf("after one deploy and a rollback %s", got)
	}
	prune(0)
	// Rule 4: once every host has a fresh deploy, nothing is live and the
	// rows go.
	deploy(h2.ID, after.Add(time.Minute), "deploy")
	if got := keys(live(web)); got != "" {
		t.Fatalf("after redeploying every host %s", got)
	}
	prune(3)
	// A set delete retires its remaining secret values.
	if err := p.st.DeleteEnvSet(p.ctx, pr.ID, "svc"); err != nil {
		t.Fatal(err)
	}
	prune(2)
}
