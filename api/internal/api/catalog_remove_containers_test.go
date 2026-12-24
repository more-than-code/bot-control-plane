package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.79 (DD f76v): delete can remove the entry's containers first,
// and a deleted entry's leftover container can be removed from one host.

type removeCast struct {
	w       *world
	sc      scene
	owner   store.User
	viewer  store.User
	console string
	tok     string
	project string
	host    string
	tasks   *taskLog
	mu      sync.Mutex
	refuse  bool
}

func newRemoveCast(t *testing.T) *removeCast {
	return newRemoveCastPrograms(t, allowImages())
}

func newRemoveCastPrograms(t *testing.T, programs map[string]any) *removeCast {
	t.Helper()
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	viewer := w.user("v@ex.com", "V")
	c := &removeCast{w: w, owner: owner, viewer: viewer}
	c.sc = w.scene(owner, w.user("a@ex.com", "A"), viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	c.console = w.token(owner.ID)
	c.tok = tokenKind(t, w, owner.ID, store.KindDelegated)
	c.project = c.sc.project.ID.String()
	c.host = c.sc.host.ID.String()
	createImage(t, w, c.console, c.sc.project.ID, "web", `{"kind":"service","image":"nginx"}`)
	conn := helloAgent(t, w, c.sc.host, c.sc.credPlain, c.sc.credID, programs, nil)
	c.tasks = watchTasks(t, conn, func(msg map[string]any) map[string]any {
		c.mu.Lock()
		refuse := c.refuse
		c.mu.Unlock()
		if refuse {
			return map[string]any{"v": 1, "type": "task_reject", "task_id": msg["task_id"], "error_code": "policy_denied"}
		}
		return map[string]any{"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded",
			"payload": map[string]any{"status": map[string]any{"container": "proj-web", "state": "missing", "restart_count": 0, "ports": []int{}}}}
	})
	return c
}

// report stores one services report of the host: web owned by its entry,
// or, after the delete, the same container as a discovered row.
func (c *removeCast) report(t *testing.T, owned bool) {
	t.Helper()
	c.reportNamed(t, "proj-web", owned)
}

func (c *removeCast) reportNamed(t *testing.T, name string, owned bool) {
	t.Helper()
	item := store.Discovered{Name: name, Kind: "container", ContainerName: &name}
	if owned {
		item.Owner = &store.DiscoveredOwner{Kind: "image", Project: "proj", Entry: "web"}
	}
	if err := c.w.mem.UpsertDiscovered(context.Background(), c.sc.host.ID, []store.Discovered{item}, c.w.now, true, true); err != nil {
		t.Fatal(err)
	}
}

func (c *removeCast) setRefuse(v bool) {
	c.mu.Lock()
	c.refuse = v
	c.mu.Unlock()
}

func (c *removeCast) entryExists(t *testing.T) bool {
	t.Helper()
	_, err := c.w.mem.GetCatalogEntry(context.Background(), c.sc.project.ID, "web")
	return err == nil
}

func removedHosts(t *testing.T, env envelope) []any {
	t.Helper()
	list, _ := objectPayload(t, env)["containers_removed"].([]any)
	return list
}

func TestDelegatedDeleteRemovesContainers(t *testing.T) {
	c := newRemoveCast(t)
	c.report(t, true)
	path := catalogItem(c.sc.project.ID, "web")

	status, env, _ := mustCall(t, c.w, c.tok, http.MethodDelete, path, confirmBody("plain-1"))
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	_, plan, _ := healthPlanOf(t, env)
	if want := "will delete image entry web; its grants are removed; running containers are not stopped; its container is still on pi4 and is not stopped or removed (ask with remove_containers to remove it first)"; plan != want {
		t.Fatalf("plain plan %q", plan)
	}

	// The same key cannot be reused for the other delete.
	status, env, _ = mustCall(t, c.w, c.tok, http.MethodDelete, path, `{"idempotency_key":"plain-1","remove_containers":true}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", msgKeyReused)

	status, env, _ = mustCall(t, c.w, c.tok, http.MethodDelete, path, `{"idempotency_key":"rc-1","remove_containers":true}`)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id, plan, _ := healthPlanOf(t, env)
	if want := "will delete image entry web; its grants are removed; first its container is stopped and removed on pi4 (volumes are kept); if a host cannot remove it, the entry is not deleted"; plan != want {
		t.Fatalf("remove plan %q", plan)
	}
	if c.tasks.count() != 0 {
		t.Fatal("the plan contacted the host")
	}

	// A host that refuses keeps the entry and the plan.
	c.setRefuse(true)
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("rc-1"))
	if status != http.StatusForbidden || env.Code != "forbidden" ||
		env.Msg != "web was not deleted, because its container could not be removed on pi4: the host refused this under its policy (runner.toml). Fix that host, then delete again." {
		t.Fatalf("refused %d %s %q", status, env.Code, env.Msg)
	}
	if !c.entryExists(t) {
		t.Fatal("a refused remove deleted the entry")
	}

	c.setRefuse(false)
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("rc-1"))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	hosts := removedHosts(t, env)
	first, _ := hosts[0].(map[string]any)
	if len(hosts) != 1 || first["host_id"] != c.host || first["host_name"] != "pi4" {
		t.Fatalf("removed %#v", hosts)
	}
	if c.entryExists(t) {
		t.Fatal("entry kept after its containers were removed")
	}
	if c.tasks.count() != 2 {
		t.Fatalf("tasks %d", c.tasks.count())
	}
	task := c.tasks.raw(1)
	spec, _ := task["spec"].(map[string]any)
	if task["kind"] != "image_remove" || spec["project"] != "proj" || spec["entry"] != "web" {
		t.Fatalf("task %#v", task)
	}
	// The stored answer replays.
	status, env, _ = mustCall(t, c.w, c.tok, http.MethodDelete, path, `{"idempotency_key":"rc-1","remove_containers":true}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if len(removedHosts(t, env)) != 1 {
		t.Fatalf("replay %#v", env.Payload)
	}
	rows := auditRows(t, c.w, c.sc.project.ID)
	if auditViaForName(t, rows, audit.ActionCatalogDelete, "web") != audit.ViaMCP {
		t.Fatal("delete not audited via mcp")
	}
}

func TestConsoleDeleteRemovesContainers(t *testing.T) {
	c := newRemoveCast(t)
	c.report(t, true)
	path := catalogItem(c.sc.project.ID, "web")
	status, env, _ := mustCall(t, c.w, c.console, http.MethodDelete, path, `{"remove_containers":`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid json")
	c.setRefuse(true)
	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, path, `{"remove_containers":true}`)
	if status != http.StatusForbidden || !c.entryExists(t) {
		t.Fatalf("refused %d %s", status, env.Msg)
	}
	c.setRefuse(false)
	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, path, `{"remove_containers":true}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if len(removedHosts(t, env)) != 1 || c.entryExists(t) {
		t.Fatalf("console delete %#v", env.Payload)
	}
}

func TestRemoveLeftoverContainer(t *testing.T) {
	c := newRemoveCast(t)
	c.report(t, true)
	leftover := "/v1/projects/" + c.project + "/hosts/" + c.host + "/services/web/remove"

	// While the entry exists, the catalog remove route is the one to use.
	status, env, _ := mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody("lo-0"))
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "catalog entry web exists: remove its container with the catalog remove route (MCP remove_entry)")

	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, catalogItem(c.sc.project.ID, "web"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	// The host's next report lists the container as discovered.
	c.report(t, false)

	status, env, _ = mustCall(t, c.w, c.w.token(c.viewer.ID), http.MethodPost, leftover, confirmBody("lo-v"))
	if status != http.StatusForbidden {
		t.Fatalf("viewer %d %s", status, env.Code)
	}
	status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, "/v1/projects/"+c.project+"/hosts/"+c.host+"/services/api/remove", confirmBody("lo-x"))
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "that host reports no Deploybot container of api in this project")

	status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody("lo-1"))
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id, plan, _ := healthPlanOf(t, env)
	if plan != "will stop and remove the container of deleted entry web on pi4; its volumes are kept" {
		t.Fatalf("plan %q", plan)
	}
	if c.tasks.count() != 0 {
		t.Fatal("the plan contacted the host")
	}
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("lo-1"))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if len(removedHosts(t, env)) != 1 || c.tasks.count() != 1 {
		t.Fatalf("confirm %#v tasks %d", env.Payload, c.tasks.count())
	}
	task := c.tasks.raw(0)
	spec, _ := task["spec"].(map[string]any)
	if task["kind"] != "image_remove" || spec["project"] != "proj" || spec["entry"] != "web" {
		t.Fatalf("task %#v", task)
	}
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("lo-1"))
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "this confirmation was already used")

	// A console session removes it directly.
	status, env, _ = mustCall(t, c.w, c.console, http.MethodPost, leftover, confirmBody("lo-2"))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if c.tasks.count() != 2 {
		t.Fatalf("tasks %d", c.tasks.count())
	}
	rows := auditRows(t, c.w, c.sc.project.ID)
	found := false
	for _, row := range rows {
		if row.Action == audit.ActionCatalogRemove && row.Decision == audit.DecisionAllowed {
			found = true
		}
	}
	if !found {
		t.Fatal("leftover remove not audited")
	}
}

// TestRemoveContainersNeedDeployAccess: a host where the project has only
// metrics access is a refusal, on the console delete, the delegated
// confirm and the leftover route (review of PR 173).
func TestRemoveContainersNeedDeployAccess(t *testing.T) {
	c := newRemoveCast(t)
	c.report(t, true)
	path := catalogItem(c.sc.project.ID, "web")
	// A plan issued while the project could deploy there.
	status, env, _ := mustCall(t, c.w, c.tok, http.MethodDelete, path, `{"idempotency_key":"acc-1","remove_containers":true}`)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id, _, _ := healthPlanOf(t, env)
	if _, _, err := c.w.mem.PutHostAccess(context.Background(), c.sc.host.ID, c.sc.project.ID, "metrics", c.owner.ID, c.w.now); err != nil {
		t.Fatal(err)
	}
	want := "web was not deleted, because its container could not be removed on pi4: " + reasonNoDeployAccess + ". Fix that host, then delete again."
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("acc-1"))
	if status != http.StatusForbidden || env.Code != "forbidden" || env.Msg != want {
		t.Fatalf("delegated confirm %d %s %q", status, env.Code, env.Msg)
	}
	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, path, `{"remove_containers":true}`)
	if status != http.StatusForbidden || env.Msg != want {
		t.Fatalf("console delete %d %q", status, env.Msg)
	}
	if !c.entryExists(t) || c.tasks.count() != 0 {
		t.Fatalf("entry kept %v, tasks %d", c.entryExists(t), c.tasks.count())
	}
	// The leftover route, after the entry is deleted and reported as discovered.
	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, path, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	c.report(t, false)
	leftover := "/v1/projects/" + c.project + "/hosts/" + c.host + "/services/web/remove"
	for _, tok := range []string{c.tok, c.console} {
		status, env, _ = mustCall(t, c.w, tok, http.MethodPost, leftover, confirmBody("acc-lo-"+tok[:4]))
		mustHTTP(t, status, env, http.StatusNotFound, "not_found", "that host reports no Deploybot container of web in this project")
	}
	if c.tasks.count() != 0 {
		t.Fatalf("tasks %d", c.tasks.count())
	}
}

func removePrevPrograms() map[string]any {
	p := allowImages()
	p["remove_prev"] = true
	return p
}

const leftoverPrevPlan = "will stop and remove the previous copy of deleted entry web on pi4; its volumes are kept"

// api-v1 v1.86 (DD 3zvq): a host that has only a deleted entry's previous
// container can be cleared, by MCP and by a console session.
func TestRemoveLeftoverPrevious(t *testing.T) {
	c := newRemoveCastPrograms(t, removePrevPrograms())
	leftover := "/v1/projects/" + c.project + "/hosts/" + c.host + "/services/web/remove"
	c.reportNamed(t, "proj-web-prev", true)
	status, env, _ := mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody("pv-0"))
	if status != http.StatusConflict || env.Code != "conflict" {
		t.Fatalf("entry exists %d %s", status, env.Code)
	}
	status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, catalogItem(c.sc.project.ID, "web"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	// The row stays owned until the next report, then it is discovered.
	for i, owned := range []bool{true, false} {
		c.reportNamed(t, "proj-web-prev", owned)
		key := "pv-" + string(rune('a'+i))
		status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody(key))
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		id, plan, _ := healthPlanOf(t, env)
		if plan != leftoverPrevPlan {
			t.Fatalf("owned %v plan %q", owned, plan)
		}
		if owned {
			continue
		}
		status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody(key))
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		if len(removedHosts(t, env)) != 1 || c.tasks.count() != 1 {
			t.Fatalf("confirm %#v tasks %d", env.Payload, c.tasks.count())
		}
	}
	spec, _ := c.tasks.raw(0)["spec"].(map[string]any)
	if spec["project"] != "proj" || spec["entry"] != "web" || len(spec) != 2 {
		t.Fatalf("spec %#v", spec)
	}
	status, env, _ = mustCall(t, c.w, c.console, http.MethodPost, leftover, confirmBody("pv-c"))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	// Another project's previous container is not this one's.
	c.reportNamed(t, "other-web-prev", false)
	status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody("pv-d"))
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "that host reports no Deploybot container of web in this project")

	// The Host answer never carries the flag.
	_, _, raw := mustCall(t, c.w, c.console, http.MethodGet, "/v1/hosts/"+c.host, "")
	if strings.Contains(raw, "remove_prev") {
		t.Fatalf("host answer shows remove_prev: %s", raw)
	}
}

// An older agent would answer success and leave the container: refused at
// the plan, and at the confirm of a plan made before a downgrade.
func TestRemoveLeftoverPreviousOldAgent(t *testing.T) {
	c := newRemoveCast(t)
	leftover := "/v1/projects/" + c.project + "/hosts/" + c.host + "/services/web/remove"
	c.reportNamed(t, "proj-web-prev", true)
	status, env, _ := mustCall(t, c.w, c.console, http.MethodDelete, catalogItem(c.sc.project.ID, "web"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	for i, owned := range []bool{true, false} {
		c.reportNamed(t, "proj-web-prev", owned)
		for _, tok := range []string{c.tok, c.console} {
			status, env, _ = mustCall(t, c.w, tok, http.MethodPost, leftover, confirmBody("old-"+string(rune('a'+i))))
			mustHTTP(t, status, env, http.StatusConflict, "unsupported_agent", reasonNoRemovePrev)
		}
	}
	setPrograms(t, c.w, c.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, Docker: true, RemovePrev: true})
	status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, leftover, confirmBody("old-plan"))
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id, _, _ := healthPlanOf(t, env)
	setPrograms(t, c.w, c.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, Docker: true})
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("old-plan"))
	mustHTTP(t, status, env, http.StatusConflict, "unsupported_agent", reasonNoRemovePrev)
	if c.tasks.count() != 0 {
		t.Fatalf("tasks %d", c.tasks.count())
	}
}

// The plans name the previous copy only for an agent that removes it.
func TestRemovePlansNamePreviousCopy(t *testing.T) {
	for _, with := range []bool{true, false} {
		programs, live, onHost, leftover := allowImages(), "", "", ""
		if with {
			programs = removePrevPrograms()
			live = "; its previous copy is removed too, so a later rollback pulls that version from the registry again"
			onHost = "; its previous copy is removed too on pi4"
			leftover = "; its previous copy is removed too"
		}
		c := newRemoveCastPrograms(t, programs)
		c.report(t, true)
		item := catalogItem(c.sc.project.ID, "web")
		status, env, _ := mustCall(t, c.w, c.tok, http.MethodPost, item+"/remove", `{"host_id":"`+c.host+`","idempotency_key":"live-1"}`)
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		if _, plan, _ := healthPlanOf(t, env); plan != "will remove web on pi4"+live {
			t.Fatalf("live %q", plan)
		}
		status, env, _ = mustCall(t, c.w, c.tok, http.MethodDelete, item, `{"idempotency_key":"del-1","remove_containers":true}`)
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		if _, plan, _ := healthPlanOf(t, env); plan != "will delete image entry web; its grants are removed; first its container is stopped and removed on pi4 (volumes are kept)"+onHost+"; if a host cannot remove it, the entry is not deleted" {
			t.Fatalf("delete %q", plan)
		}
		status, env, _ = mustCall(t, c.w, c.console, http.MethodDelete, item, "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		c.report(t, false)
		status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, "/v1/projects/"+c.project+"/hosts/"+c.host+"/services/web/remove", confirmBody("lo-1"))
		mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
		if _, plan, _ := healthPlanOf(t, env); plan != "will stop and remove the container of deleted entry web on pi4"+leftover+"; its volumes are kept" {
			t.Fatalf("leftover %q", plan)
		}
	}
}
