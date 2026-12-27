package db

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/owner"
	"github.com/more-than-code/product-kit/server/owner/ownertest"
)

// The Users page (api-v1 v1.98, migration 0059, DD 2bix).

const usersOwnerMigration = "0059_users_owner.sql"

// setServerOwner is the statement of api/README.md that a person runs by hand.
func setServerOwner(ctx context.Context, d *DB, userID uuid.UUID) error {
	_, err := d.pool.Exec(ctx, `UPDATE app.users SET is_owner = true WHERE id = $1::uuid`, userID.String())
	return err
}

func clearServerOwner(ctx context.Context, d *DB) error {
	_, err := d.pool.Exec(ctx, `UPDATE app.users SET is_owner = false WHERE is_owner`)
	return err
}

// ownerHarness is the kit's contract on st. users creates the people.
func ownerHarness(st, users store.Store, set func(context.Context, uuid.UUID) error, clear func(context.Context) error) ownertest.Harness {
	return ownertest.Harness{
		Lookup: owner.Lookup(func(ctx context.Context, id string) (bool, error) {
			return st.IsServerOwner(ctx, uuid.MustParse(id))
		}),
		Account: func(t *testing.T) string {
			p := parity{t: t, st: users, ctx: t.Context(), at: time.Now().UTC(), tag: newTag()}
			return p.user("owner").ID.String()
		},
		NoAccount: uuid.NewString(),
		Set:       func(ctx context.Context, id string) error { return set(ctx, uuid.MustParse(id)) },
		Clear:     clear,
	}
}

func TestServerOwnerMemstore(t *testing.T) {
	m := memstore.New()
	ownertest.Run(t, ownerHarness(m, m,
		func(_ context.Context, id uuid.UUID) error { return m.SetServerOwner(id) },
		func(context.Context) error { return m.SetServerOwner(uuid.Nil) }))
}

// TestServerOwnerAsAPIRole runs the kit's contract with the store reading as
// deploybot_api, on the real migrations.
func TestServerOwnerAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	d, _ := openCopyTestDB(t, ctx)
	api := openUsersAPIRole(t, ctx)
	ownertest.Run(t, ownerHarness(api, d,
		func(ctx context.Context, id uuid.UUID) error { return setServerOwner(ctx, d, id) },
		func(ctx context.Context) error { return clearServerOwner(ctx, d) }))
	checkUserList(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
}

func openUsersAPIRole(t *testing.T, ctx context.Context) *DB {
	t.Helper()
	url := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if url == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(ctx, url)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	t.Cleanup(api.Close)
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q %v", role, err)
	}
	return api
}

func TestParityUserList(t *testing.T) {
	runParity(t, checkUserList)
}

func checkUserList(p parity) {
	t := p.t
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	session := func(id uuid.UUID, seen, expires time.Time) store.Session {
		t.Helper()
		s, err := p.st.CreateSession(p.ctx, id, []byte(newTag()+newTag()+newTag()+newTag()), store.KindConsole, expires, seen)
		must(err)
		return s
	}
	acc := p.st.Accounts(store.AccountHooks{Now: func() time.Time { return p.at.Add(-time.Minute) }})
	unproven := p.signUp(acc, "waiting", false)
	used, out := p.user("used"), p.user("out")

	session(used.ID, p.at.Add(-time.Hour), p.at.Add(time.Hour))
	session(used.ID, p.at.Add(-2*time.Hour), p.at.Add(time.Hour))
	session(used.ID, p.at.Add(-time.Minute), p.at) // ends now: no longer valid
	hash := []byte(newTag() + newTag() + newTag() + newTag())
	_, err := p.st.IssueDeviceAccess(p.ctx, store.IssueDevice{UserID: out.ID, TokenHash: hash, Audience: "aud", ExpiresAt: p.at.Add(time.Hour), At: p.at.Add(-time.Second)})
	must(err)

	row := func(id uuid.UUID) (int, store.ListedUser) {
		t.Helper()
		list, total, err := p.st.ListUsers(p.ctx, p.at, p.at, owner.ListMax)
		must(err)
		if total < 3 || len(list) != min(total, owner.ListMax) {
			t.Fatalf("%d of %d", len(list), total)
		}
		for i, u := range list {
			if i > 0 && u.JoinedAt.After(list[i-1].JoinedAt) {
				t.Fatalf("row %d is newer than the one before", i)
			}
			if u.ID == id {
				return i, u
			}
		}
		t.Fatalf("%s is not in the list", id)
		return 0, store.ListedUser{}
	}
	usedAt, u := row(used.ID)
	if u.Email != used.Email || u.Name != "used" || !u.JoinedAt.Equal(p.at) || !u.Verified || u.Owner || u.Blocked ||
		u.LastUsedAt == nil || !u.LastUsedAt.Equal(p.at.Add(-time.Hour)) {
		t.Fatalf("used %+v", u)
	}
	waitingAt, u := row(unproven)
	if u.Verified || u.LastUsedAt != nil || waitingAt < usedAt {
		t.Fatalf("never confirmed, at %d after %d: %+v", waitingAt, usedAt, u)
	}
	if _, u = row(out.ID); u.LastUsedAt == nil || !u.LastUsedAt.Equal(p.at.Add(-time.Second)) {
		t.Fatalf("used by an agent %+v", u)
	}
	_, err = p.st.RevokeTokenFamily(p.ctx, hash, p.at, "", true)
	must(err)
	if _, u = row(out.ID); u.LastUsedAt != nil {
		t.Fatalf("signed out everywhere %+v", u)
	}
	if list, total, err := p.st.ListUsers(p.ctx, p.at, p.at, 1); err != nil || len(list) != 1 || total < 3 {
		t.Fatalf("limit %d of %d %v", len(list), total, err)
	}
}

// TestParityOwnerIsKept: neither the sweep of unconfirmed sign-ups nor
// another person who proves the same address deletes the server's owner.
func TestParityOwnerIsKept(t *testing.T) {
	runParity(t, func(p parity) {
		must := func(err error) {
			p.t.Helper()
			if err != nil {
				p.t.Fatal(err)
			}
		}
		set := func(id uuid.UUID) error {
			if d, ok := p.st.(*DB); ok {
				if id == uuid.Nil {
					return clearServerOwner(context.Background(), d)
				}
				return setServerOwner(p.ctx, d, id)
			}
			return p.st.(*memstore.Mem).SetServerOwner(id)
		}
		must(set(uuid.Nil))
		p.t.Cleanup(func() { must(set(uuid.Nil)) })

		// Older than every other test's unconfirmed sign-up.
		old := p.at.Add(-100 * 24 * time.Hour)
		acc := p.st.Accounts(store.AccountHooks{Now: func() time.Time { return old }})
		kept, swept := p.signUp(acc, "kept", false), p.signUp(acc, "swept", false)
		must(set(kept))
		_, err := p.st.SweepAccounts(p.ctx, old.Add(time.Hour))
		must(err)
		if u, err := acc.UserByID(p.ctx, swept.String()); err != nil || u != nil {
			p.t.Fatalf("not swept %+v %v", u, err)
		}
		other := p.user("other")
		if got, err := acc.ConfirmEmailChange(p.ctx, other.ID.String(), p.email("kept"), ""); err != nil || got != account.EmailTaken {
			p.t.Fatalf("took the owner's address: %v %v", got, err)
		}
		if is, err := p.st.IsServerOwner(p.ctx, kept); err != nil || !is {
			p.t.Fatalf("the owner is gone: %v %v", is, err)
		}
		must(set(uuid.Nil))
		if got, err := acc.ConfirmEmailChange(p.ctx, other.ID.String(), p.email("kept"), ""); err != nil || got != account.EmailChanged {
			p.t.Fatalf("an unconfirmed holder keeps the address: %v %v", got, err)
		}
	})
}

// TestNothingWritesTheOwner: the owner is set by hand only.
func TestNothingWritesTheOwner(t *testing.T) {
	write := regexp.MustCompile(`(?i)is_owner\s*=|(insert\s+into|update)\s[^;` + "`" + `]*\bis_owner\b`)
	for _, sample := range []string{`UPDATE app.users SET is_owner = true`, "INSERT INTO app.users (id,\n is_owner)", `ON CONFLICT DO UPDATE SET name = '', is_owner=$1`} {
		if !write.MatchString(sample) {
			t.Fatalf("misses %q", sample)
		}
	}
	files := 0
	for _, dir := range []string{"../../../api", "../../../cmd", "../../../mcp", "../../../demo", "../../../backup"} {
		if err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.Name() == "node_modules" {
				return filepath.SkipDir
			}
			sql := strings.HasSuffix(path, ".sql")
			if e.IsDir() || !sql && !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			files++
			body, err := os.ReadFile(path)
			if err == nil && write.Match(body) {
				t.Errorf("%s writes is_owner", path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("read only %d files", files)
	}
}

func TestUsersOwnerMigrationText(t *testing.T) {
	if !numberedSQL(usersOwnerMigration) || numberedSQL("0059_users_owner.down.sql") {
		t.Fatal("0059 numbering")
	}
	body, err := migrations.FS.ReadFile(usersOwnerMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	if stmts := splitSQL(string(body)); len(stmts) != 2 {
		t.Fatalf("0059 splits into %d statements, want 2", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0059_users_owner.down.sql")
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+usersOwnerMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

// TestUsersOwnerMigration runs 0059 up, down, and up again on a test database.
func TestUsersOwnerMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	schema := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `
SELECT (to_regclass('app.users_one_owner') IS NOT NULL)::int
     + (SELECT count(*)::int FROM pg_constraint WHERE conname = 'users_owner_not_disabled')
     + (SELECT count(*)::int FROM information_schema.columns
        WHERE table_schema = 'app' AND table_name = 'users' AND column_name = 'is_owner')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	restore := func(ctx context.Context) error {
		if _, err := d.pool.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = $1`, usersOwnerMigration); err != nil {
			return err
		}
		return Migrate(ctx, url)
	}
	if schema() != 3 {
		t.Fatal("0059 not applied")
	}
	u := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC(), tag: newTag()}.user("disable")
	if err := clearServerOwner(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := setServerOwner(ctx, d, u.ID); err != nil {
		t.Fatal(err)
	}
	const disable = `UPDATE app.users SET disabled_at = now() WHERE id = $1::uuid`
	_, err := d.pool.Exec(ctx, disable, u.ID.String())
	if pg := (*pgconn.PgError)(nil); !errors.As(err, &pg) || pg.ConstraintName != "users_owner_not_disabled" {
		t.Fatalf("the owner was disabled: %v", err)
	}

	down, err := migrations.FS.ReadFile("0059_users_owner.down.sql")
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
	if schema() != 3 {
		t.Fatal("0059 not applied again")
	}
	if is, err := d.IsServerOwner(ctx, u.ID); err != nil || is {
		t.Fatalf("an owner after up again: %v %v", is, err)
	}
	// The same account can be disabled once it is not the owner, and then
	// it cannot become the owner. A blocked account shows no last use.
	if _, err := d.CreateSession(ctx, u.ID, []byte(newTag()+newTag()+newTag()+newTag()), store.KindConsole, time.Now().Add(time.Hour), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, disable, u.ID.String()); err != nil {
		t.Fatal(err)
	}
	if err := setServerOwner(ctx, d, u.ID); err == nil {
		t.Fatal("a disabled account became the owner")
	}
	list, _, err := d.ListUsers(ctx, time.Now(), time.Now(), owner.ListMax)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range list {
		if row.ID == u.ID && (!row.Blocked || row.LastUsedAt != nil) {
			t.Fatalf("blocked row %+v", row)
		}
	}
}
