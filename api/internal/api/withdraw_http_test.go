package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func withdrawPath(id string) string { return "/v1/requests/" + id + "/withdraw" }

// TestWithdrawRequest: the agent of the person takes back an open link, once,
// and it can no longer be filled, declined or found among the open ones.
func TestWithdrawRequest(t *testing.T) {
	f := newVRFixture(t)
	withdraw := func(tok, id string, status int, code, state string) envelope {
		t.Helper()
		got, env := f.call(t, tok, http.MethodPost, withdrawPath(id), "")
		if got != status || env.Code != code {
			t.Fatalf("withdraw %d %s %q, want %d %s", got, env.Code, env.Msg, status, code)
		}
		if state != "" {
			if p := objectPayload(t, env); len(p) != 2 || p["type"] != "value" || p["state"] != state {
				t.Fatalf("payload %v, want %s", p, state)
			}
		}
		return env
	}
	id := f.create(t, f.mcp, "NEW", "why")
	hash, _ := requestHash(id, false)
	audits := func() []map[string]any { return f.rows(t, audit.ActionRequestWithdraw) }

	withdraw(f.tok, id, http.StatusForbidden, "forbidden", "")
	for _, tok := range []string{tokenKind(t, f.w, f.admin.ID, store.KindDelegated), tokenKind(t, f.w, f.viewer.ID, store.KindDelegated)} {
		withdraw(tok, id, http.StatusNotFound, "not_found", "")
	}
	for _, bad := range []string{strings.Repeat("A", 43), requestHandle(hash), "x"} {
		withdraw(f.mcp, bad, http.StatusNotFound, "not_found", "")
	}
	if status, _ := f.call(t, "", http.MethodPost, withdrawPath(id), ""); status != http.StatusUnauthorized {
		t.Fatalf("no token %d", status)
	}
	if got := f.state(t, id); got != "pending" || len(audits()) != 0 {
		t.Fatalf("state %s, audits %v", got, audits())
	}

	// Another AI app of the same person may take it back too.
	withdraw(tokenKind(t, f.w, f.owner.ID, store.KindDelegated), id, http.StatusOK, "ok", "withdrawn")
	withdraw(f.mcp, id, http.StatusOK, "ok", "withdrawn")
	if got := f.state(t, id); got != "withdrawn" {
		t.Fatalf("state %s", got)
	}
	if p := f.page(t, id); p["state"] != "withdrawn" {
		t.Fatalf("page %v", p)
	}
	for _, path := range []string{"/fill", "/decline"} {
		body := ""
		if path == "/fill" {
			body = `{"value":"never-saved-1234"}`
		}
		status, env := f.call(t, f.tok, http.MethodPost, "/v1/value-requests/"+id+path, body)
		if status != http.StatusConflict || env.Msg != store.ErrRequestWithdrawn.Error() {
			t.Fatalf("%s after it: %d %q", path, status, env.Msg)
		}
	}
	if _, env := f.call(t, f.tok, http.MethodGet, "/v1/me/requests", ""); len(objectPayload(t, env)["items"].([]any)) != 0 {
		t.Fatal("still among the open requests")
	}
	rows := audits()
	if len(rows) != 1 || len(rows[0]) != 2 || rows[0]["type"] != "value" || rows[0]["request"] != auditRequestRef(hash) {
		t.Fatalf("audits %v", rows)
	}
	for _, a := range f.w.mem.AllAudits() {
		if raw, _ := json.Marshal(a); strings.Contains(string(raw), id) {
			t.Fatal("the id is in an audit row")
		}
	}

	// Closed already: the state it has, and no second row.
	declined := f.create(t, f.mcp, "NEW", "why")
	f.call(t, f.tok, http.MethodPost, "/v1/value-requests/"+declined+"/decline", "")
	withdraw(f.mcp, declined, http.StatusOK, "ok", "declined")
	filled := f.create(t, f.mcp, "NEW", "why")
	if status, env := f.call(t, f.tok, http.MethodPost, "/v1/value-requests/"+filled+"/fill", `{"value":"saved-value-1234"}`); status != http.StatusOK {
		t.Fatalf("fill %d %s", status, env.Msg)
	}
	if env := withdraw(f.mcp, filled, http.StatusConflict, "conflict", "filled"); env.Msg != msgWithdrawAnswered {
		t.Fatalf("message %q", env.Msg)
	}
	expired := f.create(t, f.mcp, "LATER", "why")
	at := f.w.srv.now().Add(store.RequestTTL)
	f.w.srv.Now = func() time.Time { return at }
	withdraw(tokenKind(t, f.w, f.owner.ID, store.KindDelegated), expired, http.StatusOK, "ok", "expired")
	if len(audits()) != 1 {
		t.Fatalf("audits %v", audits())
	}
}

// TestWithdrawWhileAnswering: an approval of a setup or a removal that runs
// is not stopped.
func TestWithdrawWhileAnswering(t *testing.T) {
	c := newRemovalCast(t)
	removal := strings.TrimPrefix(c.ask(t, c.agentTok, c.dead(t, "gone")), "/v1/removal-requests/")
	setup, _ := c.create(t, c.agentTok, c.fullBody())
	for id, runs := range map[string]*setupRuns{removal: &c.w.srv.removalRuns, setup: &c.w.srv.setupRuns} {
		hash, _ := requestHash(id, false)
		if !runs.begin(hash) {
			t.Fatal("begin")
		}
		c.call(t, c.agentTok, http.MethodPost, withdrawPath(id), "", http.StatusConflict, "conflict")
		runs.end(hash)
		c.call(t, c.agentTok, http.MethodPost, withdrawPath(id), "", http.StatusOK, "ok")
	}
	c.call(t, c.ownerTok, http.MethodPost, "/v1/removal-requests/"+removal+"/decline", "", http.StatusConflict, "conflict")
	c.call(t, c.ownerTok, http.MethodPost, "/v1/setup-requests/"+setup+"/approve", `{}`, http.StatusConflict, "conflict")
	rows := auditsOf(c.hfCast, audit.ActionRequestWithdraw)
	if len(rows) != 2 {
		t.Fatalf("audits %+v", rows)
	}
	for _, row := range rows {
		if row.OrgID == nil || *row.OrgID != c.sc.project.OrgID {
			t.Fatalf("row %+v", row)
		}
	}
}
