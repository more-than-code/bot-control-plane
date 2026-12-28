package db

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

// adoptScene is what a server older than api-v1 v1.126 left behind, with every
// case of the spec's "Migration 0078".
type adoptScene struct {
	t    *testing.T
	ctx  context.Context
	d    *DB
	tag  string
	at   time.Time
	user map[string]uuid.UUID
	org  map[string]uuid.UUID
}

func (s *adoptScene) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.d.pool.Exec(s.ctx, sql, args...); err != nil {
		s.t.Fatalf("%v: %s", err, sql)
	}
}

// person signs up: with a sign-up organization, as the older server made it.
func (s *adoptScene) person(name string) uuid.UUID {
	s.t.Helper()
	u, err := testuser.Google(s.ctx, s.d, testuser.Person{Subject: s.tag + name, Email: s.tag + name + "@example.com", Name: s.tag + name, At: s.at})
	if err != nil {
		s.t.Fatal(err)
	}
	s.user[name] = u.ID
	var id uuid.UUID
	if err := s.d.pool.QueryRow(s.ctx, `UPDATE app.orgs SET personal_of = NULL WHERE personal_of = $1 RETURNING id`, u.ID).Scan(&id); err != nil {
		s.t.Fatal(err)
	}
	s.org[name] = id
	return u.ID
}

func (s *adoptScene) member(org, user, role string) {
	s.t.Helper()
	s.exec(`INSERT INTO app.org_members (org_id, user_id, role, added_by, added_at) VALUES ($1, $2, $3, $2, $4)`, s.org[org], s.user[user], role, s.at)
}

// project makes a project in the organization with these roles ("name:role").
func (s *adoptScene) project(org, slug string, roles ...string) uuid.UUID {
	s.t.Helper()
	id := uuid.New()
	s.exec(`INSERT INTO app.projects (id, org_id, name, slug, created_by, created_at) VALUES ($1, $2, $3, $3, $5, $4)`, id, s.org[org], slug, s.at, s.user[org])
	for _, r := range roles {
		name, role, _ := strings.Cut(r, ":")
		s.exec(`INSERT INTO app.project_members (project_id, user_id, role, added_by, created_at) VALUES ($1, $2, $3, $2, $4)`, id, s.user[name], role, s.at)
	}
	return id
}

func (s *adoptScene) link(project uuid.UUID, by string) uuid.UUID {
	s.t.Helper()
	id, hash := uuid.New(), make([]byte, 32)
	copy(hash, id[:])
	s.exec(`INSERT INTO app.invites (id, project_id, token_hash, role, created_by, created_at, expires_at, max_uses)
VALUES ($1, $2, $3, 'viewer', $4, $5, now() + interval '1 day', 5)`, id, project, hash, s.user[by], s.at)
	return id
}

func (s *adoptScene) count(sql string, args ...any) int {
	s.t.Helper()
	var n int
	if err := s.d.pool.QueryRow(s.ctx, sql, args...).Scan(&n); err != nil {
		s.t.Fatalf("%v: %s", err, sql)
	}
	return n
}

const demoSlugs = `^demo-s(0[1-9]|1[0-2])$`

func newAdoptScene(t *testing.T, ctx context.Context, d *DB) *adoptScene {
	t.Helper()
	s := &adoptScene{t: t, ctx: ctx, d: d, tag: "a" + uuid.NewString()[:6] + "-", at: time.Now().UTC().Truncate(time.Microsecond),
		user: map[string]uuid.UUID{}, org: map[string]uuid.UUID{}}
	for _, n := range []string{"alone", "boss", "lead", "guest", "removed", "renamed", "handle", "linked", "giver", "taker", "deleter", "nowhere", "demoboss", "demo", "marked", "unconfirmed"} {
		s.person(n)
	}
	s.project("alone", s.tag+"own", "alone:owner")

	// boss shares: guest and removed are only on projects.
	s.member("boss", "lead", "member")
	p := s.project("boss", s.tag+"shared", "boss:owner", "lead:admin", "guest:viewer", "removed:admin")
	s.project("boss", s.tag+"second", "guest:owner")
	s.link(p, "lead")
	s.link(p, "guest")
	s.link(p, "boss")
	s.exec(`INSERT INTO app.audit_log (actor_user_id, via, action, decision, detail, org_id) VALUES ($1, 'console', 'org_member.remove', 'allowed', jsonb_build_object('user_id', $2::text), $3)`,
		s.user["boss"], s.user["removed"].String(), s.org["boss"])

	s.exec(`UPDATE app.orgs SET name = 'Acme' WHERE id = $1`, s.org["renamed"])
	s.exec(`INSERT INTO app.org_handles (name, org_id, current, taken_at) VALUES ($1, $2, true, $3)`, s.tag+"named", s.org["handle"], s.at)
	s.link(s.project("linked", s.tag+"linked", "linked:owner"), "linked")
	// giver handed the organization to taker and left.
	s.exec(`DELETE FROM app.org_members WHERE org_id = $1`, s.org["giver"])
	s.member("giver", "taker", "owner")
	s.exec(`UPDATE app.orgs SET deleted_at = $2 WHERE id = $1`, s.org["deleter"], s.at)
	s.exec(`DELETE FROM app.org_members WHERE org_id = $1`, s.org["nowhere"])
	s.exec(`UPDATE app.orgs SET deleted_at = $2 WHERE id = $1`, s.org["nowhere"], s.at)
	s.exec(`UPDATE app.users SET email_verified = false WHERE id = $1`, s.user["unconfirmed"])
	s.exec(`UPDATE app.orgs SET deleted_at = $2 WHERE id = $1`, s.org["unconfirmed"], s.at)

	// A mark the operator set on another project counts like the demo's.
	s.exec(`UPDATE app.project_members SET outside = true WHERE project_id = $1 AND user_id = $2`, s.project("boss", s.tag+"marked", "boss:owner", "marked:viewer"), s.user["marked"])

	// The demo account is admin of all twelve and in no organization of theirs.
	s.exec(`UPDATE app.projects SET slug = slug || '-' || left(id::text, 8) WHERE slug ~ $1`, demoSlugs)
	for _, n := range []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10", "11", "12"} {
		s.project("demoboss", "demo-s"+n, "demoboss:owner", "demo:admin")
	}
	// What other tests left has accounts already, which an older server's data has not.
	s.exec(`UPDATE app.orgs SET personal_of = NULL WHERE personal_of IS NOT NULL`)
	s.exec(`DELETE FROM app.org_adoption`)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := d.pool.Exec(ctx, `UPDATE app.projects SET slug = slug || '-' || left(id::text, 8) WHERE slug ~ $1`, demoSlugs)
		if err != nil {
			t.Error(err)
		}
	})
	return s
}

func (s *adoptScene) markDemo() {
	s.exec(`UPDATE app.project_members m SET outside = true FROM app.projects p WHERE p.id = m.project_id AND p.slug ~ $1 AND m.user_id = $2`, demoSlugs, s.user["demo"])
}

// reach is who opens which project with which rights by the older server's
// rule: a project role, or owner or admin of the organization.
func (s *adoptScene) reach() []string {
	s.t.Helper()
	rows, err := s.d.pool.Query(s.ctx, `
SELECT x.user_id::text || ' ' || x.project_id::text FROM (
    SELECT m.user_id, m.project_id FROM app.project_members m JOIN app.projects p ON p.id = m.project_id AND p.deleted_at IS NULL
    UNION SELECT c.user_id, p.id FROM app.org_members c JOIN app.projects p ON p.org_id = c.org_id AND p.deleted_at IS NULL
    WHERE c.role IN ('owner', 'admin')
) x WHERE x.user_id = ANY($1) ORDER BY 1`, s.people())
	if err != nil {
		s.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *adoptScene) people() []uuid.UUID {
	var out []uuid.UUID
	for _, id := range s.user {
		out = append(out, id)
	}
	return out
}

// reachNow is the same by the new server's rule, asked of the store.
func (s *adoptScene) reachNow(st store.Store) []string {
	s.t.Helper()
	var out []string
	for _, id := range s.people() {
		list, _, err := st.ListVisibleProjects(s.ctx, id, nil, 200, nil)
		if err != nil {
			s.t.Fatal(err)
		}
		for _, p := range list {
			out = append(out, id.String()+" "+p.ID.String())
		}
	}
	slices.Sort(out)
	return out
}

type listLine struct{ step, what, who, org, detail string }

func runHandFile(t *testing.T, ctx context.Context, d *DB, name string) (lines []listLine) {
	t.Helper()
	body, err := os.ReadFile("../../migrations/hand/" + name)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	results, err := conn.Conn().PgConn().Exec(ctx, string(body)).ReadAll()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for _, r := range results {
		for _, row := range r.Rows {
			lines = append(lines, listLine{string(row[0]), string(row[1]), string(row[2]), string(row[3]), string(row[4])})
		}
	}
	return lines
}

func listCount(lines []listLine, step string) (n int) {
	for _, l := range lines {
		if l.step == step {
			n++
		}
	}
	return n
}

// TestAdoptionListAgrees: the list that Joe sees says what the first start
// does, and the first start does what the spec says, as deploybot_api.
func TestAdoptionListAgrees(t *testing.T) {
	ctx, d, api := reportStores(t)
	s := newAdoptScene(t, ctx, d)
	before := s.reach()
	// Before the marks exist the list finds the demo account by itself.
	unmarked := runHandFile(t, ctx, d, "0078_personal_spaces_list.sql")
	s.markDemo()
	list := runHandFile(t, ctx, d, "0078_personal_spaces_list.sql")
	if !slices.Equal(unmarked, list) {
		t.Fatal("the list differs before and after migration 0078")
	}
	mine := map[string]string{}
	for _, l := range list {
		if strings.Contains(l.what+l.who+l.org+l.detail, "@") {
			t.Fatalf("an email address in the list: %+v", l)
		}
		if who, ok := strings.CutPrefix(l.who, s.tag); ok && l.step != "0" {
			mine[l.step+" "+who] += l.what + ": " + strings.ReplaceAll(l.detail, s.tag, "") + ";"
		}
	}
	for key, want := range map[string]string{
		"1 demo": "stays outside: projects: 12;", "1 marked": "stays outside: projects: 1;", "2 marked": "", "2 guest": "joins: second (owner), shared (viewer);",
		"2 removed": "joins, was removed before: shared (admin);", "2 demo": "", "2 lead": "",
		"3 lead": "invite link ends: shared (viewer);", "3 guest": "invite link ends: shared (viewer);", "3 boss": "", "3 linked": "",
		"4 alone": "becomes the account: ;", "4 guest": "becomes the account: ;", "4 boss": "", "4 giver": "", "4 deleter": "",
		"5 boss": "gets a new, empty account: ;", "5 giver": "gets a new, empty account: ;", "5 nowhere": "gets a new, empty account: ;", "5 deleter": "gets a new, empty account: ;", "5 alone": "", "5 unconfirmed": "", "4 unconfirmed": "",
		"6 boss": "stays an organization: has other people, has an open invite link;", "6 renamed": "stays an organization: was renamed;",
		"6 handle": "stays an organization: has a unique name;", "6 linked": "stays an organization: has an open invite link;",
		"6 giver": "stays an organization: has another owner, has other people;",
	} {
		if mine[key] != want {
			t.Errorf("list %s = %q, want %q", key, mine[key], want)
		}
	}

	// Without the yes nothing changes, and the counts are the list's.
	want := store.Adoption{Joined: listCount(list, "2"), Links: listCount(list, "3"), Marked: listCount(list, "4"), Opened: listCount(list, "5")}
	got, err := api.AdoptAccounts(ctx, false, s.at)
	if !errors.Is(err, store.ErrAdoptionNeedsYes) || got != want {
		t.Fatalf("unapproved: %+v, %v, want %+v", got, err, want)
	}
	if again := runHandFile(t, ctx, d, "0078_personal_spaces_list.sql"); !slices.Equal(again, list) {
		t.Fatal("the refused start changed something")
	}
	// A failure in the last step changes nothing either.
	s.exec(`ALTER TABLE app.org_adoption ADD CONSTRAINT test_no_done CHECK (kind <> 'done') NOT VALID`)
	_, err = api.AdoptAccounts(ctx, true, s.at)
	s.exec(`ALTER TABLE app.org_adoption DROP CONSTRAINT test_no_done`)
	if err == nil {
		t.Fatal("the broken start succeeded")
	}
	if again := runHandFile(t, ctx, d, "0078_personal_spaces_list.sql"); !slices.Equal(again, list) {
		t.Fatal("the failed start changed something")
	}

	// Two servers start at once: one of them does it.
	var wg sync.WaitGroup
	both := make([]store.Adoption, 2)
	errs := make([]error, 2)
	for i := range both {
		wg.Go(func() { both[i], errs[i] = api.AdoptAccounts(ctx, true, s.at) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if both[1].Ran {
		both[0], both[1] = both[1], both[0]
	}
	want.Ran = true
	if both[0] != want || both[1] != (store.Adoption{}) {
		t.Fatalf("two starts: %+v and %+v, want %+v and nothing", both[0], both[1], want)
	}
	if left := runHandFile(t, ctx, d, "0078_personal_spaces_list.sql"); listCount(left, "2") != 0 || listCount(left, "3") != 0 || listCount(left, "1") != listCount(list, "1") {
		t.Fatalf("after the start the list still has %d to join, %d links, %d outside", listCount(left, "2"), listCount(left, "3"), listCount(left, "1"))
	}
	if now := s.reachNow(api); !slices.Equal(now, before) {
		t.Fatalf("who opens what changed:\nbefore %v\nafter  %v", before, now)
	}
	for name, id := range s.user {
		n := 1
		if name == "unconfirmed" {
			n = 0
		}
		if got := s.count(`SELECT count(*) FROM app.orgs WHERE personal_of = $1 AND deleted_at IS NULL`, id); got != n {
			t.Errorf("%s has %d accounts, want %d", name, got, n)
		}
	}
	if role, err := api.OrgRole(ctx, s.org["boss"], s.user["guest"]); err != nil || role != store.OrgRoleMember {
		t.Fatalf("guest in the organization: %q, %v", role, err)
	}
	if _, err := api.OrgRole(ctx, s.org["demoboss"], s.user["demo"]); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the demo account joined: %v", err)
	}

	// What demo/deploybot.go checkAccount asks of the demo account at its start.
	seats, _, err := api.ListVisibleProjects(ctx, s.user["demo"], nil, 200, nil)
	if err != nil || len(seats) != 12 {
		t.Fatalf("the demo account has %d projects, %v", len(seats), err)
	}
	orgs, err := api.ListUserOrgs(ctx, s.user["demo"])
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range seats {
		if p.Role != "admin" || p.Via != store.ViaMember || slices.ContainsFunc(orgs, func(o store.Org) bool { return o.ID == p.OrgID }) {
			t.Fatalf("the demo account on %s: %s via %s", p.Slug, p.Role, p.Via)
		}
	}

	// The emails: each half once.
	mails := func() (out []store.AdoptionMail) {
		all, err := api.ListAdoptionMails(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range all {
			if m.OrgID == s.org["boss"] {
				out = append(out, m)
			}
		}
		return out
	}
	list2 := mails()
	if len(list2) != 2 || list2[0].UserID != s.user["guest"] || list2[0].Returned || !list2[1].Returned || list2[0].OwnerID != s.user["boss"] ||
		!slices.Equal(list2[0].Projects, []string{s.tag + "second", s.tag + "shared"}) {
		t.Fatalf("emails %+v", list2)
	}
	for _, m := range list2 {
		for _, owner := range []bool{false, true} {
			if err := api.MarkAdoptionMail(ctx, m.OrgID, m.UserID, owner, s.at); err != nil {
				t.Fatal(err)
			}
		}
	}
	if left := mails(); len(left) != 0 {
		t.Fatalf("emails left %+v", left)
	}

	// Undo keeps whoever was raised since, and the next start emails nobody twice.
	s.exec(`UPDATE app.org_members SET role = 'admin' WHERE org_id = $1 AND user_id = $2`, s.org["boss"], s.user["removed"])
	before = s.reach()
	runHandFile(t, ctx, d, "0078_personal_spaces_undo.sql")
	if n := s.count(`SELECT count(*) FROM app.org_members WHERE org_id = $1 AND user_id = ANY($2)`, s.org["boss"], []uuid.UUID{s.user["guest"], s.user["removed"], s.user["lead"]}); n != 2 {
		t.Fatalf("after the undo %d of guest, removed and lead are members, want 2", n)
	}
	if !slices.Equal(s.reach(), before) {
		t.Fatal("the undo changed who opens what")
	}
	if got, err := api.AdoptAccounts(ctx, true, s.at); err != nil || !got.Ran || got.Joined < 1 || got.Marked+got.Opened != 0 {
		t.Fatalf("start after the undo: %+v, %v", got, err)
	}
	if left := mails(); len(left) != 0 {
		t.Fatalf("somebody gets a second email: %+v", left)
	}
}

// TestPeopleMigrationUpDownUp runs 0078 on an older server's data.
func TestPeopleMigrationUpDownUp(t *testing.T) {
	ctx, d, api := reportStores(t)
	url := os.Getenv("DEPLOYBOT_TEST_DATABASE_URL")
	s := newAdoptScene(t, ctx, d)
	down := func() {
		t.Helper()
		conn, err := pgx.Connect(ctx, url)
		if err != nil {
			t.Fatal("connect failed")
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, `SET ROLE deploybot_owner`); err != nil {
			t.Fatal(err)
		}
		dropPeopleSchema(t, ctx, conn)
	}
	up := func() {
		t.Helper()
		if err := Migrate(ctx, url); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		d.pool.Reset()
		api.pool.Reset()
	}
	t.Cleanup(func() {
		if err := Migrate(context.Background(), url); err != nil {
			t.Error(err)
		}
	})
	before := s.reach()
	outside := func() int {
		return s.count(`SELECT count(*) FROM app.project_members m JOIN app.projects p ON p.id = m.project_id WHERE m.outside AND p.slug ~ $1`, demoSlugs)
	}
	mayWrite := func(column string) (ok bool) {
		t.Helper()
		if err := d.pool.QueryRow(ctx, `SELECT has_column_privilege('deploybot_api', 'app.project_members', $1, 'UPDATE')`, column).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for round := range 2 {
		down()
		d.pool.Reset()
		if !mayWrite("project_id") {
			t.Fatal("the down file did not give the table rights back")
		}
		up()
		if n := outside(); n != 12 {
			t.Fatalf("round %d: %d roles marked outside, want 12", round, n)
		}
		if mayWrite("outside") || mayWrite("project_id") || !mayWrite("role") {
			t.Fatal("deploybot_api may write more or less than role")
		}
		if n := s.count(`SELECT count(*) FROM app.project_members WHERE outside AND user_id <> $1`, s.user["demo"]); n != 0 {
			t.Fatalf("%d other roles marked", n)
		}
		if _, err := api.AdoptAccounts(ctx, true, s.at); err != nil {
			t.Fatalf("round %d: start: %v", round, err)
		}
		if now := s.reachNow(api); !slices.Equal(now, before) {
			t.Fatalf("round %d: who opens what changed", round)
		}
	}
	// nowhere's first new account was empty, so the down file ended it.
	if n := s.count(`SELECT count(*) FROM app.orgs WHERE created_by = $1 AND deleted_at IS NOT NULL`, s.user["nowhere"]); n != 2 {
		t.Fatalf("nowhere has %d ended organizations, want the old one and the first account", n)
	}
	// eleven of twelve is not the demo account.
	s.exec(`DELETE FROM app.project_members m USING app.projects p WHERE p.id = m.project_id AND p.slug = 'demo-s12' AND m.user_id = $1`, s.user["demo"])
	down()
	up()
	if n := outside(); n != 0 {
		t.Fatalf("%d roles marked for a person on eleven projects", n)
	}
}
