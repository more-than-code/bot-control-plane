package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/mail/mailtest"
)

// Protected projects (api-v1 v1.103, docs/spec-protected-projects.md): the
// switch, the unlock, and what happens around them. The walk of the guarded
// routes is in protected_routes_test.go.

// want is a call whose status and code are checked.
func (g *guardWorld) want(t *testing.T, tok, method, path, body string, status int, code string) string {
	t.Helper()
	got, env, raw := pkCall(t, g.world, tok, method, g.fill(path), g.fill(body))
	if status == http.StatusNoContent && got == status {
		return raw
	}
	if got != status || env.Code != code {
		t.Fatalf("%s %s: %d %s, want %d %s", method, path, got, raw, status, code)
	}
	return raw
}

// answer asks path for its own prompt and answers it with the user's passkey.
func (g *guardWorld) answer(t *testing.T, tok string, user uuid.UUID, path, body string) string {
	t.Helper()
	raw := g.want(t, tok, http.MethodPost, path, body, http.StatusOK, "ok")
	return string(g.keys[user].Assert(optionsOf(t, raw)))
}

func (g *guardWorld) project(t *testing.T) store.Project {
	t.Helper()
	p, err := g.mem.GetProject(context.Background(), g.sc.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// mails turns email on. sent waits for the ones in flight and returns the
// emails since the last call.
func (g *guardWorld) mails() *mailtest.Recorder {
	box := &mailtest.Recorder{}
	g.srv.Mail = box
	return box
}

func (g *guardWorld) sent(box *mailtest.Recorder) []string {
	g.srv.protectionMails.runs.Wait()
	var out []string
	all := box.Sent()
	for _, m := range all[g.read:] {
		out = append(out, m.To+": "+m.Subject)
	}
	g.read = len(all)
	slices.Sort(out)
	return out
}

func sameList(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

// bell is the kinds of the user's protection items, newest first.
func (g *guardWorld) bell(t *testing.T, user uuid.UUID) []string {
	t.Helper()
	var out []string
	for _, it := range getNotifications(t, g.world, g.token(user)).Items {
		if strings.HasPrefix(it.Key, "protection:") {
			out = append(out, it.Kind)
		}
	}
	return out
}

// TestProtectedConfirmations: a plan carries nothing. What it plans is
// guarded again when it is carried out, for the session that does it.
func TestProtectedConfirmations(t *testing.T) {
	key := `,"idempotency_key":"k1"}`
	plans := []struct{ name, method, path, body string }{
		{"create an entry", "POST", "{P}/catalog", `{"name":"api","kind":"image","spec":{"kind":"service","image":"nginx"}` + key},
		{"edit an entry", "PUT", "{P}/catalog/web", `{"kind":"image","spec":{"kind":"service","image":"nginx:1"}` + key},
		{"delete an entry", "DELETE", "{P}/catalog/web", `{"idempotency_key":"k1"}`},
		{"clone an entry", "POST", "{P}/catalog/web/clone", `{"name":"web2"` + key},
		{"routes", "PUT", "{P}/catalog/web/routes", `{"routes":[]` + key},
		{"create an env set", "POST", "{P}/env-sets", `{"name":"fresh","keys":[{"key":"A","is_secret":true}]` + key},
		{"change an env set", "PATCH", "{P}/env-sets/svc", `{"add":[{"key":"B"}]` + key},
		{"delete an env set", "DELETE", "{P}/env-sets/svc", `{"idempotency_key":"k1"}`},
		{"health checks", "PUT", "/v1/services/{svc}/health-checks", `{"checks":[]` + key},
		{"deploy", "POST", "{P}/catalog/web/deploy", `{"host_id":"{host}"` + key},
		{"remove", "POST", "{P}/catalog/web/remove", `{"host_id":"{host}"` + key},
		{"run a program", "POST", "{P}/catalog/job/run", `{"host_id":"{host}"` + key},
	}
	for _, c := range plans {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := newGuardWorld(t)
			programs := allowPrograms(false)
			programs["images"], programs["docker"] = true, true
			watchTasks(t, helloAgent(t, g.world, g.sc.host, g.sc.credPlain, g.sc.credID, programs, nil), func(msg map[string]any) map[string]any {
				return map[string]any{"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded", "payload": map[string]any{"digest": shaDigest(7), "container": "web"}}
			})
			agent, grant := g.connect(t, g.owner.ID, "claude", g.at)
			other, _ := g.connect(t, g.owner.ID, "codex", g.at)
			g.unlock(t, g.sc.project.ID, g.owner.ID, grant)
			var plan struct {
				ID string `json:"confirmation_id"`
			}
			decodePayload(t, g.want(t, agent, c.method, c.path, c.body, http.StatusAccepted, "ok"), &plan)
			confirm := "/v1/confirmations/" + plan.ID

			g.want(t, other, "POST", confirm, `{"idempotency_key":"k1"}`, http.StatusForbidden, "project_protected")
			if _, err := g.mem.EndUnlock(context.Background(), g.sc.project.ID, g.at); err != nil {
				t.Fatal(err)
			}
			before := stored(g.mem)
			g.want(t, agent, "POST", confirm, `{"idempotency_key":"k1"}`, http.StatusForbidden, "project_protected")
			g.want(t, g.token(g.owner.ID), "POST", confirm, `{"idempotency_key":"k1"}`, http.StatusForbidden, "step_up_required")
			if stored(g.mem) != before {
				t.Fatal("a refused confirmation changed something")
			}
			// The refusal does not use the plan up.
			g.unlock(t, g.sc.project.ID, g.owner.ID, grant)
			if status, env, raw := pkCall(t, g.world, agent, "POST", confirm, `{"idempotency_key":"k1"}`); refusedByGuard(env) || env.Code == "not_found" {
				t.Fatalf("inside the unlock: %d %s", status, raw)
			}
		})
	}
	t.Run("delete a domain", func(t *testing.T) {
		g := newGuardWorld(t)
		tok := g.checked(t, g.owner.ID)
		g.advance(4 * time.Minute)
		var plan struct {
			ID string `json:"confirmation_id"`
		}
		decodePayload(t, g.want(t, tok, "DELETE", "{O}/domains/{domain}", `{"idempotency_key":"k1"}`, http.StatusAccepted, "ok"), &plan)
		g.advance(time.Minute + time.Second)
		g.want(t, tok, "POST", "/v1/confirmations/"+plan.ID, `{"idempotency_key":"k1"}`, http.StatusForbidden, "step_up_required")
	})
}

// TestProtectionSwitch: D1, D13 and D15.
func TestProtectionSwitch(t *testing.T) {
	g := newGuardWorld(t)
	box := g.mails()
	ctx := context.Background()
	path := "{P}/protection"
	owner := g.checked(t, g.owner.ID)
	g.sent(box)

	// The five-minute check does not count, nor an answer to another prompt.
	g.want(t, owner, "PUT", path, `{"protected":false}`, http.StatusForbidden, "step_up_required")
	other := g.answer(t, owner, g.owner.ID, "/v1/me/passkey-prompt", `{"action":"add_passkey"}`)
	g.want(t, owner, "PUT", path, `{"protected":false,"credential":`+other+`}`, http.StatusForbidden, "forbidden")
	if !g.project(t).Protected {
		t.Fatal("protection went off")
	}
	// Who may not: an admin of the project, a viewer, an agent, even unlocked.
	for name, u := range map[string]store.User{"admin": g.admin, "viewer": g.viewer} {
		if _, env, raw := pkCall(t, g.world, g.checked(t, u.ID), "POST", g.fill(path+"/challenge"), `{"protected":false}`); env.Code != "forbidden" {
			t.Fatalf("%s: %s", name, raw)
		}
	}
	g.sent(box)
	agent, grant := g.connect(t, g.owner.ID, "claude", g.at)
	g.unlock(t, g.sc.project.ID, g.owner.ID, grant)
	g.want(t, agent, "PUT", path, `{"protected":false}`, http.StatusForbidden, "forbidden")

	// The email is in the reader's own language (api-v1 v1.106).
	if err := g.mem.SetUserLanguage(ctx, g.owner.ID, store.LanguageTraditional); err != nil {
		t.Fatal(err)
	}
	credential := g.answer(t, owner, g.owner.ID, path+"/challenge", `{"protected":false}`)
	// An answer to turn it off is used by its own session only.
	g.want(t, g.token(g.owner.ID), "PUT", path, `{"protected":false,"credential":`+credential+`}`, http.StatusForbidden, "forbidden")
	g.want(t, owner, "PUT", path, `{"protected":false,"credential":`+credential+`}`, http.StatusOK, "ok")
	if g.project(t).Protected {
		t.Fatal("still protected")
	}
	if _, err := g.mem.OpenUnlock(ctx, g.sc.project.ID, g.at); err == nil {
		t.Fatal("the unlock outlived the switch")
	}
	g.want(t, owner, "PUT", path, `{"protected":false}`, http.StatusConflict, "conflict")
	sameList(t, "mail", g.sent(box), "owner@ex.com: Proj 不再受保護")
	if err := g.mem.SetUserLanguage(ctx, g.owner.ID, store.LanguageEnglish); err != nil {
		t.Fatal(err)
	}
	sameList(t, "bell", g.bell(t, g.owner.ID), "project_unprotected", "member_passkey_added")

	// On: what it will revoke, then the revoke, and waiting plans are void.
	tok := g.token(g.owner.ID)
	plan := struct {
		ID string `json:"confirmation_id"`
	}{}
	decodePayload(t, g.want(t, tok, "DELETE", "{P}/env-sets/svc", ``, http.StatusOK, "ok"), &struct{}{})
	agent, _ = g.connect(t, g.owner.ID, "claude", g.at)
	decodePayload(t, g.want(t, agent, "DELETE", "{P}/catalog/web", `{"idempotency_key":"k9"}`, http.StatusAccepted, "ok"), &plan)
	raw := g.want(t, tok, "POST", path+"/challenge", `{"protected":true}`, http.StatusOK, "ok")
	var asked struct {
		Revokes store.ProtectionRevokes `json:"revokes"`
	}
	decodePayload(t, raw, &asked)
	if asked.Revokes != (store.ProtectionRevokes{Invites: 1, JoinTokens: 1}) {
		t.Fatalf("revokes %+v", asked)
	}
	var done struct {
		Protected bool                    `json:"protected"`
		Revoked   store.ProtectionRevokes `json:"revoked"`
	}
	decodePayload(t, g.want(t, tok, "PUT", path, `{"protected":true,"credential":`+string(g.keys[g.owner.ID].Assert(optionsOf(t, raw)))+`}`, http.StatusOK, "ok"), &done)
	if !done.Protected || done.Revoked != asked.Revokes {
		t.Fatalf("done %+v", done)
	}
	g.want(t, agent, "POST", "/v1/confirmations/"+plan.ID, `{"idempotency_key":"k9"}`, http.StatusConflict, "conflict")
	g.want(t, g.token(g.extra.ID), "POST", "/v1/invites/accept", `{"token":"{inviteToken}"}`, http.StatusNotFound, "not_found")
	row := g.lastAudit(t, audit.ActionProjectProtect)
	if row.Decision != audit.DecisionAllowed || !strings.Contains(string(row.Detail), `"invites":1`) {
		t.Fatalf("audit %+v %s", row, row.Detail)
	}
}

func (g *guardWorld) lastAudit(t *testing.T, action string) store.AuditEntry {
	t.Helper()
	rows := g.mem.AllAudits()
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Action == action {
			return rows[i]
		}
	}
	t.Fatalf("no audit row %s", action)
	return store.AuditEntry{}
}

// TestProtectionNeedsPasskeyAndOrigin: without a passkey, or passkeys, the
// switch cannot go on, and a protected project says what is missing.
func TestProtectionNeedsPasskeyAndOrigin(t *testing.T) {
	g := newGuardWorld(t)
	g.want(t, g.token(g.owner.ID), "POST", "{P}/protection/challenge", `{"protected":false}`, http.StatusConflict, "conflict")
	g = newGuardWorld(t)
	g.srv.ConsoleOrigin = ""
	tok := g.token(g.owner.ID)
	g.want(t, tok, "PATCH", "{P}", `{"name":"x"}`, http.StatusServiceUnavailable, "unavailable")
}

type unlockWire struct {
	RequestID string     `json:"request_id"`
	URL       string     `json:"url"`
	Code      string     `json:"code"`
	State     string     `json:"state"`
	Until     *time.Time `json:"until"`
	Reason    string     `json:"reason"`
	Client    struct {
		Name string `json:"name"`
		New  bool   `json:"new"`
	} `json:"client"`
	CanApprove bool `json:"can_approve"`
}

func (g *guardWorld) ask(t *testing.T, agent, reason string) unlockWire {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"reason": reason})
	var out unlockWire
	decodePayload(t, g.want(t, agent, "POST", "{P}/unlock-requests", string(b), http.StatusCreated, "ok"), &out)
	return out
}

func (g *guardWorld) approve(t *testing.T, tok string, user uuid.UUID, id string) {
	t.Helper()
	path := "/v1/unlock-requests/" + id
	g.want(t, tok, "POST", path+"/approve", `{"credential":`+g.answer(t, tok, user, path+"/challenge", "")+`}`, http.StatusOK, "ok")
}

// TestUnlock: an agent asks, its person approves with their own prompt, and
// that connection alone changes that project until the time is up.
func TestUnlock(t *testing.T) {
	g := newGuardWorld(t)
	box := g.mails()
	owner := g.checked(t, g.owner.ID)
	g.sent(box)
	agent, _ := g.connect(t, g.owner.ID, "Claude\n<b>", g.at.Add(-48*time.Hour))
	fresh, _ := g.connect(t, g.owner.ID, "Claude", g.at)
	change := func(tok string) string {
		_, env, _ := pkCall(t, g.world, tok, "DELETE", g.fill("{P}/catalog/web"), `{"idempotency_key":"k`+uuid.NewString()+`"}`)
		return env.Code
	}

	for _, bad := range []string{"", "   ", strings.Repeat("r", 201), "two\nlines"} {
		b, _ := json.Marshal(map[string]string{"reason": bad})
		g.want(t, agent, "POST", "{P}/unlock-requests", string(b), http.StatusBadRequest, "bad_request")
	}
	g.want(t, owner, "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusForbidden, "forbidden")
	g.want(t, tokenKind(t, g.world, g.owner.ID, store.KindDelegated), "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusForbidden, "forbidden")
	viewer, _ := g.connect(t, g.viewer.ID, "claude", g.at)
	g.want(t, viewer, "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusForbidden, "forbidden")
	stranger, _ := g.connect(t, g.extra.ID, "claude", g.at)
	g.want(t, stranger, "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusNotFound, "not_found")
	g.want(t, agent, "POST", "/v1/projects/{other}/unlock-requests", `{"reason":"x"}`, http.StatusConflict, "conflict")

	req := g.ask(t, agent, "Release v0.2.64")
	if req.URL != testConsoleOrigin+"/unlock/"+req.RequestID || len(req.Code) != 9 {
		t.Fatalf("asked %+v", req)
	}
	path := "/v1/unlock-requests/" + req.RequestID
	var page unlockWire
	decodePayload(t, g.want(t, owner, "GET", path+"/page", "", http.StatusOK, "ok"), &page)
	if page.State != "pending" || page.Code != req.Code || page.Reason != "Release v0.2.64" || page.Client.New || !page.CanApprove || page.Client.Name != "Claude\n<b>" {
		t.Fatalf("page %+v", page)
	}
	// By its link only, and only for the person it belongs to.
	g.want(t, g.token(g.admin.ID), "GET", path+"/page", "", http.StatusNotFound, "not_found")
	g.want(t, g.checked(t, g.admin.ID), "POST", path+"/approve", `{}`, http.StatusNotFound, "not_found")
	if slices.Contains(g.bell(t, g.owner.ID), "project_unlocked") {
		t.Fatal("the request is in the bell")
	}
	for _, step := range []string{"/challenge", "/approve", "/decline", "/page"} {
		method := "POST"
		if step == "/page" {
			method = "GET"
		}
		g.want(t, agent, method, path+step, "", http.StatusForbidden, "forbidden")
	}
	if change(agent) != "project_protected" {
		t.Fatal("asking unlocked it")
	}

	// The five-minute check does not count, nor the prompt of another request.
	g.want(t, owner, "POST", path+"/approve", `{}`, http.StatusForbidden, "step_up_required")
	second := g.ask(t, fresh, "Something else")
	decodePayload(t, g.want(t, owner, "GET", "/v1/unlock-requests/"+second.RequestID+"/page", "", http.StatusOK, "ok"), &page)
	if !page.Client.New {
		t.Fatal("a connection of today is not marked")
	}
	g.want(t, owner, "POST", path+"/approve", `{"credential":`+g.answer(t, owner, g.owner.ID, "/v1/unlock-requests/"+second.RequestID+"/challenge", "")+`}`, http.StatusForbidden, "forbidden")
	g.sent(box)
	g.approve(t, owner, g.owner.ID, req.RequestID)
	g.want(t, owner, "POST", path+"/approve", `{}`, http.StatusConflict, "conflict")
	var got unlockWire
	decodePayload(t, g.want(t, agent, "GET", path, "", http.StatusOK, "ok"), &got)
	if got.State != "approved" || got.Until == nil || !got.Until.Equal(g.at.Add(30*time.Minute)) {
		t.Fatalf("approved %+v", got)
	}
	if change(agent) != "ok" || change(fresh) != "project_protected" {
		t.Fatal("the unlock is not that connection's alone")
	}
	if row := g.lastAudit(t, audit.ActionUnlockApprove); !strings.Contains(string(row.Detail), auditRequestRef(secret.Hash(req.RequestID))) {
		t.Fatalf("audit %s", row.Detail)
	}
	g.want(t, agent, "PUT", "/v1/services/{svc}/health-checks", `{"checks":[],"idempotency_key":"h1"}`, http.StatusAccepted, "ok")
	sameList(t, "mail", g.sent(box), "owner@ex.com: Proj is unlocked for an agent")
	sameList(t, "bell", g.bell(t, g.owner.ID), "project_unlocked", "member_passkey_added")
	var shown struct {
		Unlock *projectUnlock `json:"unlock"`
	}
	decodePayload(t, g.want(t, g.token(g.viewer.ID), "GET", "{P}", "", http.StatusOK, "ok"), &shown)
	if shown.Unlock == nil || !shown.Unlock.Until.Equal(*got.Until) {
		t.Fatalf("project %+v", shown)
	}

	// It outlives a restart of the API, which a release causes.
	again := restartWorld(t, g.world)
	again.srv.Now = func() time.Time { return g.at }
	again.srv.ConsoleOrigin, again.srv.Secrets = testConsoleOrigin, g.srv.Secrets
	if _, env, raw := pkCall(t, again, agent, "DELETE", g.fill("{P}/catalog/web"), `{"idempotency_key":"k2"}`); env.Code != "ok" {
		t.Fatalf("after a restart: %s", raw)
	}
	// And it is not extended by use.
	g.advance(30 * time.Minute)
	if change(agent) != "project_protected" {
		t.Fatal("open after 30 minutes")
	}
	decodePayload(t, g.want(t, agent, "GET", path, "", http.StatusOK, "ok"), &got)
	if got.State != "ended" {
		t.Fatalf("state %s", got.State)
	}
}

// TestUnlockEnds: everything that closes an unlock early.
func TestUnlockEnds(t *testing.T) {
	ends := map[string]func(*testing.T, *guardWorld, uuid.UUID, string){
		"lock now": func(t *testing.T, g *guardWorld, _ uuid.UUID, _ string) {
			g.want(t, g.token(g.viewer.ID), "DELETE", "{P}/unlock", "", http.StatusForbidden, "forbidden")
			g.want(t, g.token(g.admin.ID), "DELETE", "{P}/unlock", "", http.StatusNoContent, "")
			g.want(t, g.token(g.admin.ID), "DELETE", "{P}/unlock", "", http.StatusNoContent, "")
		},
		"sign out everywhere": func(t *testing.T, g *guardWorld, _ uuid.UUID, tok string) {
			g.want(t, tok, "POST", "/v1/me/sessions/signout-all", "", http.StatusNoContent, "")
		},
		"passkey removal": func(t *testing.T, g *guardWorld, _ uuid.UUID, _ string) {
			g.want(t, g.token(g.owner.ID), "POST", "/v1/me/passkeys/removal", "", http.StatusAccepted, "ok")
		},
		"the connection is removed": func(t *testing.T, g *guardWorld, grant uuid.UUID, _ string) {
			if status, _, raw := pkCall(t, g.world, g.token(g.owner.ID), "DELETE", "/v1/me/grants/"+grant.String(), ""); status >= 300 {
				t.Fatalf("%d %s", status, raw)
			}
		},
		"another is approved": func(t *testing.T, g *guardWorld, _ uuid.UUID, tok string) {
			fresh, _ := g.connect(t, g.owner.ID, "codex", g.at)
			g.approve(t, tok, g.owner.ID, g.ask(t, fresh, "Mine now").RequestID)
			g.want(t, fresh, "DELETE", "{P}/catalog/web", `{"idempotency_key":"k5"}`, http.StatusAccepted, "ok")
		},
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			g := newGuardWorld(t)
			tok := g.checked(t, g.owner.ID)
			agent, grant := g.connect(t, g.owner.ID, "claude", g.at)
			req := g.ask(t, agent, "Release")
			g.approve(t, tok, g.owner.ID, req.RequestID)
			end(t, g, grant, tok)
			if _, env, _ := pkCall(t, g.world, agent, "DELETE", g.fill("{P}/catalog/web"), `{"idempotency_key":"k6"}`); env.Code != "project_protected" && env.Code != "unauthorized" {
				t.Fatalf("still open: %s", env.Code)
			}
			row := g.lastAudit(t, audit.ActionUnlockEnd)
			if !strings.Contains(string(row.Detail), `"unlock"`) || !strings.Contains(string(row.Detail), `"reason"`) {
				t.Fatalf("audit %s", row.Detail)
			}
		})
	}
}

// TestUnlockDeclinedAndExpired: the other ends of a request.
func TestUnlockDeclinedAndExpired(t *testing.T) {
	g := newGuardWorld(t)
	tok := g.checked(t, g.owner.ID)
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	state := func(id string) string {
		var got unlockWire
		decodePayload(t, g.want(t, agent, "GET", "/v1/unlock-requests/"+id, "", http.StatusOK, "ok"), &got)
		return got.State
	}
	no := g.ask(t, agent, "No").RequestID
	g.want(t, g.token(g.owner.ID), "POST", "/v1/unlock-requests/"+no+"/decline", "", http.StatusOK, "ok")
	if state(no) != "declined" {
		t.Fatal(state(no))
	}
	g.want(t, tok, "POST", "/v1/unlock-requests/"+no+"/challenge", "", http.StatusConflict, "conflict")
	late := g.ask(t, agent, "Late").RequestID
	g.advance(time.Hour)
	tok = g.token(g.owner.ID)
	if state(late) != "expired" {
		t.Fatal(state(late))
	}
	g.want(t, tok, "POST", "/v1/unlock-requests/"+late+"/challenge", "", http.StatusConflict, "conflict")

	// A person who lost the role in between cannot approve.
	helper, _ := g.connect(t, g.admin.ID, "claude", g.at)
	var asked unlockWire
	decodePayload(t, g.want(t, helper, "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusCreated, "ok"), &asked)
	if _, err := g.mem.UpdateMemberRole(context.Background(), g.sc.project.ID, g.admin.ID, "viewer"); err != nil {
		t.Fatal(err)
	}
	g.want(t, g.token(g.admin.ID), "POST", "/v1/unlock-requests/"+asked.RequestID+"/challenge", "", http.StatusForbidden, "forbidden")
}

// TestUnlockRequestLimit: an agent cannot ask without end.
func TestUnlockRequestLimit(t *testing.T) {
	g := newGuardWorld(t)
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	for range unlockRequestRule.Limit {
		g.ask(t, agent, "Again")
	}
	g.want(t, agent, "POST", "{P}/unlock-requests", `{"reason":"x"}`, http.StatusTooManyRequests, "rate_limited")
}

// TestProposalsStayOpen: D8. An agent proposes without an unlock; nothing
// changes, and the person's own answer asks for the passkey (guardCases).
func TestProposalsStayOpen(t *testing.T) {
	g := newGuardWorld(t)
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	for _, c := range [][2]string{
		{"{P}/env-sets/svc/value-requests", `{"key":"OTHER","reason":"r"}`},
		{"{P}/file-requests", `{"name":"other.conf","reason":"r"}`},
		{"{P}/registries/github/requests", `{"reason":"r"}`},
		{"{O}/removal-requests", `{"items":[{"kind":"host","id":"{host}"}],"reason":"r"}`},
		{"{O}/setup-requests", `{"project":{"id":"{project}"},"host_id":"{host}","access":"metrics"}`},
	} {
		if _, env, raw := pkCall(t, g.world, agent, "POST", g.fill(c[0]), g.fill(c[1])); refusedByGuard(env) || env.Code == "forbidden" {
			t.Errorf("%s: %s", c[0], raw)
		}
	}
	// Reads stay free for people and agents.
	for _, tok := range []string{agent, g.token(g.viewer.ID)} {
		for _, path := range []string{"{P}", "{P}/catalog", "{P}/catalog/web", "{P}/members"} {
			g.want(t, tok, "GET", path, "", http.StatusOK, "ok")
		}
	}
}

// TestPasskeyRemovalOnProtectedProject: D11 and Q4. Seven days, judged again
// when it comes due, with everyone told.
func TestPasskeyRemovalOnProtectedProject(t *testing.T) {
	g := newGuardWorld(t)
	box := g.mails()
	g.checked(t, g.admin.ID)
	g.checked(t, g.viewer.ID)
	g.sent(box)
	removal := func(tok string) time.Time {
		t.Helper()
		var out struct {
			At time.Time `json:"effective_at"`
		}
		decodePayload(t, g.want(t, tok, "POST", "/v1/me/passkeys/removal", "", http.StatusAccepted, "ok"), &out)
		return out.At
	}
	keys := func(u uuid.UUID) int {
		list, err := g.mem.ListPasskeys(context.Background(), u)
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	if at := removal(g.token(g.admin.ID)); !at.Equal(g.at.Add(7 * 24 * time.Hour)) {
		t.Fatalf("admin waits until %v", at)
	}
	if at := removal(g.token(g.viewer.ID)); !at.Equal(g.at.Add(24 * time.Hour)) {
		t.Fatalf("a viewer waits until %v", at)
	}
	sameList(t, "mail", g.sent(box), "a@ex.com: All your Deploybot passkeys will be removed", "owner@ex.com: a@ex.com asked to remove all their passkeys")
	sameList(t, "owner's bell", g.bell(t, g.owner.ID), "member_passkey_removal", "member_passkey_added")
	if len(g.bell(t, g.admin.ID)) != 0 {
		t.Fatal("the admin hears of it as an owner")
	}
	// The viewer becomes an admin before the day is over: seven days for them too.
	if _, err := g.mem.UpdateMemberRole(context.Background(), g.sc.project.ID, g.viewer.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	g.advance(25 * time.Hour)
	g.srv.SweepPasskeys(context.Background())
	if keys(g.viewer.ID) != 1 || keys(g.admin.ID) != 1 {
		t.Fatal("a passkey went after a day")
	}
	g.advance(6 * 24 * time.Hour)
	g.srv.SweepPasskeys(context.Background())
	if keys(g.viewer.ID) != 0 || keys(g.admin.ID) != 0 {
		t.Fatal("the passkeys stayed after seven days")
	}
}

// TestPasskeyNotices: D10 and D13.
func TestPasskeyNotices(t *testing.T) {
	g := newGuardWorld(t)
	box := g.mails()
	tok := g.checked(t, g.admin.ID) // the first
	sameList(t, "mail", g.sent(box), "a@ex.com: A passkey was added to your Deploybot account", "owner@ex.com: a@ex.com added a first passkey")
	sameList(t, "owner's bell", g.bell(t, g.owner.ID), "member_passkey_added")
	id := addFurther(t, g.world, tok, g.keys[g.admin.ID], passkeytest.New(testConsoleOrigin), "Second")
	sameList(t, "mail", g.sent(box), "a@ex.com: A passkey was added to your Deploybot account")
	g.want(t, tok, "DELETE", "/v1/me/passkeys/"+id, `{"credential":`+promptAnswer(t, g.world, tok, g.keys[g.admin.ID], "remove_passkey", id)+`}`, http.StatusNoContent, "")
	sameList(t, "mail", g.sent(box), "a@ex.com: A passkey was removed from your Deploybot account")
	// Someone who cannot change a protected project is nobody's news.
	g.checked(t, g.viewer.ID)
	sameList(t, "mail", g.sent(box), "v@ex.com: A passkey was added to your Deploybot account")
	if n := len(g.bell(t, g.owner.ID)); n != 1 {
		t.Fatalf("%d bell items", n)
	}
}

// TestMembersShowPasskeys: D10, for the project's owners in the console.
func TestMembersShowPasskeys(t *testing.T) {
	g := newGuardWorld(t)
	g.checked(t, g.admin.ID)
	var got struct {
		Items []struct {
			Email      string `json:"email"`
			HasPasskey *bool  `json:"has_passkey"`
			CanChange  *bool  `json:"can_change"`
		} `json:"items"`
		OrgAdmins []orgAdminView `json:"org_admins"`
	}
	read := func(tok string) string {
		got.Items, got.OrgAdmins = nil, nil
		raw := g.want(t, tok, "GET", "{P}/members", "", http.StatusOK, "ok")
		decodePayload(t, raw, &got)
		return raw
	}
	read(g.token(g.owner.ID))
	for _, m := range got.Items {
		if m.HasPasskey == nil || *m.HasPasskey != (m.Email == "a@ex.com") || *m.CanChange != (m.Email == "a@ex.com" || m.Email == "owner@ex.com") {
			t.Fatalf("member %+v", m)
		}
	}
	if len(got.Items) != 4 || len(got.OrgAdmins) != 1 || got.OrgAdmins[0].Email != "owner@ex.com" || got.OrgAdmins[0].HasPasskey {
		t.Fatalf("members %+v", got)
	}
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	for name, tok := range map[string]string{"admin": g.token(g.admin.ID), "viewer": g.token(g.viewer.ID), "agent": agent} {
		if raw := read(tok); strings.Contains(raw, "has_passkey") {
			t.Fatalf("%s sees who has a passkey", name)
		}
	}
}

// TestPromptIsForOneStep: D13. Once, for its session and its step, for 2 minutes.
func TestPromptIsForOneStep(t *testing.T) {
	g := newGuardWorld(t)
	tok := g.checked(t, g.owner.ID)
	key := g.keys[g.owner.ID]
	begin := func(tok, credential string) string {
		_, env, _ := pkCall(t, g.world, tok, "POST", "/v1/me/passkeys/register/begin", `{"credential":`+credential+`}`)
		return env.Code
	}
	add := promptAnswer(t, g.world, tok, key, "add_passkey", "")
	if got := begin(g.token(g.owner.ID), add); got != "forbidden" {
		t.Fatalf("another session: %s", got)
	}
	if got := begin(tok, add); got != "ok" {
		t.Fatalf("its own: %s", got)
	}
	if got := begin(tok, add); got != "forbidden" {
		t.Fatalf("again: %s", got)
	}
	if got := begin(tok, promptAnswer(t, g.world, tok, key, "remove_passkey", uuid.NewString())); got != "forbidden" {
		t.Fatalf("another step's: %s", got)
	}
	late := promptAnswer(t, g.world, tok, key, "add_passkey", "")
	g.advance(2*time.Minute + time.Second)
	if got := begin(tok, late); got != "forbidden" {
		t.Fatalf("late: %s", got)
	}
	for _, body := range []string{`{}`, `{"action":"nope"}`, `{"action":"add_passkey","target":"x"}`, `{"action":"remove_passkey","target":"x"}`, `{"action":"add_sign_in_method","target":"myspace"}`} {
		g.want(t, tok, "POST", "/v1/me/passkey-prompt", body, http.StatusBadRequest, "bad_request")
	}
	g.want(t, g.token(g.extra.ID), "POST", "/v1/me/passkey-prompt", `{"action":"add_passkey"}`, http.StatusConflict, "conflict")
}

// TestSignInMethodNeedsPrompt: D14. With a passkey neither a young session
// nor the password is enough.
func TestSignInMethodNeedsPrompt(t *testing.T) {
	k := newMethodsKit(t)
	ann := k.signUp("ann@example.com")
	a := passkeytest.New(testConsoleOrigin)
	options := func(rec *httptest.ResponseRecorder) []byte { return optionsOf(t, rec.Body.String()) }
	first := k.want(k.call(ann, "POST", "/v1/me/passkeys/register/begin", `{}`), 200, "ok")
	k.want(k.call(ann, "POST", "/v1/me/passkeys/register/finish", credentialJSON(a.Register(options(first.rec)))), 201, "ok")
	prompt := func(action, target string) string {
		t.Helper()
		p := k.want(k.call(ann, "POST", "/v1/me/passkey-prompt", `{"action":"`+action+`","target":"`+target+`"}`), 200, "ok")
		return credentialJSON(a.Assert(options(p.rec)))
	}
	for method, action := range map[string]string{"POST": "add_sign_in_method", "DELETE": "remove_sign_in_method"} {
		path := methodsPath + "/google"
		k.want(k.call(ann, method, path, ""), 403, "step_up_required")
		k.want(k.call(ann, method, path, `{"password":"`+accountPass+`"}`), 403, "step_up_required")
		k.want(k.call(ann, method, path, prompt(action, "github")), 403, "forbidden")
		k.want(k.call(ann, method, path, prompt(action, "google")), 200, "ok")
	}
}

// TestAutomaticActionsAreNotAsked: D9. A scheduled backup of a protected
// project runs with nobody there to confirm it.
func TestAutomaticActionsAreNotAsked(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put("")
	ctx := context.Background()
	if _, err := f.mem.SetProjectProtected(ctx, f.sc.project.ID, true, f.now); err != nil {
		t.Fatal(err)
	}
	f.srv.SweepDatabases(ctx)
	f.srv.databaseRuns.background.Wait()
	if f.storage.count() == 0 {
		t.Fatal("the scheduled backup did not run")
	}
}
