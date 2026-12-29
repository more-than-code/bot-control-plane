package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Removal requests (api-v1 v1.101, docs/spec-removal-requests.md).

type removalCast struct {
	*setupCast
	// at is the API's clock; the hub started and the hosts enrolled at w.now.
	at time.Time
}

func newRemovalCast(t *testing.T) *removalCast {
	t.Helper()
	c := &removalCast{setupCast: newSetupCast(t, nil)}
	c.at = c.w.now.Add(time.Hour)
	c.w.srv.Now = func() time.Time { return c.at }
	return c
}

func (c *removalCast) host(t *testing.T, org, creator uuid.UUID, name string, alwaysOn bool) store.Host {
	t.Helper()
	ctx := context.Background()
	_, hash, _ := secret.NewToken()
	if _, err := c.w.mem.CreateJoinToken(ctx, org, hash, nil, nil, creator, c.w.now.Add(time.Hour), c.w.now); err != nil {
		t.Fatal(err)
	}
	_, cred, _ := secret.NewToken()
	h, err := c.w.mem.ConsumeJoinToken(ctx, hash, store.EnrollInput{Name: name, NodeType: "vps", OS: "linux", Arch: "amd64", AlwaysOn: alwaysOn, AgentVersion: "0.2.26"}, uuid.New(), cred, c.w.now)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (c *removalCast) dead(t *testing.T, name string) store.Host {
	return c.host(t, c.sc.project.OrgID, c.owner.ID, name, true)
}

func (c *removalCast) stored(t *testing.T, id uuid.UUID) store.Host {
	t.Helper()
	h, err := c.w.mem.GetHost(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (c *removalCast) database(t *testing.T, host uuid.UUID) {
	t.Helper()
	if _, _, err := c.w.mem.PutDatabase(context.Background(), store.Database{
		ID: uuid.New(), ProjectID: c.sc.project.ID, Name: "shop",
		DatabaseSettings: store.DatabaseSettings{HostID: host, URLSet: "db", URLKey: "URL", Network: store.DatabaseNetworkHost,
			Schemas: []string{"public"}, Schedule: schedule.Rule{Every: schedule.Off}, KeepHourlyDays: 1, KeepDailyDays: 1, Test: store.TestOff},
		CreatedBy: c.owner.ID, UpdatedBy: c.owner.ID, CreatedAt: c.at, UpdatedAt: c.at,
	}); err != nil {
		t.Fatal(err)
	}
}

func removalBody(reason string, hosts ...store.Host) string {
	items := []map[string]string{}
	for _, h := range hosts {
		items = append(items, map[string]string{"kind": "host", "id": h.ID.String()})
	}
	b, _ := json.Marshal(map[string]any{"items": items, "reason": reason})
	return string(b)
}

func tickBody(hosts ...store.Host) string {
	ids := []string{}
	for _, h := range hosts {
		ids = append(ids, h.ID.String())
	}
	b, _ := json.Marshal(map[string]any{"items": ids})
	return string(b)
}

// ask proposes hosts as tok and returns the request's path.
func (c *removalCast) ask(t *testing.T, tok string, hosts ...store.Host) string {
	t.Helper()
	got := objectPayload(t, c.call(t, tok, http.MethodPost, c.org+"/removal-requests", removalBody("Test hosts are gone", hosts...), http.StatusCreated, "ok"))
	id, _ := got["request_id"].(string)
	if !requestIDPattern.MatchString(id) || got["url"] != "http://console.test/remove/"+id {
		t.Fatalf("create %v", got)
	}
	return "/v1/removal-requests/" + id
}

func itemStates(t *testing.T, payload map[string]any) string {
	t.Helper()
	items, _ := payload["items"].([]any)
	parts := []string{}
	for _, raw := range items {
		m := raw.(map[string]any)
		part := m["name"].(string) + "=" + m["state"].(string)
		if code, ok := m["error_code"].(string); ok {
			part += ":" + code
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func TestRemovalRequestApprove(t *testing.T) {
	c := newRemovalCast(t)
	ctx := context.Background()
	one, two, kept, back, db := c.dead(t, "one"), c.dead(t, "two"), c.dead(t, "kept"), c.dead(t, "back"), c.dead(t, "db")
	if err := c.w.mem.RevokeHost(ctx, two.ID, c.w.now); err != nil {
		t.Fatal(err)
	}
	path := c.ask(t, c.agentTok, one, two, kept, back, db)
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))
	if s := itemStates(t, got); s != "one=proposed two=proposed kept=proposed back=proposed db=proposed" || got["state"] != "pending" || got["reason"] != "Test hosts are gone" {
		t.Fatalf("read %s %v", s, got)
	}
	// The agent never opens the page, approves or declines.
	c.call(t, c.agentTok, http.MethodGet, path+"/page", "", http.StatusForbidden, "forbidden")
	c.call(t, c.agentTok, http.MethodPost, path+"/approve", tickBody(one), http.StatusForbidden, "forbidden")
	c.call(t, c.agentTok, http.MethodPost, path+"/decline", "", http.StatusForbidden, "forbidden")

	// Between asking and approving, one host comes back and one gets a database.
	if err := c.w.mem.TouchHost(ctx, back.ID, c.at.Add(-time.Second), "", "", ""); err != nil {
		t.Fatal(err)
	}
	c.database(t, db.ID)
	got = objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(one, two, back, db), http.StatusOK, "ok"))
	if s := itemStates(t, got); s != "one=done two=done kept=skipped back=refused:recently_connected db=refused:has_database" || got["state"] != "approved" || got["done_at"] == nil {
		t.Fatalf("approve %s %v", s, got)
	}
	for _, h := range []store.Host{one, two} {
		if h := c.stored(t, h.ID); h.RevokedAt == nil || h.ArchivedAt == nil {
			t.Fatalf("%s not removed %+v", h.Name, h)
		}
	}
	for _, h := range []store.Host{kept, back, db} {
		if h := c.stored(t, h.ID); h.RevokedAt != nil || h.ArchivedAt != nil {
			t.Fatalf("%s changed %+v", h.Name, h)
		}
	}
	// The usual rows of the two host routes, marked as done by this request.
	// A host that was already revoked is only archived.
	for action, want := range map[string]int{audit.ActionHostRevoke: 1, audit.ActionHostArchive: 2} {
		rows := auditsOf(c.hfCast, action)
		if len(rows) != want {
			t.Fatalf("%s rows %+v", action, rows)
		}
		for _, row := range rows {
			if !strings.Contains(string(row.Detail), `"via":"removal_request"`) || !strings.Contains(string(row.Detail), `"removal_request":"`) || row.ActorUserID == nil || *row.ActorUserID != c.owner.ID {
				t.Fatalf("%s row %+v", action, row)
			}
		}
	}
	id := strings.TrimPrefix(path, "/v1/removal-requests/")
	if rows := auditsOf(c.hfCast, audit.ActionRemovalRequestCreate); len(rows) != 1 || rows[0].Via != audit.ViaMCP || strings.Contains(string(rows[0].Detail), id) || !strings.Contains(string(rows[0].Detail), `"one"`) {
		t.Fatalf("create audit %+v", rows)
	}
	if rows := auditsOf(c.hfCast, audit.ActionRemovalRequestApprove); len(rows) != 1 || !strings.Contains(string(rows[0].Detail), `"has_database"`) {
		t.Fatalf("approve audit %+v", rows)
	}
	// One Approve ends the request.
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(kept), http.StatusConflict, "conflict")
	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusConflict, "conflict")
	if c.stored(t, kept.ID).RevokedAt != nil {
		t.Fatal("a second approve removed a host")
	}
}

func TestRemovalRequestConnectedHost(t *testing.T) {
	c := newRemovalCast(t)
	create := c.org + "/removal-requests"
	refused := func(h store.Host, want string) {
		t.Helper()
		if env := c.call(t, c.agentTok, http.MethodPost, create, removalBody("", h), http.StatusConflict, "conflict"); env.Msg != h.Name+" "+want {
			t.Fatalf("refusal %q", env.Msg)
		}
	}
	h := c.dead(t, "gone")
	const recent = "was connected a moment ago; try again in two minutes"
	// The API restarted a moment ago: no host can be judged yet, except a
	// revoked one, which cannot connect.
	c.at = c.w.now.Add(hostSettle - time.Second)
	refused(h, recent)
	revoked := c.dead(t, "revoked")
	if err := c.w.mem.RevokeHost(context.Background(), revoked.ID, c.w.now); err != nil {
		t.Fatal(err)
	}
	c.ask(t, c.agentTok, revoked)
	c.at = c.w.now.Add(hostSettle)
	path := c.ask(t, c.agentTok, h)
	online := c.ask(t, c.agentTok, c.sc.host)
	// A ping counts for as long.
	c.at = c.w.now.Add(time.Hour)
	if err := c.w.mem.TouchHost(context.Background(), h.ID, c.at.Add(time.Second-hostSettle), "", "", ""); err != nil {
		t.Fatal(err)
	}
	refused(h, recent)
	now := removalPageNow(t, c, path, 0)
	if now["can_run"] != false || now["reason_code"] != "recently_connected" || now["status"] != "offline" {
		t.Fatalf("page %v", now)
	}
	// Connected right now.
	c.at = c.w.now.Add(30 * time.Second)
	c.connect(t, allowPrograms(false))
	refused(c.sc.host, "is online; remove it on its own page")
	// It came online after the ask: Approve refuses it too.
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, online+"/approve", tickBody(c.sc.host), http.StatusOK, "ok"))
	if s := itemStates(t, got); s != "pi4=refused:online" {
		t.Fatalf("approve %s", s)
	}
	if h := c.stored(t, c.sc.host.ID); h.RevokedAt != nil || h.ArchivedAt != nil {
		t.Fatalf("an online host was removed %+v", h)
	}
}

func removalPageNow(t *testing.T, c *removalCast, path string, i int) map[string]any {
	t.Helper()
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, path+"/page", "", http.StatusOK, "ok"))
	return page["items"].([]any)[i].(map[string]any)["now"].(map[string]any)
}

func TestRemovalRequestPage(t *testing.T) {
	c := newRemovalCast(t)
	ctx := context.Background()
	sleeper := c.host(t, c.sc.project.OrgID, c.owner.ID, "sleeper", false)
	db := c.dead(t, "db")
	path := c.ask(t, c.agentTok, c.sc.host, sleeper, db)
	c.database(t, db.ID)
	page := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, path+"/page", "", http.StatusOK, "ok"))
	if page["org_name"] == "" || page["state"] != "pending" {
		t.Fatalf("page %v", page)
	}
	now := removalPageNow(t, c, path, 0)
	projects := now["projects"].([]any)
	if now["can_run"] != true || now["reason_code"] != nil || now["status"] != "offline" || now["always_on"] != true || now["agent_version"] != "0.1.0" ||
		len(projects) != 1 || projects[0].(map[string]any)["level"] != "deploy" || projects[0].(map[string]any)["name"] != "Proj" {
		t.Fatalf("host %v", now)
	}
	if now := removalPageNow(t, c, path, 1); now["status"] != "asleep" || now["always_on"] != false || now["can_run"] != true || len(now["services"].([]any)) != 0 {
		t.Fatalf("sleeper %v", now)
	}
	if now := removalPageNow(t, c, path, 2); now["can_run"] != false || now["reason_code"] != "has_database" {
		t.Fatalf("db %v", now)
	}
	if _, _, err := c.w.mem.RemoveHost(ctx, sleeper.ID, c.at); err != nil {
		t.Fatal(err)
	}
	if now := removalPageNow(t, c, path, 1); now["can_run"] != false || now["reason_code"] != "already_removed" {
		t.Fatalf("removed %v", now)
	}
	// Removed elsewhere meanwhile: already, and nothing is written for it.
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(sleeper), http.StatusOK, "ok"))
	if s := itemStates(t, got); s != "pi4=skipped sleeper=already db=skipped" {
		t.Fatalf("approve %s", s)
	}
	if rows := auditsOf(c.hfCast, audit.ActionHostArchive); len(rows) != 0 {
		t.Fatalf("audited %+v", rows)
	}
}

func TestRemovalRequestCreateRefusals(t *testing.T) {
	c := newRemovalCast(t)
	create := c.org + "/removal-requests"
	h, db := c.dead(t, "gone"), c.dead(t, "db")
	c.database(t, db.ID)
	other := c.host(t, c.w.mem.PersonalOrg(c.sc.extra.ID), c.sc.extra.ID, "elsewhere", true)
	many := make([]store.Host, 21)
	for i := range many {
		many[i].ID = uuid.New()
	}
	for name, body := range map[string]string{
		"no host":        `{"items":[]}`,
		"no items":       `{}`,
		"21 hosts":       removalBody("", many...),
		"a host twice":   removalBody("", h, h),
		"unknown kind":   `{"items":[{"kind":"project","id":"` + h.ID.String() + `"}]}`,
		"bad id":         `{"items":[{"kind":"host","id":"nope"}]}`,
		"unknown field":  `{"items":[{"kind":"host","id":"` + h.ID.String() + `"}],"force":true}`,
		"reason newline": removalBody("a\nb", h),
	} {
		if status, env := c.w.do(c.agentTok, http.MethodPost, create, body); status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, status, env.Msg)
		}
	}
	// Another org's host reads exactly like one that does not exist.
	for _, id := range []store.Host{other, many[0]} {
		if env := c.call(t, c.agentTok, http.MethodPost, create, removalBody("", h, id), http.StatusNotFound, "not_found"); env.Msg != "no host "+id.ID.String()+" in this organization" {
			t.Fatalf("not found %q", env.Msg)
		}
	}
	if env := c.call(t, c.agentTok, http.MethodPost, create, removalBody("", h, db), http.StatusConflict, "conflict"); env.Msg != "db has database backups; remove it on its own page" {
		t.Fatalf("database %q", env.Msg)
	}
	c.call(t, c.memberTok, http.MethodPost, create, removalBody("", h), http.StatusForbidden, "forbidden")
	c.call(t, c.extraTok, http.MethodPost, create, removalBody("", h), http.StatusNotFound, "not_found")
	c.w.srv.ConsoleOrigin = ""
	c.call(t, c.agentTok, http.MethodPost, create, removalBody("", h), http.StatusServiceUnavailable, "unavailable")
	c.w.srv.ConsoleOrigin = "http://console.test"
	if c.stored(t, h.ID).RevokedAt != nil {
		t.Fatal("a refused create changed the host")
	}

	// Every host already removed: no request, no link, no audit row.
	if _, _, err := c.w.mem.RemoveHost(context.Background(), h.ID, c.at); err != nil {
		t.Fatal(err)
	}
	got := objectPayload(t, c.call(t, c.agentTok, http.MethodPost, create, removalBody("", h), http.StatusOK, "ok"))
	if got["request_id"] != nil || got["url"] != nil || itemStates(t, got) != "gone=already" {
		t.Fatalf("already %v", got)
	}
	for _, row := range auditsOf(c.hfCast, audit.ActionRemovalRequestCreate) {
		if row.Decision != audit.DecisionDenied {
			t.Fatalf("create audit %+v", row)
		}
	}
	// With one left, the request keeps both.
	path := c.ask(t, c.agentTok, h, c.dead(t, "next"))
	got = objectPayload(t, c.call(t, c.agentTok, http.MethodGet, path, "", http.StatusOK, "ok"))
	if s := itemStates(t, got); s != "gone=already next=proposed" {
		t.Fatalf("mixed %s", s)
	}
}

func TestRemovalRequestAccess(t *testing.T) {
	c := newRemovalCast(t)
	h := c.dead(t, "gone")
	first := c.ask(t, c.agentTok, h)
	path := c.ask(t, c.agentTok, h)
	// Asking again replaces the earlier link.
	c.call(t, c.ownerTok, http.MethodPost, first+"/approve", tickBody(h), http.StatusConflict, "conflict")
	// Another admin of the org has no way in.
	for _, tok := range []string{c.adminTok, c.extraTok} {
		c.call(t, tok, http.MethodGet, path, "", http.StatusNotFound, "not_found")
		c.call(t, tok, http.MethodGet, path+"/page", "", http.StatusNotFound, "not_found")
		c.call(t, tok, http.MethodPost, path+"/approve", tickBody(h), http.StatusNotFound, "not_found")
		c.call(t, tok, http.MethodPost, path+"/decline", "", http.StatusNotFound, "not_found")
	}
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", `{"items":[]}`, http.StatusBadRequest, "bad_request")
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(h, c.sc.host), http.StatusBadRequest, "bad_request")

	// The open requests page lists it by handle, with the host's name.
	got := objectPayload(t, c.call(t, c.ownerTok, http.MethodGet, "/v1/me/requests", "", http.StatusOK, "ok"))
	items := got["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("open %v", items)
	}
	open := items[0].(map[string]any)
	if open["type"] != "removal" || open["subject"] != "gone" || open["project_id"] != nil || open["project_name"] == "" {
		t.Fatalf("open %v", open)
	}
	handle := "/v1/removal-requests/h-" + open["handle"].(string)
	c.call(t, c.ownerTok, http.MethodGet, handle+"/page", "", http.StatusOK, "ok")
	c.call(t, c.agentTok, http.MethodGet, handle, "", http.StatusNotFound, "not_found")

	// While an answer runs, a second one is refused.
	hash, _ := requestHash(strings.TrimPrefix(path, "/v1/removal-requests/"), false)
	if !c.w.srv.removalRuns.begin(hash) {
		t.Fatal("begin")
	}
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(h), http.StatusConflict, "conflict")
	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusConflict, "conflict")
	c.w.srv.removalRuns.end(hash)

	c.call(t, c.ownerTok, http.MethodPost, path+"/decline", "", http.StatusOK, "ok")
	c.call(t, c.ownerTok, http.MethodPost, path+"/approve", tickBody(h), http.StatusConflict, "conflict")
	if rows := auditsOf(c.hfCast, audit.ActionRemovalRequestDecline); len(rows) != 1 {
		t.Fatalf("decline audit %+v", rows)
	}

	// An admin who asked and then lost the role finds nothing.
	mine := c.ask(t, c.adminTok, h)
	admin := auditsOf(c.hfCast, audit.ActionRemovalRequestCreate)[0]
	for _, row := range auditsOf(c.hfCast, audit.ActionRemovalRequestCreate) {
		if *row.ActorUserID != c.owner.ID {
			admin = row
		}
	}
	if _, err := c.w.mem.UpdateOrgMemberRole(context.Background(), c.sc.project.OrgID, *admin.ActorUserID, store.OrgRoleMember, time.Now()); err != nil {
		t.Fatal(err)
	}
	c.call(t, c.adminTok, http.MethodPost, mine+"/approve", tickBody(h), http.StatusNotFound, "not_found")

	// After 24 hours the link is over.
	late := c.ask(t, c.agentTok, h)
	c.at = c.at.Add(store.RemovalRequestTTL)
	c.call(t, c.ownerTok, http.MethodPost, late+"/approve", tickBody(h), http.StatusConflict, "conflict")
	if got := objectPayload(t, c.call(t, c.agentTok, http.MethodGet, late, "", http.StatusOK, "ok")); got["state"] != "expired" {
		t.Fatalf("late %v", got)
	}
	if h := c.stored(t, h.ID); h.RevokedAt != nil || h.ArchivedAt != nil {
		t.Fatalf("host changed %+v", h)
	}
}
