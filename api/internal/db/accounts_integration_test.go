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
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/account"
	"github.com/more-than-code/product-kit/server/account/accounttest"
	"github.com/more-than-code/product-kit/server/session"
	"github.com/more-than-code/product-kit/server/token"
)

// Email accounts (api-v1 v1.84, migration 0051, DD xpmw).

const accountsMigration = "0051_email_accounts.sql"

func newTag() string { return strings.ReplaceAll(uuid.NewString(), "-", "")[:8] }

// taggedAccounts gives each contract fixture its own addresses and subjects:
// the contract reuses a@example.com, and a shared table cannot be emptied.
type taggedAccounts struct {
	account.Store
	tag string
}

func (s taggedAccounts) in(email string) string { return s.tag + "." + email }

func (s taggedAccounts) user(u *account.User, err error) (*account.User, error) {
	if u != nil {
		u.Email = strings.TrimPrefix(u.Email, s.tag+".")
	}
	return u, err
}

func (s taggedAccounts) link(l *account.Link, err error) (*account.Link, error) {
	if l != nil {
		l.Email = strings.TrimPrefix(l.Email, s.tag+".")
	}
	return l, err
}

func (s taggedAccounts) UserByEmail(ctx context.Context, email string) (*account.User, error) {
	return s.user(s.Store.UserByEmail(ctx, s.in(email)))
}

func (s taggedAccounts) UserByID(ctx context.Context, id string) (*account.User, error) {
	return s.user(s.Store.UserByID(ctx, id))
}

func (s taggedAccounts) UserByIdentity(ctx context.Context, provider, subject string) (*account.User, error) {
	return s.user(s.Store.UserByIdentity(ctx, provider, s.in(subject)))
}

func (s taggedAccounts) CreateUser(ctx context.Context, n account.NewUser) (string, bool, error) {
	n.Email = s.in(n.Email)
	if n.Identity != nil {
		n.Identity = &account.Identity{Provider: n.Identity.Provider, Subject: s.in(n.Identity.Subject)}
	}
	return s.Store.CreateUser(ctx, n)
}

func (s taggedAccounts) IssueLink(ctx context.Context, l account.NewLink) error {
	l.Email = s.in(l.Email)
	return s.Store.IssueLink(ctx, l)
}

func (s taggedAccounts) ConsumeLink(ctx context.Context, hash []byte, purposes []account.Purpose, now time.Time) (*account.Link, error) {
	return s.link(s.Store.ConsumeLink(ctx, hash, purposes, now))
}

func (s taggedAccounts) PeekLink(ctx context.Context, hash []byte, purpose account.Purpose, now time.Time) (*account.Link, error) {
	return s.link(s.Store.PeekLink(ctx, hash, purpose, now))
}

func (s taggedAccounts) ConfirmRegistration(ctx context.Context, userID, email string, pending *account.Pending) (bool, error) {
	return s.Store.ConfirmRegistration(ctx, userID, s.in(email), pending)
}

func (s taggedAccounts) ConfirmEmailChange(ctx context.Context, userID, newEmail, keep string) (account.EmailChange, error) {
	return s.Store.ConfirmEmailChange(ctx, userID, s.in(newEmail), keep)
}

func (s taggedAccounts) ResetPassword(ctx context.Context, userID, email, hash string) (bool, error) {
	return s.Store.ResetPassword(ctx, userID, s.in(email), hash)
}

func (s taggedAccounts) LinkIdentity(ctx context.Context, userID, provider, subject string) (account.IdentityLink, error) {
	return s.Store.LinkIdentity(ctx, userID, provider, s.in(subject))
}

// contractSessions is the two calls the contract makes on a session store.
type contractSessions struct {
	session.Store
	st store.Store
}

func (s contractSessions) Create(ctx context.Context, c session.Create) (string, error) {
	id, err := uuid.Parse(c.UserID)
	if err != nil {
		return "", err
	}
	row, err := s.st.CreateSession(ctx, id, c.TokenHash, store.KindConsole, c.ExpiresAt, c.CreatedAt)
	return row.ID.String(), err
}

func (s contractSessions) ByTokenHash(ctx context.Context, hash []byte) (*session.Session, error) {
	// The contract's own clock: its sessions run for an hour from there.
	row, _, err := s.st.GetSession(ctx, hash, time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC))
	if errors.Is(err, store.ErrUnauthorized) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &session.Session{ID: row.ID.String(), UserID: row.UserID.String()}, nil
}

func runAccountContract(t *testing.T, st store.Store) {
	accounttest.Run(t, func(*testing.T) accounttest.Fixture {
		return accounttest.Fixture{
			Store:    taggedAccounts{Store: st.Accounts(store.AccountHooks{}), tag: newTag()},
			Sessions: contractSessions{st: st},
			// Deploybot has no limit store of its own: package account uses the
			// kit's ratelimit.MemStore, which keeps one window per bucket and so
			// is not what this part of the contract checks. The kit's reference
			// store fills the slot, because an empty one skips a subtest.
			Limits: accounttest.NewMemStore(nil),
		}
	})
}

// TestAccountStoreContract runs the kit's own contract on both stores.
func TestAccountStoreContract(t *testing.T) {
	for name, st := range parityStores(t) {
		t.Run(name, func(t *testing.T) { runAccountContract(t, st) })
	}
}

// TestAccountsAsAPIRole runs the contract and the scenarios through a
// deploybot_api login, the way the server connects, so a missing grant fails.
func TestAccountsAsAPIRole(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DEPLOYBOT_TEST_DATABASE_URL is not set")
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
	t.Run("contract", func(t *testing.T) { runAccountContract(t, api) })
	for name, fn := range accountScenarios {
		t.Run(name, func(t *testing.T) {
			fn(parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
		})
	}
}

// TestParityAccounts runs what Deploybot adds to the kit's contract.
func TestParityAccounts(t *testing.T) {
	for name, fn := range accountScenarios {
		t.Run(name, func(t *testing.T) { runParity(t, fn) })
	}
}

var accountScenarios = map[string]func(parity){
	"proof":  proofScenario,
	"reset":  resetScenario,
	"google": googleScenario,
	"sweep":  sweepScenario,
	"audit":  accountAuditScenario,
}

func (p parity) email(name string) string { return name + "-" + p.tag + "@example.com" }

// signUp creates an account by email, proven or not.
func (p parity) signUp(acc account.Store, name string, verified bool) uuid.UUID {
	p.t.Helper()
	id, created, err := acc.CreateUser(p.ctx, account.NewUser{Email: p.email(name), Name: name, PasswordHash: "h", Verified: verified})
	if err != nil || !created {
		p.t.Fatalf("sign up %s: %v %v", name, created, err)
	}
	return uuid.MustParse(id)
}

func (p parity) orgCount(id uuid.UUID) int {
	p.t.Helper()
	orgs, err := p.st.ListUserOrgs(p.ctx, id)
	if err != nil {
		p.t.Fatal(err)
	}
	return len(orgs)
}

// proofScenario: an unproven sign-up is nobody to the rest of the product,
// and each way of proving it creates the personal org and calls the hook once.
func proofScenario(p parity) {
	t := p.t
	var proven []uuid.UUID
	acc := p.st.Accounts(store.AccountHooks{
		Now:      func() time.Time { return p.at },
		Verified: func(_ context.Context, id uuid.UUID) { proven = append(proven, id) },
	})
	for name, prove := range map[string]func(id uuid.UUID, email string) error{
		"link": func(id uuid.UUID, email string) error {
			ok, err := acc.ConfirmRegistration(p.ctx, id.String(), email, &account.Pending{PasswordHash: "mine", Name: "Mine"})
			if !ok {
				t.Error("link refused")
			}
			return err
		},
		"reset": func(id uuid.UUID, email string) error {
			_, err := acc.ResetPassword(p.ctx, id.String(), email, "mine")
			return err
		},
		"google": func(id uuid.UUID, _ string) error {
			_, err := acc.LinkIdentity(p.ctx, id.String(), "google", "proof-"+p.tag)
			return err
		},
	} {
		proven = nil
		id := p.signUp(acc, name, false)
		if _, err := p.st.UserByEmail(p.ctx, p.email(name)); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: an unproven address was found: %v", name, err)
		}
		if n := p.orgCount(id); n != 0 {
			t.Fatalf("%s: %d orgs before the proof", name, n)
		}
		if err := prove(id, p.email(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if u, err := p.st.UserByEmail(p.ctx, p.email(name)); err != nil || u.ID != id {
			t.Fatalf("%s: after the proof %+v %v", name, u, err)
		}
		if n := p.orgCount(id); n != 1 {
			t.Fatalf("%s: %d orgs after the proof", name, n)
		}
		if len(proven) != 1 || proven[0] != id {
			t.Fatalf("%s: hook ran for %v", name, proven)
		}
		// A second reset proves nothing new.
		if _, err := acc.ResetPassword(p.ctx, id.String(), p.email(name), "again"); err != nil {
			t.Fatal(err)
		}
		if len(proven) != 1 || p.orgCount(id) != 1 {
			t.Fatalf("%s: proven twice", name)
		}
	}
	// The personal org takes the name chosen on the link that proved it.
	id := p.signUp(acc, "named", false)
	if _, err := acc.ConfirmRegistration(p.ctx, id.String(), p.email("named"), &account.Pending{PasswordHash: "x", Name: "Zed"}); err != nil {
		t.Fatal(err)
	}
	orgs, err := p.st.ListUserOrgs(p.ctx, id)
	if err != nil || orgs[0].Name != store.PersonalOrgName("Zed", p.email("named")) || orgs[0].Role != store.OrgRoleOwner {
		t.Fatalf("org %+v %v", orgs, err)
	}
}

// resetScenario: a reset ends everything the old sign-in opened (D5) for this
// user only, and leaves passkeys.
func resetScenario(p parity) {
	t := p.t
	acc := p.st.Accounts(store.AccountHooks{Now: func() time.Time { return p.at }})
	client := "client-" + p.tag
	if err := p.st.PutOAuthClient(p.ctx, store.OAuthClient{
		ID: client, Name: "C", RedirectURIs: []string{"http://127.0.0.1/cb"}, GrantTypes: []string{"authorization_code"},
		ResponseTypes: []string{"code"}, AuthMethod: "none", Kind: "dynamic", CreatedAt: p.at,
	}); err != nil {
		t.Fatal(err)
	}
	type opened struct {
		id                               uuid.UUID
		code, device, spent, sess, inner []byte
		request                          string
	}
	open := func(name string) opened {
		o := opened{id: p.signUp(acc, name, true)}
		hash := func() []byte { return token.Hash(token.New("tst_")) }
		o.code, o.device, o.spent, o.sess, o.inner = hash(), hash(), hash(), hash(), hash()
		mk := func(id string, decided bool) {
			if err := p.st.InsertOAuthRequest(p.ctx, store.OAuthRequest{
				ID: id, ClientID: client, RedirectURI: "http://127.0.0.1/cb", Challenge: strings.Repeat("c", 43), Resource: "https://mcp.example.test",
				Scope: "s", CreatedAt: p.at, ExpiresAt: p.at.Add(time.Hour),
			}); err != nil {
				t.Fatal(err)
			}
			if !decided {
				return
			}
			if _, err := p.st.ApproveOAuth(p.ctx, store.ApproveCode{RequestID: id, UserID: o.id, At: p.at, CodeHash: o.code, CodeExpires: p.at.Add(time.Hour), RedirectHost: "127.0.0.1"}); err != nil {
				t.Fatal(err)
			}
		}
		o.request = name + "-req-" + p.tag
		mk(o.request, true)
		for _, d := range [][]byte{o.device, o.spent} {
			code := strings.ToUpper(newTag())
			if err := p.st.CreateDevice(p.ctx, store.Device{ID: uuid.New(), Hash: d, UserCode: code, ClientName: "cli", CreatedAt: p.at, ExpiresAt: p.at.Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
			if err := p.st.ApproveDevice(p.ctx, code, o.id, p.at); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.st.ConsumeDevice(p.ctx, o.spent, p.at); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.CreateSession(p.ctx, o.id, o.sess, store.KindConsole, p.at.Add(time.Hour), p.at); err != nil {
			t.Fatal(err)
		}
		if _, err := p.st.CreatePasskey(p.ctx, store.Passkey{UserID: o.id, CredentialID: hash(), PublicKey: []byte("k"), Name: "Phone", CreatedAt: p.at}); err != nil {
			t.Fatal(err)
		}
		return o
	}
	mine, theirs := open("mine"), open("theirs")

	// A link for an address the account no longer has changes nothing.
	if ok, err := acc.ResetPassword(p.ctx, mine.id.String(), p.email("old"), "new"); err != nil || ok {
		t.Fatalf("stale address %v %v", ok, err)
	}
	live := func(o opened) (grants, codes, requests, devices, sessions int) {
		t.Helper()
		g, err := p.st.ListUserGrants(p.ctx, o.id)
		if err != nil {
			t.Fatal(err)
		}
		n := func(err error) int {
			if err == nil {
				return 1
			}
			if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrUnauthorized) {
				t.Fatal(err)
			}
			return 0
		}
		_, codeErr := p.st.PeekOAuthCode(p.ctx, o.code)
		_, reqErr := p.st.GetOAuthRequest(p.ctx, o.request)
		_, devErr := p.st.DeviceByHash(p.ctx, o.device)
		_, _, sessErr := p.st.GetSession(p.ctx, o.sess, p.at)
		return len(g), n(codeErr), n(reqErr), n(devErr), n(sessErr)
	}
	want := func(o opened, all int) {
		t.Helper()
		g, c, r, d, s := live(o)
		if g != all || c != all || r != all || d != all || s != all {
			t.Fatalf("want %d of each: grants %d codes %d requests %d devices %d sessions %d", all, g, c, r, d, s)
		}
	}
	want(mine, 1)
	if ok, err := acc.ResetPassword(p.ctx, mine.id.String(), p.email("mine"), "new"); err != nil || !ok {
		t.Fatalf("reset %v %v", ok, err)
	}
	want(mine, 0)
	want(theirs, 1)
	if keys, err := p.st.ListPasskeys(p.ctx, mine.id); err != nil || len(keys) != 1 {
		t.Fatalf("passkeys %d %v", len(keys), err)
	}
	if _, err := p.st.DeviceByHash(p.ctx, mine.spent); err != nil {
		t.Fatalf("a redeemed device code went too: %v", err)
	}
}

// googleScenario: a Google sign-in updates the identity and the profile and
// never the account's address.
func googleScenario(p parity) {
	t := p.t
	u := p.user("gs")
	later := p.at.Add(time.Hour)
	got, err := p.st.RecordGoogleSignIn(p.ctx, u.ID, store.GoogleSignIn{Subject: "gs-" + p.tag, Email: "New-" + p.tag + "@Example.com", Name: "New name", At: later})
	if err != nil || got.Email != p.email("gs") || got.Name != "New name" {
		t.Fatalf("recorded %+v %v", got, err)
	}
	ids, err := p.st.ListIdentities(p.ctx, u.ID)
	if err != nil || len(ids) != 1 || ids[0].Email != "new-"+p.tag+"@example.com" {
		t.Fatalf("identities %+v %v", ids, err)
	}
	// An empty name keeps the old one.
	if got, err = p.st.RecordGoogleSignIn(p.ctx, u.ID, store.GoogleSignIn{Subject: "gs-" + p.tag, Email: p.email("gs"), At: later}); err != nil || got.Name != "New name" {
		t.Fatalf("empty name %+v %v", got, err)
	}
	if _, err := p.st.RecordGoogleSignIn(p.ctx, u.ID, store.GoogleSignIn{Subject: "someone-else", Email: p.email("gs"), At: later}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another subject %v", err)
	}
}

// sweepScenario: only old accounts that were never proven go.
func sweepScenario(p parity) {
	t := p.t
	at := p.at.AddDate(-20, 0, 0) // apart from every other test's rows
	acc := p.st.Accounts(store.AccountHooks{Now: func() time.Time { return at }})
	old, kept := p.signUp(acc, "old", false), p.signUp(acc, "proven", true)
	hash := token.Hash(token.New("tst_"))
	link := account.NewLink{UserID: old.String(), Purpose: account.PurposeVerify, TokenHash: hash, Email: p.email("old"), CreatedAt: at, ExpiresAt: at.Add(24 * time.Hour)}
	if err := acc.IssueLink(p.ctx, link); err != nil {
		t.Fatal(err)
	}
	stale := link
	stale.UserID, stale.TokenHash = kept.String(), token.Hash(token.New("tst_"))
	if err := acc.IssueLink(p.ctx, stale); err != nil {
		t.Fatal(err)
	}
	if n, err := p.st.SweepAccounts(p.ctx, at); err != nil || n != 0 {
		t.Fatalf("at the cutoff %d %v", n, err)
	}
	if n, err := p.st.SweepAccounts(p.ctx, at.Add(48*time.Hour)); err != nil || n != 1 {
		t.Fatalf("swept %d %v", n, err)
	}
	if u, err := acc.UserByID(p.ctx, old.String()); err != nil || u != nil {
		t.Fatalf("unproven left %+v %v", u, err)
	}
	if u, err := acc.UserByID(p.ctx, kept.String()); err != nil || u == nil {
		t.Fatalf("a proven account was swept: %v", err)
	}
	for _, h := range [][]byte{hash, stale.TokenHash} {
		if l, err := acc.PeekLink(p.ctx, h, account.PurposeVerify, at); err != nil || l != nil {
			t.Fatalf("link left %+v %v", l, err)
		}
	}
}

func accountAuditScenario(p parity) {
	t := p.t
	u, other := p.user("aa"), p.user("ab")
	for i, row := range []struct {
		who    uuid.UUID
		action string
	}{{u.ID, "account.password_reset"}, {u.ID, "auth.signin"}, {other.ID, "account.password_reset"}, {u.ID, "account.identity_linked"}} {
		if err := p.st.InsertAudit(p.ctx, store.AuditRow{At: p.at.Add(time.Duration(i) * time.Second), ActorUserID: &row.who, Via: "console", Action: row.action, Decision: "allowed", Detail: map[string]any{"n": i}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := p.st.ListAccountAudit(p.ctx, u.ID, p.at, 10)
	if err != nil || len(rows) != 2 || rows[0].Action != "account.identity_linked" || rows[1].Action != "account.password_reset" {
		t.Fatalf("rows %+v %v", rows, err)
	}
	if rows, err := p.st.ListAccountAudit(p.ctx, u.ID, p.at.Add(time.Second), 10); err != nil || len(rows) != 1 {
		t.Fatalf("since %d %v", len(rows), err)
	}
}

func TestAccountsMigrationFiles(t *testing.T) {
	const downName = "0051_email_accounts.down.sql"
	if !numberedSQL(accountsMigration) || numberedSQL(downName) {
		t.Fatal("0051 numbering")
	}
	down, err := migrations.FS.ReadFile(downName)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+accountsMigration+"'") {
		t.Fatal("the down script does not name its applied row")
	}
}

// TestAccountsMigration runs 0051 down over real rows and up again.
func TestAccountsMigration(t *testing.T) {
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DEPLOYBOT_TEST_DATABASE_URL is not set")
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
	assertAccountSchema(t, d, ctx, true)
	assertTablePrivs(t, d, ctx, "account_links", true, true, true, true, []string{
		"created_at", "email", "expires_at", "id", "pending_name", "pending_password_hash", "purpose", "token_hash", "used_at", "user_id",
	})

	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	acc := d.Accounts(store.AccountHooks{})
	unproven, byEmail := p.signUp(acc, "unproven", false), p.signUp(acc, "byemail", true)
	google := func(name, now string) uuid.UUID {
		u := p.user(name)
		if _, err := d.RecordGoogleSignIn(ctx, u.ID, store.GoogleSignIn{Subject: name + "-" + p.tag, Email: p.email(now), At: p.at.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	same := p.user("same").ID
	moved := google("moved", "moved-to")                             // free: the user takes it
	blocked := google("blocked", "byemail")                          // held by another user
	twinA, twinB := google("twina", "twin"), google("twinb", "twin") // two claim it

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.FS.ReadFile("0051_email_accounts.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0051 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+accountsMigration+`'`); err != nil {
		t.Fatal(err)
	}
	assertAccountSchema(t, d, ctx, false)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("migrate again: %v", err)
	}
	assertAccountSchema(t, d, ctx, true)

	if u, err := acc.UserByID(ctx, unproven.String()); err != nil || u != nil {
		t.Fatalf("a sign-up never confirmed came back proven: %+v %v", u, err)
	}
	for name, c := range map[string]struct {
		id    uuid.UUID
		email string
	}{
		"byemail": {byEmail, "byemail"}, "same": {same, "same"}, "moved": {moved, "moved-to"},
		"blocked": {blocked, "blocked"}, "twin a": {twinA, "twina"}, "twin b": {twinB, "twinb"},
	} {
		u, err := acc.UserByID(ctx, c.id.String())
		if err != nil || u == nil || u.Email != p.email(c.email) || !u.Verified || u.PasswordHash != "" {
			t.Fatalf("%s after the up: %+v %v", name, u, err)
		}
	}
	// A row inserted without the column, as an older API does after a
	// rollback, is unproven until its next Google sign-in.
	var verified bool
	older := uuid.New()
	if err := d.pool.QueryRow(ctx, `INSERT INTO app.users (id, email, name, avatar_url) VALUES ($1::uuid, $2, '', '') RETURNING email_verified`,
		older.String(), p.email("older")).Scan(&verified); err != nil || verified {
		t.Fatalf("default %v %v", verified, err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO app.user_identities (id, user_id, provider, provider_subject, email, email_verified, created_at, last_login_at)
VALUES ($1::uuid, $2::uuid, 'google', $3, $4, true, now(), now())`, uuid.NewString(), older.String(), "older-"+p.tag, p.email("older")); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		email string
		want  error
	}{{"elsewhere", store.ErrNotFound}, {"older", nil}} {
		if _, err := d.RecordGoogleSignIn(ctx, older, store.GoogleSignIn{Subject: "older-" + p.tag, Email: p.email(step.email), At: p.at}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.UserByEmail(ctx, p.email("older")); !errors.Is(err, step.want) {
			t.Fatalf("after Google said %s: %v", step.email, err)
		}
	}
}

func assertAccountSchema(t *testing.T, d *DB, ctx context.Context, applied bool) {
	t.Helper()
	var links, audit, sweep *string
	var columns int
	if err := d.pool.QueryRow(ctx, `
SELECT to_regclass('app.account_links')::text, to_regclass('app.audit_log_account_actor_idx')::text, to_regclass('app.users_unproven_idx')::text,
       (SELECT count(*) FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'users' AND column_name IN ('password_hash', 'email_verified'))`).
		Scan(&links, &audit, &sweep, &columns); err != nil {
		t.Fatal(err)
	}
	if applied != (links != nil) || applied != (audit != nil) || applied != (sweep != nil) || applied != (columns == 2) {
		t.Fatalf("0051 applied %v: %v %v %v %d", applied, links, audit, sweep, columns)
	}
}
