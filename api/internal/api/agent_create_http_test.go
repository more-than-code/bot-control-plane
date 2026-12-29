package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// A delegated (MCP) session creates an organization and projects (api-v1
// v1.99, docs/spec-mcp-create-org-project.md).

func TestAgentCreatesOrgAndProject(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	agent := tokenKind(t, w, owner.ID, store.KindDelegated)
	status, env := w.do(agent, http.MethodPost, "/v1/orgs", `{"name":"Deploybot Demo","handle":"demo-org"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	org := objectPayload(t, env)
	if org["role"] != "owner" || org["handle"] != "demo-org" {
		t.Fatalf("org %#v", org)
	}
	path := "/v1/orgs/" + org["id"].(string) + "/projects"
	status, env = w.do(agent, http.MethodPost, path, `{"name":"Demo S01"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	if p := objectPayload(t, env); p["slug"] != "demo-s01" || p["org_id"] != org["id"] || p["role"] != "owner" {
		t.Fatalf("project %#v", p)
	}
	for _, action := range []string{audit.ActionOrgCreate, audit.ActionProjectCreate} {
		if rows := domainAudits(w, action); len(rows) != 1 || rows[0].Via != audit.ViaMCP || rows[0].Decision != audit.DecisionAllowed {
			t.Fatalf("%s rows %+v", action, rows)
		}
	}
	// The older route that picks the organization stays the console's.
	status, env = w.do(agent, http.MethodPost, "/v1/projects", `{"name":"Nope"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
}

func TestAgentProjectCreateRoles(t *testing.T) {
	fx := newAccessFixture(t)
	path := "/v1/orgs/" + fx.home.OrgID.String() + "/projects"
	member, outsider := fx.w.user("m@ex.com", "M"), fx.w.user("o@ex.com", "O")
	if _, err := seedOrgMember(t.Context(), fx.w.mem, fx.home.OrgID, member.ID, "member", member.ID, fx.w.now); err != nil {
		t.Fatal(err)
	}
	status, env := fx.w.do(tokenKind(t, fx.w, member.ID, store.KindDelegated), http.MethodPost, path, `{"name":"Nope"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	status, env = fx.w.do(tokenKind(t, fx.w, outsider.ID, store.KindDelegated), http.MethodPost, path, `{"name":"Nope"}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
}

func TestAgentCreateLimits(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	agent, console := tokenKind(t, w, owner.ID, store.KindDelegated), w.token(owner.ID)
	now := w.now
	w.srv.Now = func() time.Time { return now }
	create := func(tok, path, name string) (int, envelope) {
		return w.do(tok, http.MethodPost, path, `{"name":"`+name+`"}`)
	}

	setLimits(t, w.srv, map[string]string{limits.AgentOrgs: "2", limits.AgentProjects: "3"})

	// A refused body does not use up a create.
	status, env := create(agent, "/v1/orgs", "")
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid name")
	var org string
	for n := range 2 {
		status, env = create(agent, "/v1/orgs", fmt.Sprintf("Org %d", n))
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
		org = objectPayload(t, env)["id"].(string)
	}
	status, env = create(agent, "/v1/orgs", "One more")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	status, env = create(console, "/v1/orgs", "By hand")
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")

	// Projects have their own count.
	path := "/v1/orgs/" + org + "/projects"
	for n := range 3 {
		status, env = create(agent, path, fmt.Sprintf("P %d", n))
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	}
	status, env = create(agent, path, "One more")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	status, env = create(console, path, "By hand")
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")

	now = now.Add(time.Hour)
	status, env = create(agent, path, "One more")
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	status, env = create(agent, "/v1/orgs", "One more")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
}
