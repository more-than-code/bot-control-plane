package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	account "github.com/more-than-code/product-kit/server/account"
)

// A person's own name and picture (api-v1 v1.123, migration 0076).

const (
	profileMigration     = "0076_user_profile.sql"
	profileMigrationDown = "0076_user_profile.down.sql"
)

func TestProfileMigrationText(t *testing.T) {
	if !numberedSQL(profileMigration) || numberedSQL(profileMigrationDown) {
		t.Fatal("0076 numbering")
	}
	body, err := migrations.FS.ReadFile(profileMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	// The columns, the table, the revoke and the grant.
	if stmts := splitSQL(string(body)); len(stmts) != 4 {
		t.Fatalf("0076 splits into %d statements, want 4", len(stmts))
	}
	down, err := migrations.FS.ReadFile(profileMigrationDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+profileMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

func TestParityProfile(t *testing.T) { runParity(t, profileScenario) }

// TestProfileAsAPIRole runs the scenario with the grants the API has, and
// what only Postgres shows: disabling and deleting the account.
func TestProfileAsAPIRole(t *testing.T) {
	ctx, owner, api := reportStores(t)
	p := parity{t: t, st: api, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	profileScenario(p)

	u := p.user("gone")
	if err := api.PutAvatar(ctx, u.ID, avatarTest("a"), p.at); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{`UPDATE app.users SET disabled_at = now() WHERE id = $1::uuid`, `UPDATE app.users SET disabled_at = NULL WHERE id = $1::uuid`} {
		if _, err := owner.pool.Exec(ctx, step, u.ID.String()); err != nil {
			t.Fatal(err)
		}
		_, err := api.GetAvatar(ctx, u.ID)
		if disabled := strings.Contains(step, "now()"); disabled != errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s: %v", step, err)
		}
	}
	var rule string
	if err := owner.pool.QueryRow(ctx, `SELECT confdeltype::text FROM pg_constraint WHERE conname = 'user_avatars_user_fk'`).Scan(&rule); err != nil || rule != "c" {
		t.Fatalf("on delete %q %v", rule, err)
	}
	for what, a := range map[string]store.Avatar{
		"an SVG":    {ContentType: "image/svg+xml", Data: []byte("x"), Version: "0123456789abcdef"},
		"too large": {ContentType: "image/png", Data: make([]byte, 256<<10+1), Version: "0123456789abcdef"},
	} {
		if err := api.PutAvatar(ctx, u.ID, a, p.at); err == nil {
			t.Fatalf("the table took %s", what)
		}
	}
	// A refused picture leaves the old one and its address.
	if got, err := api.GetUser(ctx, u.ID); err != nil || got.AvatarURL != store.AvatarPath(u.ID, avatarTest("a").Version) {
		t.Fatalf("%q %v", got.AvatarURL, err)
	}
}

func avatarTest(digit string) store.Avatar {
	return store.Avatar{ContentType: "image/png", Data: []byte("picture " + digit), Version: strings.Repeat(digit, 16)}
}

func profileScenario(p parity) {
	t := p.t
	u, other := p.user("prof"), p.user("profo")
	subject, email := "", ""
	idents, err := p.st.ListIdentities(p.ctx, u.ID)
	if err != nil || len(idents) != 1 {
		t.Fatalf("identities %v %v", idents, err)
	}
	subject, email = idents[0].ProviderSubject, idents[0].Email
	signIn := func(name, picture string) {
		t.Helper()
		got, err := p.st.RecordSignIn(p.ctx, u.ID, account.Identity{Provider: idents[0].Provider, Subject: subject, Email: email, Name: name, Picture: picture, EmailVerified: true}, p.at)
		if err != nil {
			t.Fatal(err)
		}
		if now, err := p.st.GetUser(p.ctx, u.ID); err != nil || now.Name != got.Name || now.AvatarURL != got.AvatarURL {
			t.Fatalf("sign-in answered %+v, stored %+v %v", got, now, err)
		}
	}
	want := func(what, name, picture string) {
		t.Helper()
		got, err := p.st.GetUser(p.ctx, u.ID)
		if err != nil || got.Name != name || got.AvatarURL != picture {
			t.Fatalf("%s: %q %q %v, want %q %q", what, got.Name, got.AvatarURL, err, name, picture)
		}
		org := p.org(u.ID)
		members, _, err := p.st.ListOrgMembers(p.ctx, org, 10, nil)
		if err != nil || len(members) != 1 || members[0].Name != name || members[0].AvatarURL == nil || *members[0].AvatarURL != picture {
			t.Fatalf("%s: org members %+v %v", what, members, err)
		}
	}
	signIn("Google Name", "https://pic.example/1")
	want("never edited", "Google Name", "https://pic.example/1")
	if _, err := p.st.GetAvatar(p.ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no upload: %v", err)
	}

	got, err := p.st.SetUserName(p.ctx, u.ID, "Mine", p.at)
	if err != nil || got.Name != "Mine" || got.ID != u.ID || got.AvatarURL != "https://pic.example/1" {
		t.Fatalf("name %+v %v", got, err)
	}
	signIn("Google Name", "https://pic.example/2")
	want("name edited", "Mine", "https://pic.example/2")

	for _, digit := range []string{"a", "b"} {
		if err := p.st.PutAvatar(p.ctx, u.ID, avatarTest(digit), p.at); err != nil {
			t.Fatal(err)
		}
		signIn("Google Name", "https://pic.example/3")
		want("uploaded "+digit, "Mine", store.AvatarPath(u.ID, avatarTest(digit).Version))
		if a, err := p.st.GetAvatar(p.ctx, u.ID); err != nil || string(a.Data) != "picture "+digit || a.ContentType != "image/png" || a.Version != avatarTest(digit).Version {
			t.Fatalf("picture %+v %v", a, err)
		}
	}
	for range 2 { // the second finds nothing to remove
		if err := p.st.DeleteAvatar(p.ctx, u.ID, p.at); err != nil {
			t.Fatal(err)
		}
		signIn("Google Name", "https://pic.example/4")
		want("removed", "Mine", "")
	}
	if got, err := p.st.GetUser(p.ctx, other.ID); err != nil || got.Name != other.Name || got.AvatarURL != other.AvatarURL {
		t.Fatalf("somebody else changed: %+v %v", got, err)
	}
	none := uuid.New()
	_, err = p.st.SetUserName(p.ctx, none, "x", p.at)
	for _, err := range []error{err, p.st.PutAvatar(p.ctx, none, avatarTest("a"), p.at), p.st.DeleteAvatar(p.ctx, none, p.at)} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("no account: %v", err)
		}
	}
	ownActionsScenario(p, u, other)
}

func ownActionsScenario(p parity, u, other store.User) {
	t := p.t
	pr := p.project(p.org(u.ID), u.ID, "act")
	noon := p.at.Truncate(24 * time.Hour).Add(12 * time.Hour)
	code := "forbidden"
	for _, r := range []store.AuditRow{
		{At: noon, ActorUserID: &u.ID, ProjectID: &pr.ID, Via: "mcp", Action: "catalog.deploy", Decision: "allowed"},
		{At: noon, ActorUserID: &u.ID, ProjectID: &pr.ID, Via: "mcp", Action: "catalog.deploy", Decision: "allowed"},
		{At: noon, ActorUserID: &u.ID, ProjectID: &pr.ID, Via: "mcp", Action: "catalog.deploy", Decision: "allowed", Detail: map[string]any{"late": true}},
		{At: noon, ActorUserID: &u.ID, Via: "console", Action: "catalog.deploy", Decision: "allowed"},
		{At: noon, ActorUserID: &u.ID, ProjectID: &pr.ID, Via: "mcp", Action: "catalog.deploy", Decision: "denied", ErrorCode: &code},
		{At: noon, ActorUserID: &other.ID, ProjectID: &pr.ID, Via: "mcp", Action: "catalog.deploy", Decision: "allowed"},
		{At: noon.AddDate(0, 0, -1), ActorUserID: &u.ID, Via: "console", Action: "auth.signin", Decision: "allowed"},
		{At: noon.AddDate(0, 0, -3), ActorUserID: &u.ID, Via: "console", Action: "auth.signin", Decision: "allowed"},
	} {
		if err := p.st.InsertAudit(p.ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := p.st.OwnActions(p.ctx, u.ID, noon.AddDate(0, 0, -2))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, r := range rows {
		project := "-"
		if r.ProjectID != nil {
			project = fmt.Sprint(*r.ProjectID == pr.ID)
		}
		got = append(got, fmt.Sprintf("%d %s %s %s %d", int(noon.Sub(r.Day).Hours()/24), r.Action, r.Via, project, r.Count))
	}
	if s := strings.Join(got, "; "); s != "0 catalog.deploy console - 1; 0 catalog.deploy mcp true 2; 1 auth.signin console - 1" {
		t.Fatalf("own actions %s", s)
	}
}

// TestProfileMigration runs 0076 up, down and up again on a test database.
func TestProfileMigration(t *testing.T) {
	ctx, d, _ := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Errorf("restore 0076: %v", err)
		}
	})
	columns := []string{"user_id", "content_type", "image", "version", "updated_at"}
	assertTablePrivs(t, d, ctx, "user_avatars", true, true, true, true, columns)
	p := parity{t: t, st: d, ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()}
	u := p.user("down")
	if _, err := d.SetUserName(ctx, u.ID, "Kept", p.at); err != nil {
		t.Fatal(err)
	}
	if err := d.PutAvatar(ctx, u.ID, avatarTest("a"), p.at); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal("connect failed")
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.FS.ReadFile(profileMigrationDown)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.PgConn().Exec(ctx, string(body)).ReadAll(); err != nil {
		t.Fatalf("0076 down: %v", err)
	}
	if _, err := conn.Exec(ctx, `DELETE FROM app.schema_migrations WHERE name = '`+profileMigration+`'`); err != nil {
		t.Fatal(err)
	}
	var table *string
	var left int
	if err := conn.QueryRow(ctx, `
SELECT to_regclass('app.user_avatars')::text,
       (SELECT count(*)::int FROM information_schema.columns WHERE table_schema = 'app' AND table_name = 'users' AND column_name LIKE '%\_edited\_at')
`).Scan(&table, &left); err != nil || table != nil || left != 0 {
		t.Fatalf("after down: %v %d %v", table, left, err)
	}
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	assertTablePrivs(t, d, ctx, "user_avatars", true, true, true, true, columns)
	if got, err := d.GetUser(ctx, u.ID); err != nil || got.Name != "Kept" || got.AvatarURL != "" {
		t.Fatalf("after up again: %+v %v", got, err)
	}
}
