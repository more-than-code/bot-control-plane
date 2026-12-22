package db

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
	"github.com/more-than-code/bot-control-plane/api/migrations"
)

// Generated value requests (api-v1 v1.78, migration 0047, DD 3qbu).

const generateMigration = "0047_value_request_generate.sql"

func TestValueRequestGenerateMigrationText(t *testing.T) {
	if !numberedSQL(generateMigration) || numberedSQL("0047_value_request_generate.down.sql") {
		t.Fatal("0047 numbering")
	}
	body, err := migrations.FS.ReadFile(generateMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"ALTER TABLE app.env_value_requests",
		"ADD COLUMN generate_kind text",
		"ADD COLUMN generate_length int",
		"generate_kind IN ('password', 'hex', 'base64url')",
		"generate_length BETWEEN 16 AND 64",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("0047 missing %s", want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(text); len(stmts) != 1 {
		t.Fatalf("0047 splits into %d statements, want 1", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0047_value_request_generate.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	downText := string(down)
	if !strings.Contains(downText, "DELETE FROM app.schema_migrations WHERE name = '"+generateMigration+"'") ||
		!strings.Contains(downText, "DROP COLUMN IF EXISTS generate_kind") ||
		!strings.Contains(downText, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(downText), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestValueRequestGenerateMigration runs 0047 up, down, and up again, and
// checks the CHECKs and the round trip in both stores.
func TestValueRequestGenerateMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	t.Cleanup(func() { restoreValueRequestGenerate(url) })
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
	assertGenerateColumns(t, d, ctx, true)

	at := time.Now().UTC().Truncate(time.Second)
	tag := strings.ReplaceAll(uuid.NewString()[:8], "-", "")
	owner := catalogUser(t, d, ctx, "vrgen-"+tag, at)
	home := catalogProject(t, d, ctx, owner.ID, "VRGen", "vrgen"+tag, at)
	if _, err := d.PutEnvSet(ctx, home.ID, "svc", nil, owner.ID, at, false); err != nil {
		t.Fatal(err)
	}
	mem := memstore.New()
	memOwner, memHome := memVRProject(t, mem, at)
	twenty := 20
	for _, tc := range []struct {
		key string
		gen *catalog.Generate
	}{
		{"NONE", nil},
		{"HEX", &catalog.Generate{Kind: "hex"}},
		{"PASS", &catalog.Generate{Kind: "password", Length: &twenty}},
	} {
		for name, st := range map[string]struct {
			s       store.Store
			user, p uuid.UUID
		}{"db": {d, owner.ID, home.ID}, "mem": {mem, memOwner, memHome}} {
			_, hash, _ := secret.NewToken()
			if err := st.s.CreateValueRequest(ctx, hash, store.ValueRequest{RequestMeta: store.RequestMeta{UserID: st.user, ProjectID: st.p, CreatedAt: at, ExpiresAt: at.Add(store.RequestTTL)}, Set: "svc", Key: tc.key, Generate: tc.gen}); err != nil {
				t.Fatalf("%s create %s: %v", name, tc.key, err)
			}
			got, err := st.s.GetValueRequest(ctx, hash)
			if err != nil {
				t.Fatal(err)
			}
			if (got.Generate == nil) != (tc.gen == nil) || (tc.gen != nil && (got.Generate.Kind != tc.gen.Kind || got.Generate.Chars() != tc.gen.Chars())) {
				t.Fatalf("%s %s: got %+v want %+v", name, tc.key, got.Generate, tc.gen)
			}
		}
	}
	// Both stores refuse a bad kind before writing; the CHECKs refuse it below them.
	bad := &catalog.Generate{Kind: "uuid"}
	for name, st := range map[string]store.Store{"db": d, "mem": mem} {
		_, hash, _ := secret.NewToken()
		u, p := owner.ID, home.ID
		if name == "mem" {
			u, p = memOwner, memHome
		}
		if err := st.CreateValueRequest(ctx, hash, store.ValueRequest{RequestMeta: store.RequestMeta{UserID: u, ProjectID: p, CreatedAt: at, ExpiresAt: at.Add(store.RequestTTL)}, Set: "svc", Key: "BAD", Generate: bad}); err != store.ErrInvalid {
			t.Fatalf("%s bad kind %v", name, err)
		}
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.env_value_requests SET generate_kind = 'uuid' WHERE project_id = $1::uuid`, home.ID.String()); !checkViolation(err) {
		t.Fatalf("stored uuid kind %v", err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE app.env_value_requests SET generate_length = 20 WHERE project_id = $1::uuid AND key = 'HEX'`, home.ID.String()); !checkViolation(err) {
		t.Fatalf("hex with a length %v", err)
	}

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropValueRequestGenerate(t, ctx, conn)
	assertGenerateColumns(t, d, ctx, false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("restore migrate: %v", err)
	}
	assertGenerateColumns(t, d, ctx, true)
	// A request made before the rollback reads back with no kind.
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.env_value_requests WHERE project_id = $1::uuid AND generate_kind IS NULL`, home.ID.String()).Scan(&n); err != nil || n != 3 {
		t.Fatalf("after down and up %d %v", n, err)
	}
}

func memVRProject(t *testing.T, mem *memstore.Mem, at time.Time) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	owner, err := testuser.Google(ctx, mem, store.GoogleSignIn{Subject: "vrgen-mem", Email: "vrgen-mem@example.com", Name: "vrgen-mem", At: at})
	if err != nil {
		t.Fatal(err)
	}
	orgs, err := mem.ListUserOrgs(ctx, owner.ID)
	if err != nil || len(orgs) == 0 {
		t.Fatalf("orgs %v %v", orgs, err)
	}
	home, err := mem.CreateProject(ctx, orgs[0].ID, owner.ID, "VRGenMem", "vrgenmem", at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mem.PutEnvSet(ctx, home.ID, "svc", nil, owner.ID, at, false); err != nil {
		t.Fatal(err)
	}
	return owner.ID, home.ID
}

func assertGenerateColumns(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(ctx, `
SELECT count(*) FROM information_schema.columns
WHERE table_schema = 'app' AND table_name = 'env_value_requests' AND column_name IN ('generate_kind', 'generate_length')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if applied != (n == 2) || (!applied && n != 0) {
		t.Fatalf("0047 applied %v, columns %d", applied, n)
	}
}

// dropValueRequestGenerate runs the 0047 down script on conn (already
// deploybot_owner) and forgets 0047, so Migrate applies it again. Tests
// that take down 0018 call it first.
func dropValueRequestGenerate(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile("0047_value_request_generate.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0047 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+generateMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// restoreValueRequestGenerate re-applies 0047 when a failed run left it
// rolled back.
func restoreValueRequestGenerate(url string) {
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
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'env_value_requests' AND column_name = 'generate_kind'`).Scan(&n); err != nil || n == 1 {
		return
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+generateMigration+`'`); err != nil {
		return
	}
	_ = Migrate(ctx, url)
}
