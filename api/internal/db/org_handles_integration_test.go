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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/handle"
	"github.com/more-than-code/product-kit/server/handle/handletest"
)

const orgHandlesMigration = "0052_org_handles.sql"

// orgHandlesDB opens the test database, migrated, as its owner.
func orgHandlesDB(t *testing.T) (*DB, string) {
	t.Helper()
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DEPLOYBOT_TEST_DATABASE_URL is not set")
	}
	d, err := Open(t.Context(), url)
	if err != nil {
		t.Fatal("connect failed")
	}
	t.Cleanup(d.Close)
	if !onTestDatabase(t.Context(), d) {
		t.Fatal("refusing a database that is not deploybot_test or deploybot_test_*")
	}
	if err := Migrate(t.Context(), url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return d, url
}

// handleHarness runs the kit's contract on st, whose people users creates:
// the API role cannot make users itself.
func handleHarness(st, users store.Store, age func(context.Context, string, time.Duration) error) handletest.Harness {
	return handletest.Harness{
		Store: st.OrgHandles(),
		Person: func(t *testing.T) string {
			p := parity{t: t, st: users, ctx: t.Context(), at: time.Now().UTC(), tag: newTag()}
			return p.user("handle").ID.String()
		},
		NewOrg: func(ctx context.Context, personID, name string) (string, error) {
			o, err := st.CreateOrg(ctx, uuid.MustParse(personID), "Handles", "handles-"+newTag(), name, time.Now().UTC())
			if err != nil {
				return "", err
			}
			return o.ID.String(), nil
		},
		DeleteOrg: func(ctx context.Context, orgID string) error {
			_, err := st.DeleteOrg(ctx, uuid.MustParse(orgID), time.Now().UTC())
			return err
		},
		Age: age,
	}
}

func TestOrgHandlesMemstore(t *testing.T) {
	m := memstore.New()
	handletest.Run(t, handleHarness(m, m, func(_ context.Context, orgID string, d time.Duration) error {
		m.AgeOrgHandles(uuid.MustParse(orgID), d)
		return nil
	}))
}

// TestOrgHandlesAsAPIRole runs the kit's contract on the store code as
// deploybot_api, and checks that the role cannot take a name from an org.
func TestOrgHandlesAsAPIRole(t *testing.T) {
	d, _ := orgHandlesDB(t)
	apiURL := os.Getenv("DEPLOYBOT_TEST_API_DATABASE_URL")
	if apiURL == "" {
		t.Fatal("DEPLOYBOT_TEST_API_DATABASE_URL is not set: give the deploybot_api login on the same test database")
	}
	api, err := Open(t.Context(), apiURL)
	if err != nil {
		t.Fatal("api login connect failed")
	}
	defer api.Close()
	var role string
	if err := api.pool.QueryRow(t.Context(), `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %q %v", role, err)
	}
	h := handleHarness(api, d, func(ctx context.Context, orgID string, by time.Duration) error {
		_, err := d.pool.Exec(ctx, `UPDATE app.org_handles SET taken_at = taken_at - make_interval(secs => $2) WHERE org_id = $1::uuid`, orgID, by.Seconds())
		return err
	})
	handletest.Run(t, h)

	assertTablePrivs(t, d, t.Context(), "org_handles", true, true, false, false, []string{"current", "taken_at"})
	name, person := "own-"+newTag(), h.Person(t)
	orgID, err := h.NewOrg(t.Context(), person, name)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`UPDATE app.org_handles SET org_id = NULL WHERE name = $1`,
		`UPDATE app.org_handles SET name = name || 'x' WHERE name = $1`,
		`DELETE FROM app.org_handles WHERE name = $1`,
	} {
		var pg *pgconn.PgError
		if _, err := api.pool.Exec(t.Context(), sql, name); !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatalf("%s: %v, want permission denied", sql, err)
		}
	}
	if state, err := api.OrgHandles().Look(t.Context(), person, orgID, name); err != nil || state != handle.Own {
		t.Fatalf("after the refusals %v %v", state, err)
	}
}

// TestParityOrgHandleOnOrgs checks that both stores return the current
// unique name wherever they return an org.
func TestParityOrgHandleOnOrgs(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, next := p.user("ho"), p.user("hn")
		first, second := "first-"+p.tag, "second-"+p.tag
		is := func(what string, o store.Org, err error, want string) {
			t.Helper()
			if got := o.Handle; err != nil || (got == nil) != (want == "") || (got != nil && *got != want) {
				t.Fatalf("%s: handle %v %v, want %q", what, got, err, want)
			}
		}
		reads := func(user uuid.UUID, id uuid.UUID, want string) {
			t.Helper()
			o, err := p.st.GetOrg(p.ctx, id)
			is("GetOrg", o, err, want)
			o, err = p.st.RenameOrg(p.ctx, id, "Free text")
			is("RenameOrg", o, err, want)
			orgs, err := p.st.ListUserOrgs(p.ctx, user)
			for _, o := range orgs {
				if o.ID == id {
					is("ListUserOrgs", o, err, want)
					return
				}
			}
			t.Fatalf("org not listed: %v", err)
		}
		reads(owner.ID, p.org(owner.ID), "") // the personal org has none
		org, err := p.st.CreateOrg(p.ctx, owner.ID, "Named", "named-"+p.tag, first, p.at)
		is("CreateOrg", org, err, first)
		reads(owner.ID, org.ID, first)
		if err := p.st.OrgHandles().Rename(p.ctx, owner.ID.String(), org.ID.String(), second); err != nil {
			t.Fatal(err)
		}
		reads(owner.ID, org.ID, second)

		// A taken name makes no org, also when it is an old one.
		before, err := p.st.ListUserOrgs(p.ctx, next.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{first, second} {
			if _, err := p.st.CreateOrg(p.ctx, next.ID, "Late", "late-"+p.tag, name, p.at); !errors.Is(err, handle.ErrUnavailable) {
				t.Fatalf("create with %s: %v", name, err)
			}
		}
		if after, err := p.st.ListUserOrgs(p.ctx, next.ID); err != nil || len(after) != len(before) {
			t.Fatalf("orgs after refused creates: %d, before %d, %v", len(after), len(before), err)
		}

		// A transfer moves no name and no date: the new owner has the same limit.
		if _, _, err := p.st.AddOrgMember(p.ctx, org.ID, next.ID, store.OrgRoleAdmin, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if err := p.st.OrgHandles().Rename(p.ctx, next.ID.String(), org.ID.String(), "third-"+p.tag); !errors.Is(err, handle.ErrNotOwner) {
			t.Fatalf("admin rename: %v", err)
		}
		if err := p.st.TransferOrgOwnership(p.ctx, org.ID, next.ID); err != nil {
			t.Fatal(err)
		}
		reads(next.ID, org.ID, second)
		var soon *handle.TooSoon
		if err := p.st.OrgHandles().Rename(p.ctx, next.ID.String(), org.ID.String(), "third-"+p.tag); !errors.As(err, &soon) {
			t.Fatalf("new owner's rename: %v", err)
		}
	})
}

func TestOrgHandlesMigrationFiles(t *testing.T) {
	const downName = "0052_org_handles.down.sql"
	if !numberedSQL(orgHandlesMigration) || numberedSQL(downName) {
		t.Fatal("0052 numbering")
	}
	down, err := migrations.FS.ReadFile(downName)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+orgHandlesMigration+"'") {
		t.Fatal("the down script does not name its applied row")
	}
}

// dropOrgHandlesSchema runs the 0052 down script on conn (already
// deploybot_owner) and forgets 0052, so Migrate applies it again.
func dropOrgHandlesSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile("0052_org_handles.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0052 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+orgHandlesMigration+`'`); err != nil {
		t.Fatal(err)
	}
}

// TestOrgHandlesMigration runs 0052 down and up without and with an org
// whose slug is more-than-code, which gets that name.
func TestOrgHandlesMigration(t *testing.T) {
	d, url := orgHandlesDB(t)
	ctx := t.Context()
	t.Cleanup(func() { _ = Migrate(context.Background(), url) })
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	again := func() {
		t.Helper()
		dropOrgHandlesSchema(t, ctx, conn)
		var left *string
		if err := conn.QueryRow(ctx, `SELECT to_regclass('app.org_handles')::text`).Scan(&left); err != nil || left != nil {
			t.Fatalf("0052 down left %v %v", left, err)
		}
		if err := Migrate(ctx, url); err != nil {
			t.Fatalf("migrate again: %v", err)
		}
	}
	count := func() (n int) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM app.org_handles`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Another test may have left the slug on an org of its own.
	if _, err := d.pool.Exec(ctx, `UPDATE app.orgs SET slug = 'mtc-' || id::text WHERE slug = 'more-than-code'`); err != nil {
		t.Fatal(err)
	}
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC(), tag: newTag()}
	joe := p.user("joe")
	if _, err := d.CreateOrg(ctx, joe.ID, "Named", "named-"+p.tag, "named-"+p.tag, p.at); err != nil {
		t.Fatal(err)
	}
	again()
	if n := count(); n != 0 {
		t.Fatalf("%d names without that org", n)
	}
	org, err := d.CreateOrg(ctx, joe.ID, "More Than Code", "more-than-code", "", p.at)
	if err != nil || org.Slug != "more-than-code" {
		t.Fatalf("%q %v", org.Slug, err)
	}
	again()
	if got, err := d.GetOrg(ctx, org.ID); err != nil || got.Handle == nil || *got.Handle != "more-than-code" || count() != 1 {
		t.Fatalf("after the up %v %v, %d names", got.Handle, err, count())
	}
	assertTablePrivs(t, d, ctx, "org_handles", true, true, false, false, []string{"current", "taken_at"})
}

// TestNothingRefersToAnOrgHandle keeps a name something an org can lose
// (docs/spec-org-names.md, "Room for a name to be given up"): no table
// points at one or keeps a copy.
func TestNothingRefersToAnOrgHandle(t *testing.T) {
	d, _ := orgHandlesDB(t)
	var refs, copies int
	if err := d.pool.QueryRow(t.Context(), `
SELECT (SELECT count(*) FROM pg_constraint WHERE contype = 'f' AND confrelid = 'app.org_handles'::regclass),
       (SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND column_name IN ('handle', 'org_handle'))
`).Scan(&refs, &copies); err != nil || refs != 0 || copies != 0 {
		t.Fatalf("%d references, %d copies, %v", refs, copies, err)
	}
}
