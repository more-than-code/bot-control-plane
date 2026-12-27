package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// passCheck gives tok's session a passkey check, which deleting a project or
// an organization needs of someone who has a passkey (api-v1 v1.96, v1.122).
func passCheck(t *testing.T, w *world, tok string) {
	t.Helper()
	w.srv.ConsoleOrigin = testConsoleOrigin
	addPasskey(t, w, tok, passkeytest.New(testConsoleOrigin), "Phone")
}

type deleteCase struct {
	name, msg string
	path      func(store.Project) string
	exists    func(*world, store.Project) error
	row       func(*testing.T, *world, store.Project) store.AuditEntry
}

var deleteCases = []deleteCase{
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
}

// TestDeleteNeedsPasskey is api-v1 v1.96: deleting a project or an
// organization needs a passkey check of this session from someone who has a
// passkey; the role comes first.
func TestDeleteNeedsPasskey(t *testing.T) {
	for _, c := range deleteCases {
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
				if row := c.row(t, w, sc.project); row.Decision != audit.DecisionDenied || row.ErrorCode == nil || *row.ErrorCode != "step_up_required" {
					t.Fatalf("%s: audit %+v", step, row)
				}
			}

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

// TestDeleteWithoutPasskey is api-v1 v1.122: someone who has no passkey
// deletes without one, except a protected project or the organization of one.
func TestDeleteWithoutPasskey(t *testing.T) {
	for _, c := range deleteCases {
		t.Run(c.name, func(t *testing.T) {
			setup := func(t *testing.T) (*pkWorld, store.Project, string, func(code string)) {
				pw := newPKWorld(t)
				w := pw.world
				owner := w.user("owner@ex.com", "Owner")
				sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
				tok := w.token(owner.ID)
				return pw, sc.project, tok, func(code string) {
					t.Helper()
					if _, env := w.do(tok, http.MethodDelete, c.path(sc.project), ""); env.Code != code {
						t.Fatalf("%s, want %s", env.Code, code)
					}
					if gone := c.exists(w, sc.project) != nil; gone != (code == "ok") {
						t.Fatalf("%s: gone %v", code, gone)
					}
				}
			}
			allowed := func(t *testing.T, w *world, p store.Project) {
				t.Helper()
				if row := c.row(t, w, p); row.Decision != audit.DecisionAllowed || !strings.Contains(string(row.Detail), `"passkey":"none"`) {
					t.Fatalf("audit %+v", row)
				}
			}

			t.Run("none", func(t *testing.T) {
				pw, project, _, del := setup(t)
				del("ok")
				allowed(t, pw.world, project)
			})
			t.Run("none, on a server without passkeys", func(t *testing.T) {
				pw, _, _, del := setup(t)
				pw.srv.ConsoleOrigin = ""
				del("ok")
			})
			t.Run("lost ones, once their removal is due", func(t *testing.T) {
				pw, _, tok, del := setup(t)
				addPasskey(t, pw.world, tok, passkeytest.New(testConsoleOrigin), "Phone")
				pw.advance(6 * time.Minute)
				if status, env, _ := pkCall(t, pw.world, tok, http.MethodPost, "/v1/me/passkeys/removal", ""); env.Code != "ok" {
					t.Fatal(status, env)
				}
				del("step_up_required")
				pw.advance(25 * time.Hour)
				del("ok")
			})
			t.Run("not known", func(t *testing.T) {
				pw, _, _, del := setup(t)
				pw.srv.Store = passkeysUnread{pw.srv.Store}
				del("error")
			})
			t.Run("protected", func(t *testing.T) {
				pw, project, tok, del := setup(t)
				if _, err := pw.mem.SetProjectProtected(context.Background(), project.ID, true, pw.at); err != nil {
					t.Fatal(err)
				}
				del("step_up_required")
				passCheck(t, pw.world, tok)
				del("ok")
			})
		})
	}
}

// passkeysUnread is a store that cannot read passkeys.
type passkeysUnread struct{ store.Store }

func (passkeysUnread) ListPasskeys(context.Context, uuid.UUID) ([]store.Passkey, error) {
	return nil, errors.New("no answer")
}
