package db

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/api/migrations"
	"github.com/more-than-code/product-kit/server/owner"
)

// How far each user got (api-v1 v1.113, migration 0069, DD 81zt).

const (
	activityMigration = "0069_user_activity.sql"
	activityDown      = "0069_user_activity.down.sql"
)

func TestParityUserActivity(t *testing.T) {
	runParity(t, checkUserActivity)
}

// TestUserActivityAsAPIRole runs the reads as deploybot_api, on the real
// grants.
func TestUserActivityAsAPIRole(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	openCopyTestDB(t, ctx)
	checkUserActivity(parity{t: t, st: openUsersAPIRole(t, ctx), ctx: ctx, at: time.Now().UTC().Truncate(time.Microsecond), tag: newTag()})
}

func checkUserActivity(p parity) {
	t := p.t
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mira, mate := p.user("mira"), p.user("mate")
	since, daysSince := p.at.Add(-14*24*time.Hour), p.at.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
	read := func(id uuid.UUID) store.UserActivity {
		t.Helper()
		a, err := p.st.UserActivity(p.ctx, id, p.at, since, daysSince)
		must(err)
		// The list says the same of the same account.
		list, _, err := p.st.ListUsers(p.ctx, p.at, since, owner.ListMax)
		must(err)
		for _, u := range list {
			if u.ID == id && !reflect.DeepEqual(u, a.User) {
				t.Fatalf("list %+v\npage %+v", u, a.User)
			}
		}
		return a
	}
	audit := func(by uuid.UUID, at time.Time, action, decision, result, code string, detail map[string]any) {
		t.Helper()
		row := store.AuditRow{At: at, ActorUserID: &by, Via: "mcp", Action: action, Decision: decision, Detail: detail}
		if row.Detail == nil {
			row.Detail = map[string]any{}
		}
		if result != "" {
			row.Result = &result
		}
		if code != "" {
			row.ErrorCode = &code
		}
		must(p.st.InsertAudit(p.ctx, row))
	}
	is := func(what string, got *time.Time, want time.Time) {
		t.Helper()
		if got == nil || !got.Equal(want) {
			t.Fatalf("%s at %v, want %v", what, got, want)
		}
	}

	if _, err := p.st.UserActivity(p.ctx, uuid.New(), p.at, since, daysSince); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no such account: %v", err)
	}

	// A new account: its address came confirmed, and nothing else happened.
	a := read(mira.ID)
	is("confirmed", a.User.Progress.EmailConfirmedAt, p.at)
	a.User.Progress.EmailConfirmedAt = nil
	if !reflect.DeepEqual(a.User.Progress, store.UserProgress{}) || a.Orgs != 1 || len(a.Agents)+len(a.Hosts)+len(a.Projects)+len(a.Days)+a.DeploysFailed != 0 {
		t.Fatalf("new account %+v", a)
	}

	// Each step from its own record.
	min := func(n int) time.Time { return p.at.Add(time.Duration(n) * time.Minute) }
	_, err := p.st.IssueDeviceAccess(p.ctx, store.IssueDevice{UserID: mira.ID, TokenHash: []byte(newTag() + newTag() + newTag() + newTag()), Audience: "aud", ExpiresAt: min(60), At: min(1)})
	must(err)
	org := p.org(mira.ID)
	shop, gone := p.project(org, mira.ID, "shop"), p.project(org, mira.ID, "gone")
	_, err = seedMember(p.ctx, p.st, shop.ID, mate.ID, "viewer", mira.ID, p.at)
	must(err)
	host := p.enroll(org, &store.TokenGrant{ProjectID: shop.ID, Level: "deploy"}, mira.ID, "ua")
	entry := func(project uuid.UUID, name string) store.CatalogEntry {
		t.Helper()
		e, err := p.st.CreateCatalogEntry(p.ctx, project, store.CatalogWrite{Name: name, Kind: "image", ImageRaw: json.RawMessage(`{"kind":"service","image":"nginx"}`),
			SpecHash: strings.Repeat("a", 64), CommandDisplay: "nginx", Actor: mira.ID, At: p.at})
		must(err)
		return e
	}
	web := entry(shop.ID, "web")
	audit(mira.ID, min(4), "catalog.create", "denied", "", "forbidden", nil)
	audit(mira.ID, min(5), "catalog.create", "allowed", "", "", nil)
	deploy := func(e store.CatalogEntry, action, outcome string, at time.Time) {
		t.Helper()
		row, err := p.st.BeginImageOp(p.ctx, e.ID, host.ID, e.SpecHash, mira.ID, "mcp", at, at.Add(time.Hour))
		must(err)
		must(p.st.SetImageOpTask(p.ctx, row.ID, uuid.New(), action, nil))
		_, err = p.st.FinishImageDeploy(p.ctx, row.ID, outcome, nil, nil, at)
		must(err)
		code := outcome
		if outcome == "succeeded" || outcome == "unchanged" {
			code = ""
		}
		audit(mira.ID, at, "catalog."+action, "allowed", outcome, code, nil)
	}
	deploy(web, "deploy", "timeout", p.at.Add(-15*24*time.Hour)) // too long ago to be stuck
	deploy(web, "deploy", "failed", min(6))
	deploy(web, "deploy", "image_unavailable", min(7))
	deploy(web, "rollback", "rollback_failed", min(8))

	a = read(mira.ID)
	pr := a.User.Progress
	is("agent", pr.AgentConnectedAt, min(1))
	is("project", pr.ProjectMadeAt, p.at)
	is("host", pr.HostConnectedAt, p.at)
	is("service", pr.ServiceAddedAt, min(5))
	is("last action", pr.LastActionAt, min(8))
	if pr.DeployWorkedAt != nil || pr.DeploysOK != 0 || pr.Hosts != 1 || pr.Failed.Count != 2 || !pr.Failed.LastAt.Equal(min(7)) || pr.Failed.LastOutcome != "image_unavailable" {
		t.Fatalf("stuck at the deploy %+v", pr)
	}
	if len(pr.Refused) != 1 || pr.Refused[0].Action != "catalog.create" || pr.Refused[0].Code != "forbidden" || pr.Refused[0].Count != 1 || !pr.Refused[0].LastAt.Equal(min(4)) {
		t.Fatalf("refused %+v", pr.Refused)
	}
	if a.DeploysFailed != 3 || a.Services != 1 || len(a.Hosts) != 1 || a.Hosts[0].ID != host.ID || !a.Hosts[0].AlwaysOn || len(a.Agents) != 1 || a.Agents[0] != store.ClientDevice {
		t.Fatalf("numbers %+v", a)
	}

	// An invited teammate has done nothing, and sees none of Mira's.
	b := read(mate.ID)
	if b.User.Progress.ProjectMadeAt != nil || b.User.Progress.HostConnectedAt != nil || b.User.Progress.Hosts != 0 || len(b.Days) != 0 ||
		len(b.Projects) != 1 || b.Projects[0].Role != "viewer" || b.Projects[0].Name != "shop" || b.Projects[0].Hosts != 1 || b.Projects[0].Services != 1 || b.Projects[0].Deleted {
		t.Fatalf("teammate %+v", b)
	}

	// A deploy that worked ends the problem. A late result is no second act.
	deploy(web, "deploy", "succeeded", min(9))
	audit(mira.ID, min(10), "catalog.deploy", "allowed", "timeout", "timeout", map[string]any{"late": true})
	a = read(mira.ID)
	is("deploy", a.User.Progress.DeployWorkedAt, min(9))
	if a.User.Progress.DeploysOK != 1 || a.User.Progress.Failed != (store.DeployFailures{}) {
		t.Fatalf("after a success %+v", a.User.Progress)
	}
	count := map[string][2]int{}
	for i, d := range a.Days {
		if i > 0 && d.Day.After(a.Days[i-1].Day) || d.Via != "mcp" {
			t.Fatalf("day %d %+v", i, d)
		}
		got := count[d.Action]
		count[d.Action] = [2]int{got[0] + d.Count, got[1] + d.Failed}
	}
	if want := map[string][2]int{"catalog.create": {2, 1}, "catalog.deploy": {4, 3}, "catalog.rollback": {1, 1}}; !reflect.DeepEqual(count, want) {
		t.Fatalf("days %v, want %v", count, want)
	}

	// Nothing reached is lost when the record behind it is cleaned up.
	entry(gone.ID, "old")
	_, err = p.st.DeleteCatalogEntry(p.ctx, shop.ID, "web")
	must(err)
	must(p.st.DeleteProject(p.ctx, gone.ID, min(11)))
	req, hash := p.openEnroll("192.0.2.7", "mate-host", p.at)
	_, err = p.st.ApproveEnrollRequest(p.ctx, req.UserCode, store.EnrollApproval{OrgID: p.org(mate.ID), By: mate.ID}, p.at)
	must(err)
	audit(mate.ID, p.at, "host.enroll_request.approve", "allowed", "", "", nil)
	audit(mate.ID, p.at, "oauth.authorize", "denied", "", "", nil)
	_, cred, _ := secret.NewToken()
	_, _, err = p.st.ConsumeEnrollRequest(p.ctx, hash, store.EnrollInput{NodeType: "pi", OS: "linux", Arch: "arm64", AgentVersion: "0.2.22"}, uuid.New(), cred, p.at)
	must(err)
	must(p.st.DeleteOldEnrollRequests(p.ctx, p.at.Add(time.Second)))
	a = read(mira.ID)
	is("deploy of a deleted service", a.User.Progress.DeployWorkedAt, min(9))
	if a.User.Progress.DeploysOK != 1 || a.Services != 0 || len(a.Projects) != 2 {
		t.Fatalf("after the deletes %+v", a)
	}
	for _, row := range a.Projects {
		if row.Deleted != (row.Name == "gone") || row.Role != "owner" || row.Org == "" || !row.MadeAt.Equal(p.at) {
			t.Fatalf("project %+v", row)
		}
	}
	b = read(mate.ID)
	is("approved host", b.User.Progress.HostConnectedAt, p.at)
	if b.User.Progress.AgentConnectedAt != nil || len(b.User.Progress.Refused) != 0 || b.User.Progress.Hosts != 1 {
		t.Fatalf("an agent turned away by its person %+v", b.User.Progress)
	}
	must(p.st.RevokeHost(p.ctx, host.ID, min(12)))
	a = read(mira.ID)
	if a.User.Progress.Hosts != 0 || len(a.Hosts) != 0 || a.User.Progress.HostConnectedAt == nil {
		t.Fatalf("a removed host %+v", a.User.Progress)
	}
}

func TestUserActivityMigrationText(t *testing.T) {
	if !numberedSQL(activityMigration) || numberedSQL(activityDown) {
		t.Fatal("0069 numbering")
	}
	body, err := migrations.FS.ReadFile(activityMigration)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		if trim := strings.TrimSpace(line); strings.HasPrefix(trim, "--") && strings.ContainsAny(trim, ";'") {
			t.Fatalf("comment contains a semicolon or an apostrophe: %s", trim)
		}
	}
	stmts := splitSQL(string(body))
	if len(stmts) != 2 || !strings.HasPrefix(stmts[0], "CREATE INDEX ") && !strings.Contains(stmts[0], "\nCREATE INDEX ") {
		t.Fatalf("0069 is not two indexes: %q", stmts)
	}
	down, err := migrations.FS.ReadFile(activityDown)
	if err != nil || !strings.Contains(string(down), "DELETE FROM app.schema_migrations WHERE name = '"+activityMigration+"'") {
		t.Fatalf("down script %v", err)
	}
}

// TestUserActivityMigration runs 0069 up, down, and up again on a test
// database.
func TestUserActivityMigration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	d, url := openCopyTestDB(t, ctx)
	indexes := func(want int) {
		t.Helper()
		var n int
		if err := d.pool.QueryRow(ctx, `
SELECT (to_regclass('app.audit_log_actor_at_idx') IS NOT NULL)::int + (to_regclass('app.image_deploys_by_user_idx') IS NOT NULL)::int`).Scan(&n); err != nil || n != want {
			t.Fatalf("%d indexes, want %d (%v)", n, want, err)
		}
	}
	indexes(2)
	down, err := migrations.FS.ReadFile(activityDown)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := Migrate(ctx, url); err != nil {
			t.Error(err)
		}
	})
	if _, err := d.pool.Exec(ctx, "SET ROLE deploybot_owner;\n"+string(down)+"\nRESET ROLE;"); err != nil {
		t.Fatalf("down: %v", err)
	}
	indexes(0)
	if err := Migrate(ctx, url); err != nil {
		t.Fatalf("up again: %v", err)
	}
	indexes(2)
}
