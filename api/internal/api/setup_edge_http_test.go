package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The host_edge step of a setup request (api-v1 v1.111,
// docs/spec-setup-edge-on.md).

// managedEdge is a host the console may change, with the edge allowed or not.
func managedEdge(hash string, allowed bool) map[string]any {
	p := managedPrograms(hash)
	p["images"] = true
	p["edge"] = edgePrograms(allowed)["edge"]
	return p
}

// answerEdge accepts a policy change and applies an edge config.
func answerEdge(spec map[string]any) (map[string]any, time.Duration) {
	payload := `{"state":"accepted","new_hash":"` + policyNew + `"}`
	if hash, ok := spec["config_hash"].(string); ok {
		payload = `{"outcome":"applied","config_hash":"` + hash + `"}`
	}
	return succeed(payload)(spec)
}

func newEdgeSetup(t *testing.T, programs map[string]any) *setupCast {
	t.Helper()
	c := newSetupCast(t, nil)
	// The hub runs the hook apart from the hello. The first connect waits for
	// it: a late one would send the config again after an approval.
	hooked := make(chan struct{}, 1)
	c.w.hub.SetEdgeHook(func(hostID uuid.UUID, hello bool) {
		c.w.srv.EdgeHook(hostID, hello)
		select {
		case hooked <- struct{}{}:
		default:
		}
	})
	t.Cleanup(c.w.srv.waitEdges)
	c.setReply(answerEdge)
	if programs != nil {
		c.connect(t, programs)
		waitFor(t, func() bool { return len(hooked) == 1 })
	}
	return c
}

// edgeOn is the create body that asks for the edge of the scene's host.
func (c *setupCast) edgeOn(extra map[string]any) string {
	body := map[string]any{
		"project": map[string]any{"id": c.sc.project.ID.String()}, "host_id": c.sc.host.ID.String(), "edge_on": true,
	}
	for k, v := range extra {
		body[k] = v
	}
	b, _ := json.Marshal(body)
	return string(b)
}

// reconnect drops the host's connection and says hello with programs.
func (c *hfCast) reconnect(t *testing.T, programs map[string]any) {
	t.Helper()
	c.conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return c.w.srv.hostStatus(c.sc.host) != "online" })
	c.connect(t, programs)
}

// edgeConfigs counts the edge configs sent to the host.
func (c *hfCast) edgeConfigs() int {
	n := 0
	for _, spec := range c.taskSpecs() {
		if spec["config_hash"] != nil {
			n++
		}
	}
	return n
}

func (c *setupCast) read(t *testing.T, id string) map[string]any {
	t.Helper()
	c.w.srv.waitEdges()
	return objectPayload(t, c.call(t, c.agentTok, http.MethodGet, "/v1/setup-requests/"+id, "", http.StatusOK, "ok"))
}

// settlePolicy moves the server's clock past a policy change that never
// reported back.
func (c *setupCast) settlePolicy() {
	later := c.w.now.Add(hostPolicySettle + time.Second)
	c.w.srv.Now = func() time.Time { return later }
}

// lastStep is the last step of a SetupRequest object or page.
func lastStep(payload map[string]any) map[string]any {
	steps := payload["steps"].([]any)
	return steps[len(steps)-1].(map[string]any)
}

// edgeDetail is "status: detail" of the last step's edge.
func edgeDetail(t *testing.T, payload map[string]any) string {
	t.Helper()
	edge, ok := lastStep(payload)["detail"].(map[string]any)["edge"].(map[string]any)
	if !ok {
		t.Fatalf("no edge in %v", lastStep(payload))
	}
	return edge["status"].(string) + ": " + edge["detail"].(string)
}

// occupy reports a program of the host's own on port 443.
func (c *setupCast) occupy(t *testing.T, ports ...int) {
	t.Helper()
	list := []store.Discovered{}
	if len(ports) > 0 {
		list = append(list, store.Discovered{Kind: "systemd", Name: "nginx.service", Ports: ports})
	}
	if err := c.w.mem.UpsertDiscovered(context.Background(), c.sc.host.ID, list, c.w.now, true, true); err != nil {
		t.Fatal(err)
	}
}

func TestSetupEdgeCreate(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	env := c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", `{"project":{"name":"New"},"edge_on":true}`, http.StatusBadRequest, "bad_request")
	if env.Msg != msgSetupNeedsHost {
		t.Fatalf("msg %q", env.Msg)
	}
	// It asks for the policy line too, and runs last.
	_, created := c.create(t, c.agentTok, c.edgeOn(map[string]any{"access": "deploy", "domain": map[string]any{"domain_id": c.domain.ID.String(), "pattern": "@"}}))
	if s := stepStates(t, created); s != "host_access=already domain=proposed host_policy=proposed host_edge=proposed" {
		t.Fatalf("steps %s", s)
	}
	policy := created["steps"].([]any)[2].(map[string]any)["detail"].(map[string]any)
	if policy["edge"] != true || policy["project"] != nil || edgeDetail(t, created) != "off: " {
		t.Fatalf("policy %v, edge %s", policy, edgeDetail(t, created))
	}
	// Allowing it alone still does not ask to turn it on.
	_, created = c.create(t, c.agentTok, c.edgeOn(map[string]any{"edge_on": false, "policy": map[string]any{"edge": true}}))
	if s := stepStates(t, created); s != "host_policy=proposed" {
		t.Fatalf("steps %s", s)
	}
}

// One Approve allows the edge and turns it on; it starts when the host has
// loaded its new policy, with no second tap.
func TestSetupEdgeWithPolicyLine(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	id, created := c.create(t, c.agentTok, c.edgeOn(nil))
	now := lastStep(c.page(t, id))["now"].(map[string]any)
	if now["can_run"] != true || now["available"] != false || now["adds_policy"] != true || now["enabled"] != false || now["occupant"] != "" || len(now["routes"].([]any)) != 0 {
		t.Fatalf("now %v", now)
	}
	got := c.approve(t, id, stepIDs(t, created)...)
	if s := stepStates(t, got); s != "host_policy=done host_edge=done" || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	if s := edgeDetail(t, got); s != "pending: "+msgEdgeWaitsPolicy {
		t.Fatalf("after approve %q", s)
	}
	if s := edgeDetail(t, c.read(t, id)); s != "pending: "+msgEdgeWaitsPolicy || c.edgeConfigs() != 0 {
		t.Fatalf("waiting %q, %d configs", s, c.edgeConfigs())
	}
	rows := auditsOf(c.hfCast, audit.ActionEdgeEnable)
	if len(rows) != 1 || rows[0].Decision != audit.DecisionAllowed || !strings.Contains(string(rows[0].Detail), `"via":"setup_request"`) || !strings.Contains(string(rows[0].Detail), `"setup_request":"`) {
		t.Fatalf("audit %+v", rows)
	}
	c.reconnect(t, managedEdge(policyNew, true))
	waitFor(t, func() bool { return c.edgeConfigs() == 1 })
	if s := edgeDetail(t, c.read(t, id)); s != "applied: " {
		t.Fatalf("after hello %q", s)
	}
}

// The host kept its old policy: the switch waits and nothing is sent.
func TestSetupEdgePolicyRolledBack(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	id, created := c.create(t, c.agentTok, c.edgeOn(nil))
	c.approve(t, id, stepIDs(t, created)...)
	c.reconnect(t, managedEdge(policyBase, false))
	c.settlePolicy()
	if s := edgeDetail(t, c.read(t, id)); s != "pending: "+msgEdgeUnavailable || c.edgeConfigs() != 0 {
		t.Fatalf("%q, %d configs", s, c.edgeConfigs())
	}
}

// Only the policy step of the same Approve lets the switch go ahead of the
// host's report: a stored done from an earlier one does not.
func TestSetupEdgeRetryReadsTheHost(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	id, created := c.create(t, c.agentTok, c.edgeOn(nil))
	steps := stepIDs(t, created)
	c.occupy(t, 443)
	now := lastStep(c.page(t, id))["now"].(map[string]any)
	if now["can_run"] != false || !strings.HasPrefix(now["occupant"].(string), "port 443 is used by") || now["reason"] != now["occupant"] {
		t.Fatalf("now %v", now)
	}
	got := c.approve(t, id, steps...)
	if s := stepStates(t, got); s != "host_policy=done host_edge=failed" || got["state"] != "pending" || lastStep(got)["error_code"] != "conflict" {
		t.Fatalf("approve %s", s)
	}
	c.occupy(t)
	// The host has not reported yet.
	if got = c.approve(t, id, steps...); lastStep(got)["message"] != msgEdgeWaitsPolicy || lastStep(got)["error_code"] != "bad_request" {
		t.Fatalf("while it waits %v", lastStep(got))
	}
	// It kept its old policy.
	c.reconnect(t, managedEdge(policyBase, false))
	c.occupy(t)
	c.settlePolicy()
	if got = c.approve(t, id, steps...); lastStep(got)["state"] != "failed" || lastStep(got)["message"] != msgEdgeUnavailable {
		t.Fatalf("after a rollback %v", lastStep(got))
	}
	if edge, _ := c.w.mem.GetHostEdge(context.Background(), c.sc.host.ID); edge.Enabled {
		t.Fatal("the switch is on")
	}
}

func TestSetupEdgeAllowedHost(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, true))
	id, created := c.create(t, c.agentTok, c.edgeOn(nil))
	if s := stepStates(t, created); s != "host_policy=already host_edge=proposed" {
		t.Fatalf("steps %s", s)
	}
	got := c.approve(t, id, store.StepHostEdge)
	if s := stepStates(t, got); s != "host_policy=already host_edge=done" || got["state"] != "approved" {
		t.Fatalf("approve %s", s)
	}
	if s := edgeDetail(t, c.read(t, id)); s != "applied: " || c.edgeConfigs() != 1 {
		t.Fatalf("%q, %d configs", s, c.edgeConfigs())
	}
	// Already on: no request is made.
	again := objectPayload(t, c.call(t, c.agentTok, http.MethodPost, c.org+"/setup-requests", c.edgeOn(nil), http.StatusOK, "ok"))
	if again["request_id"] != nil || stepStates(t, again) != "host_policy=already host_edge=already" {
		t.Fatalf("again %v", again)
	}
}

// Without the policy row the edge step is refused by its own route.
func TestSetupEdgePolicyUnticked(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	id, _ := c.create(t, c.agentTok, c.edgeOn(nil))
	got := c.approve(t, id, store.StepHostEdge)
	if s := stepStates(t, got); s != "host_policy=skipped host_edge=failed" || lastStep(got)["message"] != msgEdgeUnavailable {
		t.Fatalf("approve %s %v", s, lastStep(got))
	}
}

func TestSetupEdgeNeedsRoot(t *testing.T) {
	c := newEdgeSetup(t, edgePrograms(false))
	id, created := c.create(t, c.agentTok, c.edgeOn(nil))
	if now := lastStep(c.page(t, id))["now"].(map[string]any); now["can_run"] != false || now["adds_policy"] != false || now["reason"] != msgEdgeUnavailable {
		t.Fatalf("now %v", now)
	}
	got := c.approve(t, id, stepIDs(t, created)...)
	snippet, _ := got["steps"].([]any)[0].(map[string]any)["detail"].(map[string]any)["snippet"].(string)
	if s := stepStates(t, got); s != "host_policy=needs_root host_edge=failed" || got["state"] != "pending" || !strings.Contains(snippet, "edge = true") {
		t.Fatalf("approve %s, snippet %q", s, snippet)
	}
	// The root added the line: the same link turns the edge on.
	c.reconnect(t, edgePrograms(true))
	if got = c.approve(t, id, store.StepHostEdge); lastStep(got)["state"] != "done" || got["state"] != "approved" {
		t.Fatalf("retry %v", lastStep(got))
	}
	// A host that reports the line needs nothing from its root, also when the
	// console may not change its policy.
	if err := c.w.mem.RevokeHost(context.Background(), c.sc.host.ID, c.w.now); err != nil {
		t.Fatal(err)
	}
	arm := joinHost(t, c.w, c.sc.project.OrgID, c.owner.ID, "arm-1")
	arm.setReply(answerEdge)
	arm.connect(t, edgePrograms(true))
	_, created = c.create(t, c.agentTok, c.edgeOn(map[string]any{"host_id": arm.sc.host.ID.String()}))
	if s := stepStates(t, created); s != "host_policy=already host_edge=proposed" {
		t.Fatalf("steps %s", s)
	}
}

// The page lists every address that goes live, also of a project the request
// does not name, and says when allowing the edge starts it.
func TestSetupEdgePageRoutes(t *testing.T) {
	c := newEdgeSetup(t, managedEdge(policyBase, false))
	ctx := context.Background()
	if _, err := c.w.mem.PutDomainAssignments(ctx, c.sc.project.OrgID, c.domain.ID, []store.DomainAssignment{{ProjectID: c.sc.project.ID, Pattern: "*"}}); err != nil {
		t.Fatal(err)
	}
	createImage(t, c.w, c.ownerTok, c.sc.project.ID, "web", webSpec)
	e := edgeCast{w: c.w, sc: c.sc, owner: c.owner, tok: c.ownerTok, org: c.org}
	e.planAndConfirm(t, c.ownerTok, "web", `[{"hostname":"app.tutored.app","port":8788}]`, "r1")
	c.conn.Close(websocket.StatusNormalClosure, "")
	waitFor(t, func() bool { return c.w.srv.hostStatus(c.sc.host) != "online" })
	c.connectHello(t, map[string]any{"agent_version": "0.2.12", "programs": managedEdge(policyBase, false), "services": []any{ownedWeb(18788)}})

	body := map[string]any{"project": map[string]any{"name": "New"}}
	id, created := c.create(t, c.agentTok, c.edgeOn(body))
	routes := func(step map[string]any) []any { r, _ := step["now"].(map[string]any)["routes"].([]any); return r }
	page := c.page(t, id)
	got := routes(lastStep(page))
	want := map[string]any{"hostname": "app.tutored.app", "path_prefix": "/", "project_id": c.sc.project.ID.String(), "project": c.sc.project.Name, "entry": "web"}
	if len(got) != 1 {
		t.Fatalf("routes %v", got)
	}
	for k, v := range want {
		if got[0].(map[string]any)[k] != v {
			t.Fatalf("route %v, want %v", got[0], want)
		}
	}
	policy := page["steps"].([]any)[1].(map[string]any)["now"].(map[string]any)
	if policy["edge_starts"] != nil {
		t.Fatalf("policy now %v", policy)
	}
	// The agent's own read has no list.
	if b, _ := json.Marshal(c.read(t, id)); strings.Contains(string(b), "app.tutored.app") {
		t.Fatalf("agent read %s", b)
	}
	c.approve(t, id, stepIDs(t, created)...)

	// The switch is on and the policy was rolled back: allowing the edge again
	// starts it, and the policy step says so.
	c.settlePolicy()
	id, _ = c.create(t, c.agentTok, `{"project":{"id":"`+c.sc.project.ID.String()+`"},"host_id":"`+c.sc.host.ID.String()+`","policy":{"edge":true}}`)
	step := lastStep(c.page(t, id))
	if step["now"].(map[string]any)["edge_starts"] != true || len(routes(step)) != 1 {
		t.Fatalf("policy step %v", step)
	}
}

func TestSetupEdgeSeveralHosts(t *testing.T) {
	c := newEdgeSetup(t, nil)
	arms := c.fleet(t, 3, nil)
	for _, h := range arms {
		h.setReply(answerEdge)
	}
	arms[0].connect(t, managedEdge(policyBase, true))
	arms[1].connect(t, managedEdge(policyBase, false))
	ids := hostIDs(arms) // arm-3 is offline
	id, created := c.create(t, c.agentTok, onHosts(map[string]any{"name": "Fleet"}, ids, map[string]any{"edge_on": true}))
	want := []string{"create_project"}
	for _, kind := range []string{"host_policy@", "host_edge@"} {
		for _, h := range ids {
			want = append(want, kind+h)
		}
	}
	if got := stepIDs(t, created); !slices.Equal(got, want) {
		t.Fatalf("ids %v", got)
	}
	got := c.approve(t, id, want...)
	// The offline host's edge waits behind its policy; the others go on.
	if s := stepStates(t, got); s != "create_project=done host_policy=already host_policy=done host_policy=failed host_edge=done host_edge=done host_edge=proposed" || got["state"] != "pending" {
		t.Fatalf("approve %s", s)
	}
	arms[2].connect(t, managedEdge(policyBase, false))
	got = c.approve(t, id, want...)
	if s := stepStates(t, got); !strings.HasSuffix(s, "host_edge=done host_edge=done host_edge=done") || got["state"] != "approved" {
		t.Fatalf("retry %s", s)
	}
	removeHost(t, c.w, arms[2].sc.host.ID)
	if edge := lastStep(c.read(t, id))["detail"].(map[string]any)["edge"]; edge != nil {
		t.Fatalf("a removed host's edge %v", edge)
	}
}

// A guarded host asks for the passkey before the edge goes on.
func TestSetupEdgeGuard(t *testing.T) {
	g := newGuardWorld(t)
	setPrograms(t, g.world, g.sc.host.ID, &store.HostPrograms{Edge: &store.HostEdgePolicy{Enabled: true}})
	agent, _ := g.connect(t, g.owner.ID, "claude", g.at)
	c := &setupCast{hfCast: &hfCast{w: g.world, sc: g.sc}, org: "/v1/orgs/" + g.sc.project.OrgID.String()}
	other, err := g.mem.CreateProject(context.Background(), g.sc.project.OrgID, g.owner.ID, "Other", "other", g.now)
	if err != nil {
		t.Fatal(err)
	}
	status, env := g.do(agent, http.MethodPost, c.org+"/setup-requests", c.edgeOn(map[string]any{"project": map[string]any{"id": other.ID.String()}}))
	if status != http.StatusCreated {
		t.Fatalf("create %d %+v", status, env)
	}
	path := "/v1/setup-requests/" + objectPayload(t, env)["request_id"].(string) + "/approve"
	if status, env = g.do(g.token(g.owner.ID), http.MethodPost, path, approveBody(store.StepHostEdge)); status != http.StatusForbidden || env.Code != "step_up_required" {
		t.Fatalf("without a check %d %+v", status, env)
	}
	if status, env = g.do(g.checked(t, g.owner.ID), http.MethodPost, path, approveBody(store.StepHostEdge)); status != http.StatusOK || lastStep(objectPayload(t, env))["state"] != "done" {
		t.Fatalf("with a check %d %+v", status, env)
	}
	g.srv.waitEdges()
}
