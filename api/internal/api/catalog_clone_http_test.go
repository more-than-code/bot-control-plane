package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.66: clone a catalog entry (docs/spec-catalog-clone.md).

const cloneSourceSpec = `{"kind":"service","image":"nginx:1.27","ports":[{"host":8080,"container":80,"public":false}],` +
	`"env":{"MODE":"prod"},"env_sets":["db"],"volumes":[{"name":"data","target":"/data","read_only":false}],` +
	`"secret_env":{"TOKEN":{"fill":true},"SIGNING":{"generate":{"kind":"hex"}},"DB":"db.POSTGRES_PASSWORD"}}`

func cloneCast(t *testing.T) catalogCast {
	t.Helper()
	c := newCatalogCast(t)
	c.w.srv.Secrets = testBox(t)
	putEnv(t, c.w, c.console, c.sc.project.ID.String(), "db", "POSTGRES_PASSWORD=pw-1\n")
	createImage(t, c.w, c.console, c.sc.project.ID, "web", cloneSourceSpec)
	return c
}

func clonePath(c catalogCast, source string) string {
	return catalogItem(c.sc.project.ID, source) + "/clone"
}

// privateValue opens one stored private key, for comparing copies.
func privateValue(t *testing.T, c catalogCast, entry, key string) (string, store.EnvMaterial) {
	t.Helper()
	set := catalog.PrivateSet(entry)
	mats, err := c.w.mem.ListEnvMaterial(context.Background(), c.sc.project.ID, set)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mats {
		if m.Key == key {
			plain, err := c.w.srv.openEnv(t.Context(), c.sc.project.ID, set, m)
			if err != nil {
				t.Fatal(err)
			}
			return plain, m
		}
	}
	t.Fatalf("no %s.%s", set, key)
	return "", store.EnvMaterial{}
}

func TestCatalogCloneConsole(t *testing.T) {
	c := cloneCast(t)
	item := catalogItem(c.sc.project.ID, "web")
	status, env := c.w.do(c.console, http.MethodPut, item+"/permissions", `{"grants":[{"subject":"role:viewer","actions":["logs","deploy"]}]}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	status, env, raw := mustCall(t, c.w, c.console, http.MethodPost, clonePath(c, "web"), `{"name":"web-2"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	got := objectPayload(t, env)
	if got["name"] != "web-2" || got["cloned_from"] != "web" || got["command_display"] != "docker.io/library/nginx:1.27" {
		t.Fatalf("clone %s", raw)
	}
	warnings := anyStrings(t, got["warnings"].([]any))
	if len(warnings) != 1 || warnings[0] != "host port 8080 is also published by web; change it before deploying both on one host" {
		t.Fatalf("warnings %v", warnings)
	}
	spec := got["spec"].(map[string]any)
	secret := spec["secret_env"].(map[string]any)
	if secret["TOKEN"] != "@web-2.TOKEN" || secret["SIGNING"] != "@web-2.SIGNING" || secret["DB"] != "db.POSTGRES_PASSWORD" {
		t.Fatalf("secret_env %v", secret)
	}
	vols := spec["volumes"].([]any)
	if len(vols) != 1 || vols[0].(map[string]any)["name"] != "web-2-data" || vols[0].(map[string]any)["target"] != "/data" {
		t.Fatalf("volumes %v", vols)
	}
	if env := spec["env"].(map[string]any); env["MODE"] != "prod" {
		t.Fatalf("env %v", env)
	}
	if sets := spec["env_sets"].([]any); len(sets) != 1 || sets[0] != "db" {
		t.Fatalf("env_sets %v", sets)
	}
	if strings.Contains(raw, "pw-1") {
		t.Fatal("answer holds a value")
	}

	// Private keys: values copied and re-sealed for the new set; flags kept,
	// nothing waits to be revealed.
	srcSigning, _ := privateValue(t, c, "web", "SIGNING")
	cloneSigning, m := privateValue(t, c, "web-2", "SIGNING")
	if srcSigning == "" || cloneSigning != srcSigning || !m.Generated || m.NeedsValue {
		t.Fatalf("SIGNING copy %v", m)
	}
	if _, m := privateValue(t, c, "web-2", "TOKEN"); !m.NeedsValue || m.Generated {
		t.Fatalf("TOKEN copy %v", m)
	}
	status, env, raw = mustCall(t, c.w, c.console, http.MethodGet, catalogItem(c.sc.project.ID, "web-2"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if !strings.Contains(raw, `{"key":"SIGNING","is_secret":true,"needs_value":false,"reveal_pending":false,"generated":true,"can_reveal":true}`) {
		t.Fatalf("private_keys %s", raw)
	}

	// Default grants, not the source's.
	status, env, raw = mustCall(t, c.w, c.console, http.MethodGet, catalogItem(c.sc.project.ID, "web-2")+"/permissions", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if !strings.Contains(raw, `{"subject":"role:viewer","actions":["logs"]}`) {
		t.Fatalf("grants copied %s", raw)
	}

	// Audit: catalog.create with cloned_from and the private key names.
	var detail map[string]any
	for _, row := range auditRows(t, c.w, c.sc.project.ID) {
		if row.Action == audit.ActionCatalogCreate && strings.Contains(string(row.Detail), `"web-2"`) {
			detail = detailMap(t, row.Detail)
		}
	}
	if detail["cloned_from"] != "web" || len(anyStrings(t, detail["private_keys"].([]any))) != 2 {
		t.Fatalf("audit %v", detail)
	}

	// Name taken, name rules, volume length, unknown source.
	status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "web"), `{"name":"web-2"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "conflict")
	for _, name := range []string{"", "Web", "web-prev", "web-"} {
		status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "web"), `{"name":"`+name+`"}`)
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid name")
	}
	long := strings.Repeat("a", 44)
	status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "web"), `{"name":"`+long+`"}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "volume data becomes "+long+"-data, longer than 48 characters; pick a shorter name")
	status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "web"), `{"name":"x","other":1}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid json")
	status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "nope"), `{"name":"x"}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")

	// Owner only, as create.
	status, env = c.w.do(c.w.token(c.admin.ID), http.MethodPost, clonePath(c, "web"), `{"name":"by-admin"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	if catalogNameCount(t, c, "by-admin") != 0 {
		t.Fatal("admin cloned")
	}

	// The clone deploys on its own: its secret_env resolves from its own set.
	status, env = c.w.do(c.console, http.MethodPost, clonePath(c, "web-2"), `{"name":"web-3"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	if spec := objectPayload(t, env)["spec"].(map[string]any); spec["volumes"].([]any)[0].(map[string]any)["name"] != "web-3-web-2-data" {
		t.Fatalf("second clone volumes %v", spec["volumes"])
	}
	if v, _ := privateValue(t, c, "web-3", "SIGNING"); v != srcSigning {
		t.Fatal("clone of a clone lost the value")
	}
}

func TestCatalogCloneProgram(t *testing.T) {
	c := newCatalogCast(t)
	path := catalogCollection(c.sc.project.ID)
	body := `{"name":"dev","kind":"program","command":"MODE=dev pnpm run 'dev server'","dir":"/home/joe/app","run_as":"joe","env":{"A":"1"},"port":5173}`
	status, env, _ := mustCall(t, c.w, c.console, http.MethodPost, path, body)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	src := objectPayload(t, env)

	status, env, raw := mustCall(t, c.w, c.console, http.MethodPost, clonePath(c, "dev"), `{"name":"dev-2"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	got := objectPayload(t, env)
	if got["kind"] != "program" || got["command_display"] != src["command_display"] || got["spec_hash"] != src["spec_hash"] {
		t.Fatalf("program clone %s (source %v)", raw, src)
	}
	a, _ := json.Marshal(src["spec"])
	b, _ := json.Marshal(got["spec"])
	if string(a) != string(b) {
		t.Fatalf("spec %s != %s", b, a)
	}
	warnings := anyStrings(t, got["warnings"].([]any))
	if len(warnings) != 1 || warnings[0] != "port 5173 is also used by dev; change it before running both on one host" {
		t.Fatalf("warnings %v", warnings)
	}

	// Programs are edited in the console: MCP cannot clone one.
	status, env = c.w.do(c.tok, http.MethodPost, clonePath(c, "dev"), `{"name":"dev-3","idempotency_key":"k1"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", programEntriesConsole)
}

func TestCatalogCloneDelegated(t *testing.T) {
	c := cloneCast(t)
	path := clonePath(c, "web")
	status, env := c.w.do(c.tok, http.MethodPost, path, `{"name":"web-2"}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid idempotency_key")

	status, env, _ = mustCall(t, c.w, c.tok, http.MethodPost, path, `{"name":"web-2","idempotency_key":"clone-1"}`)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	id, plan, _ := healthPlanOf(t, env)
	want := "will clone web as web-2 in Proj (service, image docker.io/library/nginx:1.27); " +
		"private keys copied with their values: @web-2.SIGNING, @web-2.TOKEN; " +
		"volumes start empty: data → web-2-data; " +
		"host port 8080 is also published by web; change it before deploying both on one host; " +
		"routes, permissions and health checks are not copied"
	if plan != want {
		t.Fatalf("plan %q", plan)
	}
	if catalogNameCount(t, c, "web-2") != 0 {
		t.Fatal("plan created the entry")
	}
	// Same key, same body: the same plan.
	status, env = c.w.do(c.tok, http.MethodPost, path, `{"name":"web-2","idempotency_key":"clone-1"}`)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	if objectPayload(t, env)["confirmation_id"] != id {
		t.Fatal("replay minted a new plan")
	}

	status, env, raw := mustCall(t, c.w, c.tok, http.MethodPost, "/v1/confirmations/"+id, confirmBody("clone-1"))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	got := objectPayload(t, env)
	if got["name"] != "web-2" || got["cloned_from"] != "web" || len(got["warnings"].([]any)) != 1 || len(anyStrings(t, got["my_actions"].([]any))) == 0 {
		t.Fatalf("confirm %s", raw)
	}
	if a, _ := privateValue(t, c, "web", "SIGNING"); func() string { b, _ := privateValue(t, c, "web-2", "SIGNING"); return b }() != a {
		t.Fatal("value not copied")
	}
	// The plan's key replays the stored answer after the entry exists.
	status, env = c.w.do(c.tok, http.MethodPost, path, `{"name":"web-2","idempotency_key":"clone-1"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	status, env = c.w.do(c.tok, http.MethodPost, path, `{"name":"web-2","idempotency_key":"clone-other"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "conflict")

	rows := auditRows(t, c.w, c.sc.project.ID)
	if auditViaForName(t, rows, audit.ActionCatalogCreate, "web-2") != audit.ViaMCP {
		t.Fatal("applied clone was not via mcp")
	}
	issued := issuedDetails(t, rows)
	if len(issued) != 1 || issued[0]["action"] != "clone" || issued[0]["name"] != "web-2" {
		t.Fatalf("issued %v", issued)
	}

	// A plan is bound to the source: a changed source refuses the confirm.
	status, env = c.w.do(c.tok, http.MethodPost, path, `{"name":"web-3","idempotency_key":"clone-2"}`)
	mustHTTP(t, status, env, http.StatusAccepted, "ok", "ok")
	stale, _, _ := healthPlanOf(t, env)
	changed := strings.Replace(cloneSourceSpec, "nginx:1.27", "nginx:1.28", 1)
	changed = strings.Replace(changed, `{"fill":true}`, `"@web.TOKEN"`, 1)
	changed = strings.Replace(changed, `{"generate":{"kind":"hex"}}`, `"@web.SIGNING"`, 1)
	status, env = c.w.do(c.console, http.MethodPut, catalogItem(c.sc.project.ID, "web"), catalogImagePutBody(changed, ""))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = c.w.do(c.tok, http.MethodPost, "/v1/confirmations/"+stale, confirmBody("clone-2"))
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "web changed since the plan; ask for a new one")
	if catalogNameCount(t, c, "web-3") != 0 {
		t.Fatal("stale plan applied")
	}
}

// TestCatalogCloneJobAndRoutes: a job clones as a job, and routes stay with
// the source (a hostname is unique across the instance).
func TestCatalogCloneJobAndRoutes(t *testing.T) {
	c := newEdgeCast(t)
	w := c.w
	c.verifiedDomain(t, "example.com")
	createImage(t, w, c.tok, c.sc.project.ID, "web", webSpec)
	c.planAndConfirm(t, c.tok, "web", `[{"hostname":"app.example.com","port":8788}]`, "r1")

	status, env, raw := mustCall(t, w, c.tok, http.MethodPost, catalogItem(c.sc.project.ID, "web")+"/clone", `{"name":"web-2"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	if objectPayload(t, env)["name"] != "web-2" {
		t.Fatalf("clone %s", raw)
	}
	status, env, raw = mustCall(t, w, c.tok, http.MethodGet, c.entryPath("web-2"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if routes, ok := objectPayload(t, env)["items"].([]any); !ok || len(routes) != 0 {
		t.Fatalf("routes copied %s", raw)
	}
	status, env, raw = mustCall(t, w, c.tok, http.MethodGet, c.entryPath("web"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if routes, ok := objectPayload(t, env)["items"].([]any); !ok || len(routes) != 1 {
		t.Fatalf("source routes %s", raw)
	}

	job := `{"kind":"job","image":"busybox:1.36","command":["sh","-c","echo hi"],"timeout_sec":120}`
	createImage(t, w, c.tok, c.sc.project.ID, "migrate", job)
	src := createImageGet(t, w, c.tok, c.sc.project.ID, "migrate")
	status, env, raw = mustCall(t, w, c.tok, http.MethodPost, catalogItem(c.sc.project.ID, "migrate")+"/clone", `{"name":"migrate-2"}`)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	got := objectPayload(t, env)
	spec := got["spec"].(map[string]any)
	if got["kind"] != "image" || spec["kind"] != "job" || spec["timeout_sec"] != float64(120) || got["spec_hash"] != src["spec_hash"] {
		t.Fatalf("job clone %s (source %v)", raw, src)
	}
	if warnings := got["warnings"].([]any); len(warnings) != 0 {
		t.Fatalf("job warnings %v", warnings)
	}
}
