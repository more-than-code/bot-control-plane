package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// passCheck gives tok's session a passkey check, which deleting a project or
// an organization needs (api-v1 v1.96).
func passCheck(t *testing.T, w *world, tok string) {
	t.Helper()
	w.srv.ConsoleOrigin = testConsoleOrigin
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Phone")
}

// TestDeleteNeedsPasskey is api-v1 v1.96: deleting a project or an
// organization needs a passkey check of this session; the role comes first.
func TestDeleteNeedsPasskey(t *testing.T) {
	for _, c := range []struct {
		name, msg string
		path              func(store.Project) string
		exists            func(*world, store.Project) error
		denied            func(*testing.T, *world, store.Project) store.AuditEntry
	}{
		{"project", msgProjectDeleteStepUp,
			func(p store.Project) string { return "/v1/projects/" + p.ID.String() },
			func(w *world, p store.Project) error {
				_, err := w.mem.GetProject(context.Background(), p.ID)
				return err
			},
			func(t *testing.T, w *world, p store.Project) store.AuditEntry {
				return latestAudit(t, w, p.ID, audit.ActionProjectDelete)
			}},
		{"organization", msgOrgDeleteStepUp,
			func(p store.Project) string { return "/v1/orgs/" + p.OrgID.String() },
			func(w *world, p store.Project) error {
				_, err := w.mem.GetProject(context.Background(), p.ID)
				return err
			},
			func(t *testing.T, w *world, p store.Project) store.AuditEntry {
				rows, _, err := w.mem.ListOrgAudit(context.Background(), p.OrgID, 50, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, row := range rows {
					if row.Action == audit.ActionOrgDelete {
						return row
					}
				}
				t.Fatal("no audit row")
				return store.AuditEntry{}
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			pw := newPKWorld(t)
			w := pw.world
			owner, admin := w.user("owner@ex.com", "Owner"), w.user("a@ex.com", "A")
			sc := w.scene(owner, admin, w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
			tok, path := w.token(owner.ID), c.path(sc.project)
			refused := func(tok, step string) {
				t.Helper()
				status, env := w.do(tok, http.MethodDelete, path, "")
				mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", c.msg)
				if err := c.exists(w, sc.project); err != nil {
					t.Fatalf("%s: a refused delete changed something: %v", step, err)
				}
				if row := c.denied(t, w, sc.project); row.Decision != audit.DecisionDenied || row.ErrorCode == nil || *row.ErrorCode != "step_up_required" {
					t.Fatalf("%s: audit %+v", step, row)
				}
			}

			refused(tok, "no passkey")
			phone := passkeytest.New(testConsoleOrigin)
			addPasskey(t, w, tok, phone, "Phone")
			refused(w.token(owner.ID), "another session")
			pw.advance(6 * time.Minute)
			refused(tok, "an old check")

			// The role comes first: an admin with a check is refused as before.
			adminTok := w.token(admin.ID)
			for _, checked := range []bool{false, true} {
				if checked {
					addPasskey(t, w, adminTok, passkeytest.New(testConsoleOrigin), "Phone")
				}
				if _, env := w.do(adminTok, http.MethodDelete, path, ""); env.Code == "ok" || env.Code == "step_up_required" {
					t.Fatalf("admin, checked %v: %s", checked, env.Code)
				}
			}
			if _, env := w.do(tokenKind(t, w, owner.ID, store.KindDelegated), http.MethodDelete, path, ""); env.Code != "forbidden" {
				t.Fatalf("MCP session: %s", env.Code)
			}

			if status, env := passkeyCheck(t, w, tok, phone); env.Code != "ok" {
				t.Fatal(status, env)
			}
			status, env := w.do(tok, http.MethodDelete, path, "")
			mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
			if err := c.exists(w, sc.project); err == nil {
				t.Fatal("the project is still there")
			}
		})
	}
}
