package db

import (
	"bytes"
	"context"
	"encoding/json"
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

// Protected projects and unlocks (api-v1 v1.103, migration 0063).

const protectedMigration = "0063_protected_projects.sql"

var unlockUpdateCols = []string{"done_at", "ended_at", "expires_at", "state", "unlock_until"}

func TestProtectedMigrationText(t *testing.T) {
	if !numberedSQL(protectedMigration) || numberedSQL("0063_protected_projects.down.sql") {
		t.Fatal("0063 numbering")
	}
	body, err := migrations.FS.ReadFile(protectedMigration)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, line := range strings.Split(text, "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The column, the table, four indexes, the revoke and three grants.
	if stmts := splitSQL(text); len(stmts) != 10 {
		t.Fatalf("0063 splits into %d statements, want 10", len(stmts))
	}
	down, err := migrations.FS.ReadFile("0063_protected_projects.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(down); !strings.Contains(s, "DELETE FROM app.schema_migrations WHERE name = '"+protectedMigration+"'") ||
		!strings.Contains(s, "\nBEGIN;") || !strings.HasSuffix(strings.TrimSpace(s), "COMMIT;") {
		t.Fatal("down script")
	}
}

// TestProtectedMigration runs 0063 up, down, and up again on a test database.
func TestProtectedMigration(t *testing.T) {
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
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0063: %v", err)
		}
	})
	applied := func(want bool) {
		t.Helper()
		var table, column bool
		if err := d.pool.QueryRow(ctx, `
SELECT to_regclass('app.unlock_requests') IS NOT NULL,
       EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'projects' AND column_name = 'protected')`).Scan(&table, &column); err != nil || table != want || column != want {
			t.Fatalf("0063 applied %v: table %v, column %v, %v", want, table, column, err)
		}
	}
	applied(true)
	assertTablePrivs(t, d, ctx, "unlock_requests", true, true, false, true, unlockUpdateCols)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	dropProtectedSchema(t, ctx, conn)
	applied(false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	applied(true)
	assertTablePrivs(t, d, ctx, "unlock_requests", true, true, false, true, unlockUpdateCols)
}

// dropProtectedSchema runs the 0063 down script on conn (already
// deploybot_owner) and forgets 0063, so Migrate applies it again. Tests that
// take an older migration down, whose tables 0063 references, call it first.
func dropProtectedSchema(t *testing.T, ctx context.Context, conn *pgx.Conn) {
	t.Helper()
	body, err := migrations.FS.ReadFile("0063_protected_projects.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0063 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name IN ('`+withdrawMigration+`', '`+protectedMigration+`')`); err != nil {
		t.Fatal(err)
	}
}

// grant is a live OAuth connection of the user.
func (p parity) grant(user uuid.UUID, name string) store.OAuthGrant {
	p.t.Helper()
	id := name + "-" + p.tag
	if err := p.st.PutOAuthClient(p.ctx, store.OAuthClient{
		ID: id, Name: name, RedirectURIs: []string{"http://127.0.0.1/cb"}, GrantTypes: []string{"authorization_code"},
		ResponseTypes: []string{"code"}, AuthMethod: "none", Kind: "dynamic", CreatedAt: p.at,
	}); err != nil {
		p.t.Fatal(err)
	}
	if err := p.st.InsertOAuthRequest(p.ctx, store.OAuthRequest{
		ID: "req-" + id, ClientID: id, RedirectURI: "http://127.0.0.1/cb", Challenge: strings.Repeat("c", 43), Resource: "https://mcp.example.test",
		Scope: "s", CreatedAt: p.at, ExpiresAt: p.at.Add(time.Hour),
	}); err != nil {
		p.t.Fatal(err)
	}
	_, code, _ := secret.NewToken()
	g, err := p.st.ApproveOAuth(p.ctx, store.ApproveCode{RequestID: "req-" + id, UserID: user, At: p.at, CodeHash: code, CodeExpires: p.at.Add(time.Hour), RedirectHost: "127.0.0.1"})
	if err != nil {
		p.t.Fatal(err)
	}
	return g
}

func (p parity) unlock(user, project, grant uuid.UUID, at time.Time) ([]byte, error) {
	_, hash, _ := secret.NewToken()
	return hash, p.st.CreateUnlockRequest(p.ctx, hash, store.UnlockRequest{
		RequestMeta: store.RequestMeta{UserID: user, ProjectID: project, Reason: "release", CreatedAt: at, ExpiresAt: at.Add(store.UnlockRequestTTL)},
		GrantID:     grant,
	})
}

func (p parity) protect(project uuid.UUID, on bool) store.ProtectionChange {
	p.t.Helper()
	c, err := p.st.SetProjectProtected(p.ctx, project, on, p.at)
	if err != nil {
		p.t.Fatal(err)
	}
	return c
}

// TestParityProtection: the switch, what it revokes and voids, who can
// change a project, and the guarded hosts and organizations.
func TestParityProtection(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, admin, runner, viewer, orgAdmin := p.user("pro"), p.user("pra"), p.user("prr"), p.user("prv"), p.user("prg")
		org := p.org(owner.ID)
		proj, other := p.project(org, owner.ID, "prp"), p.project(org, owner.ID, "prq")
		for _, m := range []struct {
			id   uuid.UUID
			role string
		}{{admin.ID, "admin"}, {runner.ID, "viewer"}, {viewer.ID, "viewer"}} {
			if _, err := seedMember(p.ctx, p.st, proj.ID, m.id, m.role, owner.ID, p.at); err != nil {
				t.Fatal(err)
			}
		}
		if _, _, err := p.st.AddOrgMember(p.ctx, org, orgAdmin.ID, "admin", owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		spec, specHash, display := catalogSpec(t, "pnpm run dev")
		web, err := p.st.CreateCatalogEntry(p.ctx, proj.ID, store.CatalogWrite{Name: "web", Spec: spec, SpecHash: specHash, CommandDisplay: display, Actor: owner.ID, At: p.at})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.st.ReplaceCatalogGrants(p.ctx, proj.ID, "web", []store.CatalogGrant{
			{Subject: "user:" + runner.ID.String(), Actions: []string{"restart"}},
			{Subject: "user:" + viewer.ID.String(), Actions: []string{"logs"}},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.CreatePasskey(p.ctx, store.Passkey{UserID: admin.ID, CredentialID: []byte("cred-" + p.tag), PublicKey: []byte("k"), Name: "Phone", CreatedAt: p.at}); err != nil {
			t.Fatal(err)
		}

		changers, err := p.st.ListProjectChangers(p.ctx, proj.ID)
		if err != nil || len(changers) != 4 {
			t.Fatalf("changers %#v %v", changers, err)
		}
		for i, want := range []store.ProjectChanger{
			{UserID: admin.ID, Role: "admin", HasPasskey: true},
			{UserID: orgAdmin.ID, OrgRole: "admin"},
			{UserID: owner.ID, Role: "owner", OrgRole: "owner"},
			{UserID: runner.ID, Role: "viewer"},
		} {
			got := changers[i]
			if got.Email == "" || got.Name == "" {
				t.Fatalf("changer %d has no name: %#v", i, got)
			}
			got.Email, got.Name = "", ""
			if got != want || got.Owner() != (want.UserID == owner.ID) {
				t.Fatalf("changer %d: %#v, want %#v", i, got, want)
			}
		}

		// Open and spent invites, tokens and plans of this and the other project.
		invite := func(project uuid.UUID, at time.Time) uuid.UUID {
			t.Helper()
			_, h, _ := secret.NewToken()
			inv, err := p.st.CreateInvite(p.ctx, project, h, "viewer", owner.ID, at.Add(time.Hour), at, 1)
			if err != nil {
				t.Fatal(err)
			}
			return inv.ID
		}
		mine, spent, theirs := invite(proj.ID, p.at), invite(proj.ID, p.at.Add(-2*time.Hour)), invite(other.ID, p.at)
		join := func(project uuid.UUID) store.JoinToken {
			t.Helper()
			_, h, _ := secret.NewToken()
			tok, err := p.st.CreateJoinToken(p.ctx, org, h, nil, &store.TokenGrant{ProjectID: project, Level: "metrics"}, owner.ID, p.at.Add(time.Hour), p.at)
			if err != nil {
				t.Fatal(err)
			}
			return tok
		}
		join(proj.ID)
		join(other.ID)
		plan := func(project uuid.UUID) []byte {
			t.Helper()
			_, h, _ := secret.NewToken()
			if err := p.st.PutCatalogWriteConfirmation(p.ctx, h, store.CatalogWriteConfirmation{
				UserID: owner.ID, ProjectID: project, Action: "create", EntryName: "api", Body: json.RawMessage(`{}`),
				RequestHash: bytes.Repeat([]byte{2}, 32), IdempotencyKey: "k-" + p.tag, CreatedAt: p.at, ExpiresAt: p.at.Add(time.Minute),
			}); err != nil {
				t.Fatal(err)
			}
			return h
		}
		planMine, planOther := plan(proj.ID), plan(other.ID)
		dom, err := p.st.CreateOrgDomain(p.ctx, org, "prot"+p.tag+".com", strings.Repeat("t", 43), owner.ID, p.at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.PutDomainAssignments(p.ctx, org, dom.ID, []store.DomainAssignment{{ProjectID: proj.ID, Pattern: "*"}}); err != nil {
			t.Fatal(err)
		}
		routes := putPlan(p, store.EdgeConfirmation{UserID: owner.ID, Kind: store.EdgePlanRoutes, ProjectID: &proj.ID, EntryID: &web.ID})
		domPlan := putPlan(p, store.EdgeConfirmation{UserID: owner.ID, Kind: store.EdgePlanDomainDelete, OrgID: &org, DomainID: &dom.ID})

		if has, err := p.st.OrgHasProtectedProject(p.ctx, org); has || err != nil {
			t.Fatalf("org before %v %v", has, err)
		}
		// Links of the other projects count too: they lead into the organization.
		want := store.ProtectionRevokes{Invites: 2, JoinTokens: 1}
		if n, err := p.st.CountProtectionRevokes(p.ctx, proj.ID, p.at); n != want || err != nil {
			t.Fatalf("count %#v %v", n, err)
		}
		if c := p.protect(proj.ID, true); !c.Changed || c.Revoked != want || c.Ended != nil {
			t.Fatalf("on %#v", c)
		}
		if c := p.protect(proj.ID, true); c.Changed {
			t.Fatal("on twice")
		}
		if n, _ := p.st.CountProtectionRevokes(p.ctx, other.ID, p.at); n != (store.ProtectionRevokes{JoinTokens: 1}) {
			t.Fatalf("the other project's join token went too, or its invite link stayed: %#v", n)
		}
		for id, revoked := range map[uuid.UUID]bool{mine: true, spent: false} {
			list, _, err := p.st.ListInvites(p.ctx, proj.ID, 50, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, inv := range list {
				if inv.ID == id && (inv.RevokedAt != nil) != revoked {
					t.Fatalf("invite revoked %v", inv.RevokedAt)
				}
			}
		}
		links, _, err := p.st.ListInvites(p.ctx, other.ID, 50, nil)
		if err != nil || len(links) != 1 || links[0].ID != theirs || links[0].RevokedAt == nil {
			t.Fatalf("the other project's link %+v %v", links, err)
		}
		if c, _ := p.st.GetCatalogWriteConfirmation(p.ctx, planMine); c.UsedAt == nil {
			t.Fatal("plan not voided")
		}
		if c, _ := p.st.GetCatalogWriteConfirmation(p.ctx, planOther); c.UsedAt != nil {
			t.Fatal("the other project's plan was voided")
		}
		for _, h := range [][]byte{routes, domPlan} {
			if c, err := p.st.GetEdgeConfirmation(p.ctx, h); err != nil || c.UsedAt == nil {
				t.Fatalf("edge plan not voided %v", err)
			}
		}

		got, err := p.st.GetProject(p.ctx, proj.ID)
		if err != nil || !got.Protected {
			t.Fatalf("get %#v %v", got, err)
		}
		list, err := p.st.ListOrgProjects(p.ctx, org, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.Protected != (x.ID == proj.ID) {
				t.Fatalf("list %#v", x)
			}
		}
		if has, err := p.st.OrgHasProtectedProject(p.ctx, org); !has || err != nil {
			t.Fatalf("org after %v %v", has, err)
		}
		for id, n := range map[uuid.UUID]int{owner.ID: 1, admin.ID: 1, runner.ID: 1, orgAdmin.ID: 1, viewer.ID: 0} {
			if ps, err := p.st.ListChangeableProtected(p.ctx, id); err != nil || len(ps) != n {
				t.Fatalf("changeable %d, want %d, %v", len(ps), n, err)
			}
		}
		metrics := p.enroll(org, &store.TokenGrant{ProjectID: proj.ID, Level: "metrics"}, owner.ID, "prm")
		deploy := p.enroll(org, &store.TokenGrant{ProjectID: proj.ID, Level: "deploy"}, owner.ID, "prd")
		if ids, err := p.st.HostProtectedProjects(p.ctx, metrics.ID); err != nil || len(ids) != 0 {
			t.Fatalf("metrics host %v %v", ids, err)
		}
		if ids, err := p.st.HostProtectedProjects(p.ctx, deploy.ID); err != nil || len(ids) != 1 || ids[0] != proj.ID {
			t.Fatalf("deploy host %v %v", ids, err)
		}

		o, err := p.st.GetOrg(p.ctx, org)
		if err != nil {
			t.Fatal(err)
		}
		name := o.Slug
		if o.Handle != nil {
			name = *o.Handle
		}
		if f, err := p.st.FindProject(p.ctx, name, proj.Slug); err != nil || f.ID != proj.ID {
			t.Fatalf("find %#v %v", f, err)
		}
		if _, err := p.st.FindProject(p.ctx, "nope-"+p.tag, proj.Slug); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("find in the wrong organization %v", err)
		}
		if _, err := p.st.SetProjectProtected(p.ctx, uuid.New(), true, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("missing project %v", err)
		}
		if c := p.protect(proj.ID, false); !c.Changed || c.Revoked != (store.ProtectionRevokes{}) {
			t.Fatalf("off %#v", c)
		}
	})
}

// TestParityUnlock: create, replace, approve, one unlock per project, the
// 30 minutes, and every way an unlock ends. The unlock lives in the store,
// so it holds across a restart of the API.
func TestParityUnlock(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, other := p.user("ulo"), p.user("ulx")
		org := p.org(owner.ID)
		proj := p.project(org, owner.ID, "ulp")
		g, g2 := p.grant(owner.ID, "claude"), p.grant(owner.ID, "codex")
		if _, err := p.unlock(owner.ID, proj.ID, g.ID, p.at); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("not protected %v", err)
		}
		p.protect(proj.ID, true)
		create := func(grant uuid.UUID) []byte {
			t.Helper()
			h, err := p.unlock(owner.ID, proj.ID, grant, p.at)
			if err != nil {
				t.Fatal(err)
			}
			return h
		}
		state := func(h []byte, at time.Time) string {
			t.Helper()
			r, err := p.st.GetUnlockRequest(p.ctx, h)
			if err != nil {
				t.Fatal(err)
			}
			return r.StateAt(at)
		}
		none := func(at time.Time) {
			t.Helper()
			if r, err := p.st.OpenUnlock(p.ctx, proj.ID, at); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("open %#v %v", r, err)
			}
		}
		first, foreign := create(g.ID), create(g2.ID)
		second := create(g.ID)
		if state(first, p.at) != store.RequestExpired || state(second, p.at) != store.RequestPending || state(foreign, p.at) != store.RequestPending {
			t.Fatal("a new request replaces only the same connection's")
		}
		got, err := p.st.GetUnlockRequest(p.ctx, second)
		if err != nil || got.ClientName != "claude" || !got.ConnectedAt.Equal(p.at) || got.GrantRevoked || !bytes.Equal(got.Hash, second) || got.Reason != "release" {
			t.Fatalf("get %#v %v", got, err)
		}
		none(p.at)
		if _, err := p.st.ApproveUnlockRequest(p.ctx, second, other.ID, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("someone else %v", err)
		}
		if _, err := p.st.ApproveUnlockRequest(p.ctx, second, owner.ID, p.at.Add(store.UnlockRequestTTL)); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("after an hour %v", err)
		}
		r, err := p.st.ApproveUnlockRequest(p.ctx, second, owner.ID, p.at)
		if err != nil || r.UnlockUntil == nil || !r.UnlockUntil.Equal(p.at.Add(30*time.Minute)) {
			t.Fatalf("approve %#v %v", r, err)
		}
		if _, err := p.st.ApproveUnlockRequest(p.ctx, second, owner.ID, p.at); !errors.Is(err, store.ErrRequestUsed) {
			t.Fatalf("approve twice %v", err)
		}
		if o, err := p.st.OpenUnlock(p.ctx, proj.ID, p.at.Add(30*time.Minute-time.Microsecond)); err != nil || o.GrantID != g.ID || o.UserID != owner.ID {
			t.Fatalf("open %#v %v", o, err)
		}
		none(p.at.Add(30 * time.Minute))
		if state(second, p.at.Add(30*time.Minute)) != store.UnlockEnded {
			t.Fatal("ended after 30 minutes")
		}

		// A second approval takes over; the first one ends.
		if _, err := p.st.ApproveUnlockRequest(p.ctx, foreign, owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		if o, _ := p.st.OpenUnlock(p.ctx, proj.ID, p.at); o.GrantID != g2.ID || state(second, p.at) != store.UnlockEnded {
			t.Fatalf("one unlock per project: %#v", o)
		}
		if e, err := p.st.EndUnlock(p.ctx, proj.ID, p.at); err != nil || !bytes.Equal(e.Hash, foreign) || state(foreign, p.at) != store.UnlockEnded {
			t.Fatalf("lock now %#v %v", e, err)
		}
		if _, err := p.st.EndUnlock(p.ctx, proj.ID, p.at); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("lock twice %v", err)
		}

		approve := func(grant uuid.UUID) []byte {
			t.Helper()
			h := create(grant)
			if _, err := p.st.ApproveUnlockRequest(p.ctx, h, owner.ID, p.at); err != nil {
				t.Fatal(err)
			}
			return h
		}
		// Signing out everywhere ends the person's unlocks.
		approve(g.ID)
		if ended, err := p.st.EndUserUnlocks(p.ctx, other.ID, p.at); err != nil || len(ended) != 0 {
			t.Fatalf("other's %v %v", ended, err)
		}
		if ended, err := p.st.EndUserUnlocks(p.ctx, owner.ID, p.at); err != nil || len(ended) != 1 || ended[0].ProjectID != proj.ID {
			t.Fatalf("end user %v %v", ended, err)
		}
		none(p.at)
		// Switching protection ends it, and an unprotected project can not be unlocked.
		h := approve(g.ID)
		pending := create(g2.ID)
		if c := p.protect(proj.ID, false); c.Ended == nil || !bytes.Equal(c.Ended.Hash, h) {
			t.Fatalf("switch %#v", c)
		}
		if _, err := p.st.ApproveUnlockRequest(p.ctx, pending, owner.ID, p.at); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("approve on an unprotected project %v", err)
		}
		p.protect(proj.ID, true)
		none(p.at)
		// Removing the connection ends its unlock and its open requests.
		h = approve(g.ID)
		again := create(g.ID)
		if err := p.st.RevokeUserGrant(p.ctx, owner.ID, g.ID, p.at); err != nil {
			t.Fatal(err)
		}
		none(p.at)
		if state(h, p.at) != store.UnlockEnded || state(again, p.at) != store.RequestExpired {
			t.Fatal("a removed connection keeps its unlock")
		}
		if _, err := p.st.ApproveUnlockRequest(p.ctx, again, owner.ID, p.at); !errors.Is(err, store.ErrRequestExpired) {
			t.Fatalf("approve a removed connection %v", err)
		}
		d := create(g2.ID)
		if err := p.st.DeclineUnlockRequest(p.ctx, d, owner.ID, p.at); err != nil || state(d, p.at) != store.RequestDeclined {
			t.Fatalf("decline %v", err)
		}
		// Rows go a week after they expire; a deleted project hides its rows.
		if _, err := p.unlock(owner.ID, proj.ID, g2.ID, p.at.Add(store.UnlockRequestTTL+store.RequestKeep+time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.GetUnlockRequest(p.ctx, d); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("not pruned %v", err)
		}
	})
}

// TestParityProtectedRemovalHold: a person who can change a protected
// project waits 7 days, also when the project came after the request.
func TestParityProtectedRemovalHold(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner, late := p.user("rho"), p.user("rhl")
		org := p.org(owner.ID)
		proj := p.project(org, owner.ID, "rhp")
		p.protect(proj.ID, true)
		effective := func(id uuid.UUID, want time.Duration) {
			t.Helper()
			if r, err := p.st.GetPasskeyRemoval(p.ctx, id); err != nil || !r.EffectiveAt.Equal(p.at.Add(want)) {
				t.Fatalf("effective %v, want at + %v, %v", r.EffectiveAt.Sub(p.at), want, err)
			}
		}
		due := func(id uuid.UUID, after time.Duration, want int) {
			t.Helper()
			if got, err := p.st.ApplyPasskeyRemovals(p.ctx, p.at.Add(after), &id); err != nil || len(got) != want {
				t.Fatalf("applied %d after %v, want %d, %v", len(got), after, want, err)
			}
		}
		if r, created, err := p.st.RequestPasskeyRemoval(p.ctx, owner.ID, p.at); err != nil || !created || !r.EffectiveAt.Equal(p.at.Add(store.ProtectedRemovalHold)) {
			t.Fatalf("owner %#v %v", r, err)
		}
		// Turning protection off does not shorten a wait that began under it.
		p.protect(proj.ID, false)
		effective(owner.ID, store.ProtectedRemovalHold)
		if r, _, err := p.st.RequestPasskeyRemoval(p.ctx, late.ID, p.at); err != nil || !r.EffectiveAt.Equal(p.at.Add(store.PasskeyRemovalHold)) {
			t.Fatalf("late %#v %v", r, err)
		}
		p.protect(proj.ID, true)
		if _, err := seedMember(p.ctx, p.st, proj.ID, late.ID, "admin", owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		effective(late.ID, store.ProtectedRemovalHold)
		due(late.ID, store.PasskeyRemovalHold, 0)
		due(late.ID, store.ProtectedRemovalHold, 1)
		due(owner.ID, store.ProtectedRemovalHold-time.Second, 0)
		due(owner.ID, store.ProtectedRemovalHold, 1)
	})
}

// TestParityProtectionAudit: the rows of a project reach its owners only.
func TestParityProtectionAudit(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		orgOwner, owner, admin := p.user("pao"), p.user("pap"), p.user("paa")
		org := p.org(orgOwner.ID)
		if _, _, err := p.st.AddOrgMember(p.ctx, org, owner.ID, "member", orgOwner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		proj := p.project(org, owner.ID, "pap")
		if _, err := seedMember(p.ctx, p.st, proj.ID, admin.ID, "admin", owner.ID, p.at); err != nil {
			t.Fatal(err)
		}
		for i, r := range []struct{ action, decision string }{{"x.on", "allowed"}, {"x.on", "denied"}, {"x.other", "allowed"}, {"x.off", "allowed"}} {
			if err := p.st.InsertAudit(p.ctx, store.AuditRow{
				At: p.at.Add(time.Duration(i) * time.Second), Via: "system", OrgID: &org, ProjectID: &proj.ID, Action: r.action, Decision: r.decision,
			}); err != nil {
				t.Fatal(err)
			}
		}
		for id, want := range map[uuid.UUID]int{orgOwner.ID: 2, owner.ID: 2, admin.ID: 0} {
			rows, err := p.st.ListProtectionAudit(p.ctx, id, []string{"x.on", "x.off"}, p.at, 10)
			if err != nil || len(rows) != want {
				t.Fatalf("rows %d, want %d, %v", len(rows), want, err)
			}
			if want == 2 && (rows[0].Action != "x.off" || rows[0].ProjectID == nil || *rows[0].ProjectID != proj.ID) {
				t.Fatalf("newest first %#v", rows[0])
			}
		}
		if rows, _ := p.st.ListProtectionAudit(p.ctx, owner.ID, []string{"x.on"}, p.at.Add(time.Second), 10); len(rows) != 0 {
			t.Fatalf("since %v", rows)
		}
	})
}

// TestProtectionAsAPIRole runs every protection write as deploybot_api, the
// way the server and `deploybot-server unprotect` connect, so a missing
// grant fails here.
func TestProtectionAsAPIRole(t *testing.T) {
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
	t.Cleanup(d.Close)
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
	t.Cleanup(api.Close)
	var role string
	if err := api.pool.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "deploybot_api" {
		t.Fatalf("api login is %s %v", role, err)
	}
	p := parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:8]}
	owner := p.user("prapi")
	org := p.org(owner.ID)
	proj := p.project(org, owner.ID, "prapi")
	g := p.grant(owner.ID, "api-role")
	_, h, _ := secret.NewToken()
	if _, err := api.CreateInvite(ctx, proj.ID, h, "viewer", owner.ID, p.at.Add(time.Hour), p.at, 1); err != nil {
		t.Fatal(err)
	}
	if c := p.protect(proj.ID, true); !c.Changed || c.Revoked.Invites != 1 {
		t.Fatalf("on %#v", c)
	}
	mk := func() []byte {
		t.Helper()
		h, err := p.unlock(owner.ID, proj.ID, g.ID, p.at)
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		return h
	}
	mk() // replaced by the next
	if _, err := api.ApproveUnlockRequest(ctx, mk(), owner.ID, p.at); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if _, err := api.EndUnlock(ctx, proj.ID, p.at); err != nil {
		t.Fatalf("end: %v", err)
	}
	if err := api.DeclineUnlockRequest(ctx, mk(), owner.ID, p.at); err != nil {
		t.Fatalf("decline: %v", err)
	}
	if _, err := api.ApproveUnlockRequest(ctx, mk(), owner.ID, p.at); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if ended, err := api.EndUserUnlocks(ctx, owner.ID, p.at); err != nil || len(ended) != 1 {
		t.Fatalf("end user: %v %v", ended, err)
	}
	if _, _, err := api.RequestPasskeyRemoval(ctx, owner.ID, p.at); err != nil {
		t.Fatalf("removal: %v", err)
	}
	if _, err := api.ApplyPasskeyRemovals(ctx, p.at.Add(store.ProtectedRemovalHold), &owner.ID); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if c := p.protect(proj.ID, false); !c.Changed {
		t.Fatal("off")
	}
}
