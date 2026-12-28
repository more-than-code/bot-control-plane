package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/project"
)

// Handing over ownership and giving the admin role need a passkey check
// (api-v1 v1.109, docs/spec-ownership-passkey.md).

// newRoleWorld is newGuardWorld with nothing protected, where extra is an
// admin of the organization and not a member of the project.
func newRoleWorld(t *testing.T) *guardWorld {
	t.Helper()
	g := newGuardWorld(t)
	ctx := context.Background()
	if _, err := g.mem.SetProjectProtected(ctx, g.sc.project.ID, false, g.now); err != nil {
		t.Fatal(err)
	}
	if _, err := g.mem.RemoveMember(ctx, g.sc.project.ID, g.extra.ID, g.extra.ID); err != nil && !errors.Is(err, project.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := seedOrgMember(ctx, g.mem, g.sc.project.OrgID, g.extra.ID, store.OrgRoleAdmin, g.owner.ID, g.now); err != nil {
		t.Fatal(err)
	}
	g.user("new@ex.com", "New")
	return g
}

func (g *guardWorld) refusedRole(t *testing.T, step, tok, method, path, body, action, msg string) {
	t.Helper()
	before, rows := stored(g.mem), len(g.mem.AllAudits())
	status, env, raw := pkCall(t, g.world, tok, method, g.fill(path), g.fill(body))
	if status != http.StatusForbidden || env.Code != "step_up_required" || env.Msg != msg {
		t.Fatalf("%s: %d %s", step, status, raw)
	}
	if stored(g.mem) != before {
		t.Fatalf("%s: a refused change changed something", step)
	}
	after := g.mem.AllAudits()[rows:]
	if len(after) != 1 || after[0].Action != action || after[0].Decision != audit.DecisionDenied || after[0].ErrorCode == nil || *after[0].ErrorCode != "step_up_required" {
		t.Fatalf("%s: audit %+v", step, after)
	}
}

func TestGivingARoleNeedsPasskey(t *testing.T) {
	for _, c := range []struct {
		name, method, path, body, action, msg string
		open                                  int
		// bad is an unreadable request; lesser gives a role that does not ask.
		bad, lesser string
		as          func(*guardWorld) store.User
	}{
		{name: "hand over a project", method: http.MethodPost, path: "{P}/transfer-ownership", body: `{"user_id":"{admin}"}`,
			action: audit.ActionProjectTransfer, msg: msgProjectTransferStepUp, open: 200, bad: `{"user_id":"x"}`},
		{name: "hand over an organization", method: http.MethodPost, path: "{O}/transfer-ownership", body: `{"user_id":"{admin}"}`,
			action: audit.ActionOrgTransfer, msg: msgOrgTransferStepUp, open: 200, bad: `{"user_id":"x"}`},
		{name: "add a project admin", method: http.MethodPost, path: "{P}/members", body: `{"email":"new@ex.com","role":"admin"}`,
			action: audit.ActionMemberAdd, msg: msgAdminRoleStepUp, open: 201, bad: `{"email":"","role":"admin"}`, lesser: `{"email":"new@ex.com","role":"viewer"}`},
		{name: "add a project admin as an organization admin", method: http.MethodPost, path: "{P}/members", body: `{"email":"new@ex.com","role":"admin"}`,
			action: audit.ActionMemberAdd, msg: msgAdminRoleStepUp, open: 201, bad: `{"email":"","role":"admin"}`, lesser: `{"email":"new@ex.com","role":"viewer"}`,
			as: func(g *guardWorld) store.User { return g.extra }},
		{name: "make a project admin of a viewer", method: http.MethodPatch, path: "{P}/members/{viewer}", body: `{"role":"admin"}`,
			action: audit.ActionMemberUpdate, msg: msgAdminRoleStepUp, open: 200, bad: `{"role":"owner"}`, lesser: `{"role":"viewer"}`},
		{name: "make a project admin of an admin", method: http.MethodPatch, path: "{P}/members/{admin}", body: `{"role":"admin"}`,
			action: audit.ActionMemberUpdate, msg: msgAdminRoleStepUp, open: 200, bad: `{"role":"owner"}`, lesser: `{"role":"viewer"}`},
		{name: "invite project admins", method: http.MethodPost, path: "{P}/invites", body: `{"role":"admin"}`,
			action: audit.ActionInviteCreate, msg: msgAdminRoleStepUp, open: 201, bad: `{"role":"admin","max_uses":0}`, lesser: `{"role":"viewer"}`},
		{name: "add an organization admin", method: http.MethodPost, path: "{O}/members", body: `{"email":"new@ex.com","role":"admin"}`,
			action: audit.ActionOrgMemberAdd, msg: msgAdminRoleStepUp, open: 201, bad: `{"email":"","role":"admin"}`, lesser: `{"email":"new@ex.com","role":"member"}`},
		{name: "make an organization admin of a member", method: http.MethodPatch, path: "{O}/members/{admin}", body: `{"role":"admin"}`,
			action: audit.ActionOrgMemberUpdate, msg: msgAdminRoleStepUp, open: 200, bad: `{"role":"owner"}`, lesser: `{"role":"member"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := newRoleWorld(t)
			caller := g.owner
			if c.as != nil {
				caller = c.as(g)
			}
			tok := g.token(caller.ID)
			refused := func(tok, step string) {
				t.Helper()
				g.refusedRole(t, step, tok, c.method, c.path, c.body, c.action, c.msg)
			}
			refused(tok, "no passkey")
			checked := g.checked(t, caller.ID)
			refused(tok, "another session's check")
			g.advance(5*time.Minute + time.Second)
			refused(checked, "an old check")

			g.want(t, tok, c.method, c.path, c.bad, http.StatusBadRequest, "bad_request")
			// The role comes first, and an agent stays refused. A viewer of the
			// project is nobody in the organization, which is not_found there.
			if _, env, raw := pkCall(t, g.world, g.token(g.viewer.ID), c.method, g.fill(c.path), g.fill(c.body)); env.Code != "forbidden" && env.Code != "not_found" {
				t.Fatalf("viewer: %s", raw)
			}
			g.want(t, tokenKind(t, g.world, caller.ID, store.KindDelegated), c.method, c.path, c.body, http.StatusForbidden, "forbidden")

			g.want(t, g.checked(t, caller.ID), c.method, c.path, c.body, c.open, "ok")
			if c.lesser != "" {
				other := newRoleWorld(t)
				caller := other.owner
				if c.as != nil {
					caller = c.as(other)
				}
				other.want(t, other.token(caller.ID), c.method, c.path, c.lesser, c.open, "ok")
			}
		})
	}
}

// TestHandoverDoesNotGetAroundDelete is the report DD 58iv: a stolen session
// adds an account of its own, hands it the project or the organization, and
// that account deletes it with its own passkey.
func TestHandoverDoesNotGetAroundDelete(t *testing.T) {
	for _, c := range []struct{ name, path, role, msg string }{
		{"project", "{P}", "viewer", msgProjectTransferStepUp},
		{"organization", "{O}", "member", msgOrgTransferStepUp},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newRoleWorld(t)
			thief, err := g.mem.UserByEmail(context.Background(), "new@ex.com")
			if err != nil {
				t.Fatal(err)
			}
			g.checked(t, g.owner.ID)
			stolen := g.token(g.owner.ID)
			g.want(t, stolen, http.MethodPost, c.path+"/members", `{"email":"new@ex.com","role":"`+c.role+`"}`, http.StatusCreated, "ok")
			status, env, raw := pkCall(t, g.world, stolen, http.MethodPost, g.fill(c.path+"/transfer-ownership"), `{"user_id":"`+thief.ID.String()+`"}`)
			if status != http.StatusForbidden || env.Code != "step_up_required" || env.Msg != c.msg {
				t.Fatalf("handover: %d %s", status, raw)
			}
			own := g.token(thief.ID)
			addPasskey(t, g.world, own, passkeytest.New(testConsoleOrigin), "Phone")
			if _, env, raw := pkCall(t, g.world, own, http.MethodDelete, g.fill(c.path), ""); env.Code == "ok" {
				t.Fatalf("deleted: %s", raw)
			}
			if _, err := g.mem.GetProject(context.Background(), g.sc.project.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestAdminInviteAcceptAsksNothing: the check is about who gives the role.
func TestAdminInviteAcceptAsksNothing(t *testing.T) {
	g := newRoleWorld(t)
	raw := g.want(t, g.checked(t, g.owner.ID), http.MethodPost, "{P}/invites", `{"role":"admin"}`, http.StatusCreated, "ok")
	var made struct {
		Token string `json:"token"`
	}
	decodePayload(t, raw, &made)
	guest, err := g.mem.UserByEmail(context.Background(), "new@ex.com")
	if err != nil {
		t.Fatal(err)
	}
	g.want(t, g.token(guest.ID), http.MethodPost, "/v1/invites/accept", `{"token":"`+made.Token+`"}`, http.StatusOK, "ok")
}

// TestRolePasskeyWithoutOrigin: where passkeys are not available, a handover is not either.
func TestRolePasskeyWithoutOrigin(t *testing.T) {
	g := newRoleWorld(t)
	g.srv.ConsoleOrigin = ""
	g.want(t, g.token(g.owner.ID), http.MethodPost, "{P}/transfer-ownership", `{"user_id":"{admin}"}`, http.StatusServiceUnavailable, "unavailable")
}
