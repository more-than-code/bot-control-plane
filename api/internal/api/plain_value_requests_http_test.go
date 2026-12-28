package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Plain value requests (api-v1 v1.128, docs/spec-plain-value-requests.md).

const plainEntrySpec = `{"kind":"service","image":"nginx","env":{"MODE":"prod"},"env_sets":["svc"],"secret_env":{"PRIV":{"fill":true}}}`

const plainClientID = "Iv1-example-client-id"

// newPlainFixture is the value request fixture with the image entry web and
// the program entry job.
func newPlainFixture(t *testing.T) vrFixture {
	t.Helper()
	f := newVRFixture(t)
	createImage(t, f.w, f.tok, f.sc.project.ID, "web", plainEntrySpec)
	createProgram(t, f.w, f.tok, f.sc.project.ID, "job", "pnpm", false)
	return f
}

func (f vrFixture) entryPath() string { return catalogItem(f.sc.project.ID, "web") }

// ask opens a request on path and returns its id.
func (f vrFixture) ask(t *testing.T, path, body string) string {
	t.Helper()
	status, env := f.call(t, f.mcp, http.MethodPost, path+"/value-requests", body)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id, _ := objectPayload(t, env)["request_id"].(string)
	return id
}

func (f vrFixture) page(t *testing.T, id string) map[string]any {
	t.Helper()
	status, env := f.call(t, f.tok, http.MethodGet, reqPath(id)+"/fill", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	return objectPayload(t, env)
}

func (f vrFixture) save(t *testing.T, id, value string) (int, envelope) {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"value": value})
	return f.call(t, f.tok, http.MethodPost, reqPath(id)+"/fill", string(raw))
}

// entryEnv is the entry's inline env as tok reads it.
func (f vrFixture) entryEnv(t *testing.T, tok string) map[string]any {
	t.Helper()
	spec, _ := createImageGet(t, f.w, tok, f.sc.project.ID, "web")["spec"].(map[string]any)
	env, _ := spec["env"].(map[string]any)
	return env
}

// lastAudit is the detail of the newest row of action.
func (f vrFixture) lastAudit(t *testing.T, action string) map[string]any {
	t.Helper()
	var found map[string]any
	for _, row := range f.w.mem.AllAudits() {
		if row.Action == action {
			found = nil
			if err := json.Unmarshal(row.Detail, &found); err != nil {
				t.Fatal(err)
			}
		}
	}
	if found == nil {
		t.Fatalf("no %s row", action)
	}
	return found
}

func TestPlainRequestForASet(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, envPath(f.project, "svc"), `{"key":"GITHUB_CLIENT_ID","plain":true,"reason":"sign-in"}`)
	if d := f.lastAudit(t, audit.ActionEnvSetValueRequested); d["plain"] != true || d["set"] != "svc" || d["key"] != "GITHUB_CLIENT_ID" || len(d) != 4 {
		t.Fatalf("audit %v", d)
	}
	status, env := f.call(t, f.mcp, http.MethodGet, reqPath(id), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := objectPayload(t, env); got["plain"] != true || got["set"] != "svc" || got["entry"] != nil {
		t.Fatalf("read %v", got)
	}
	if page := f.page(t, id); page["plain"] != true || page["replace"] != false || page["entry"] != nil {
		t.Fatalf("page %v", page)
	}
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if out := objectPayload(t, env); out["state"] != "filled" || len(out) != 1 {
		t.Fatalf("answer %v", out)
	}
	if d := f.lastAudit(t, audit.ActionEnvSetKeyPut); d["plain"] != true || d["via"] != "value_request" || d["set"] != "svc" || d["replaced"] != nil {
		t.Fatalf("audit %v", d)
	}
	f.assertNoValue(t, plainClientID)

	// An admin reads it back; a viewer and an AI app do not.
	for name, c := range map[string]struct {
		tok  string
		sees bool
	}{"admin": {f.adminT, true}, "viewer": {f.viewerT, false}, "agent": {f.mcp, false}} {
		_, _, raw := mustCall(t, f.w, c.tok, http.MethodGet, envPath(f.project, "svc"), "")
		if strings.Contains(raw, plainClientID) != c.sees {
			t.Errorf("%s: %s", name, raw)
		}
	}

	// A second plain request replaces it, and says so; one without plain is
	// refused as before. The link works once.
	status, env = f.save(t, id, "again")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrRequestUsed.Error())
	status, env = f.call(t, f.mcp, http.MethodPost, vrPath(f.project, "svc"), `{"key":"GITHUB_CLIENT_ID"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", keyHasValueMsg("GITHUB_CLIENT_ID"))
	id = f.ask(t, envPath(f.project, "svc"), `{"key":"GITHUB_CLIENT_ID","plain":true}`)
	if page := f.page(t, id); page["replace"] != true {
		t.Fatalf("page %v", page)
	}
	status, env = f.save(t, id, "Iv1-second")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if d := f.lastAudit(t, audit.ActionEnvSetKeyPut); d["replaced"] != true {
		t.Fatalf("audit %v", d)
	}
	if snap := envSnap(t, f.w, f.sc.project.ID, "svc"); !strings.Contains(snap, "Iv1-second") || strings.Contains(snap, plainClientID) {
		t.Fatalf("set %s", snap)
	}
}

func TestPlainRequestForAnEntry(t *testing.T) {
	f := newPlainFixture(t)
	before := createImageGet(t, f.w, f.tok, f.sc.project.ID, "web")
	id := f.ask(t, f.entryPath(), `{"key":"GITHUB_CLIENT_ID","plain":true}`)
	if d := f.lastAudit(t, audit.ActionEnvSetValueRequested); d["plain"] != true || d["entry"] != "web" || d["set"] != nil || len(d) != 4 {
		t.Fatalf("audit %v", d)
	}
	status, env := f.call(t, f.mcp, http.MethodGet, reqPath(id), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := objectPayload(t, env); got["plain"] != true || got["set"] != "" || got["entry"] != "web" {
		t.Fatalf("read %v", got)
	}
	if page := f.page(t, id); page["plain"] != true || page["set"] != "" || page["entry"] != "web" || page["replace"] != false {
		t.Fatalf("page %v", page)
	}
	_, _, raw := mustCall(t, f.w, f.tok, http.MethodGet, "/v1/me/requests", "")
	if !strings.Contains(raw, `"subject":"web.GITHUB_CLIENT_ID"`) {
		t.Fatalf("open requests %s", raw)
	}
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if out := objectPayload(t, env); out["state"] != "filled" || len(out) != 1 {
		t.Fatalf("answer %v", out)
	}

	// The one key is added and nothing else in the spec moves. Everyone who
	// opens the entry reads it, an AI app included.
	for name, tok := range map[string]string{"owner": f.tok, "viewer": f.viewerT, "agent": f.mcp} {
		if env := f.entryEnv(t, tok); env["GITHUB_CLIENT_ID"] != plainClientID || env["MODE"] != "prod" || len(env) != 2 {
			t.Errorf("%s: env %v", name, env)
		}
	}
	after := createImageGet(t, f.w, f.tok, f.sc.project.ID, "web")
	spec := func(e map[string]any) string {
		s, _ := e["spec"].(map[string]any)
		delete(s, "env")
		out, _ := json.Marshal(s)
		return string(out)
	}
	if spec(before) != spec(after) || before["spec_hash"] == after["spec_hash"] {
		t.Fatalf("spec\n%s\n%s", spec(before), spec(after))
	}
	d := f.lastAudit(t, audit.ActionCatalogUpdate)
	if d["plain"] != true || d["via"] != "value_request" || d["name"] != "web" || d["key"] != "GITHUB_CLIENT_ID" ||
		d["old_spec_hash"] != before["spec_hash"] || d["spec_hash"] != after["spec_hash"] {
		t.Fatalf("audit %v", d)
	}
	f.assertNoValue(t, plainClientID)

	// The same edit in the console gives the same spec_hash.
	status, env = f.call(t, f.tok, http.MethodPut, f.entryPath(), `{"kind":"image","spec":{"kind":"service","image":"nginx","env":{"MODE":"prod","GITHUB_CLIENT_ID":"`+plainClientID+`"},"env_sets":["svc"],"secret_env":{"PRIV":"@web.PRIV"}}}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if h := objectPayload(t, env)["spec_hash"]; h != after["spec_hash"] {
		t.Fatalf("hash %v, by hand %v", after["spec_hash"], h)
	}
	id = f.ask(t, f.entryPath(), `{"key":"GITHUB_CLIENT_ID","plain":true}`)
	if page := f.page(t, id); page["replace"] != true {
		t.Fatalf("page %v", page)
	}
}

func TestPlainRequestRefusedWhenAsking(t *testing.T) {
	f := newPlainFixture(t)
	putKey(t, f.w, f.tok, f.project, "svc", "SPH", "x", nil)
	if !f.w.mem.SetNeedsValue(f.sc.project.ID, "svc", "SPH") {
		t.Fatal("no SPH")
	}
	set, job := envPath(f.project, "svc"), catalogItem(f.sc.project.ID, "job")
	before := stored(f.w.mem)
	for _, c := range []struct {
		name, path, body string
		status           int
		msg              string
	}{
		{"a secret key", set, `{"key":"HAS","plain":true}`, 409, "HAS is a secret; ask for it without plain"},
		{"a secret placeholder", set, `{"key":"SPH","plain":true}`, 409, "SPH is a secret; ask for it without plain"},
		{"a secret name", set, `{"key":"DB_PASSWORD","plain":true}`, 400, "DB_PASSWORD looks like a secret; ask for it without plain"},
		{"generate", set, `{"key":"NEW","plain":true,"generate":{}}`, 400, msgPlainGenerate},
		{"a secret of the entry", f.entryPath(), `{"key":"PRIV","plain":true}`, 409, "PRIV is a secret; ask for it without plain"},
		{"a secret of a set the entry uses", f.entryPath(), `{"key":"HAS","plain":true}`, 409, "HAS is a secret; ask for it without plain"},
		{"a secret placeholder of that set", f.entryPath(), `{"key":"SPH","plain":true}`, 409, "SPH is a secret; ask for it without plain"},
		{"a secret name, entry", f.entryPath(), `{"key":"API_KEY","plain":true}`, 400, "API_KEY looks like a secret; ask for it without plain"},
		{"generate, entry", f.entryPath(), `{"key":"NEW","plain":true,"generate":{}}`, 400, msgPlainGenerate},
		{"a reserved name", f.entryPath(), `{"key":"PATH","plain":true}`, 400, "PATH is reserved"},
		{"a name that changes what runs", f.entryPath(), `{"key":"NODE_OPTIONS","plain":true}`, 400, "this variable changes what the program runs"},
		{"a program", job, `{"key":"MODE","plain":true}`, 400, msgPlainProgram},
		{"no entry", catalogItem(f.sc.project.ID, "gone"), `{"key":"MODE","plain":true}`, 404, "not found"},
	} {
		status, env := f.call(t, f.mcp, http.MethodPost, c.path+"/value-requests", c.body)
		if status != c.status || env.Msg != c.msg {
			t.Errorf("%s: %d %s %q", c.name, status, env.Code, env.Msg)
		}
	}
	if stored(f.w.mem) != before {
		t.Fatal("a refused request changed something")
	}
	// A plain key of that set may be overridden. A path name is not a secret's
	// name, and viewers cannot ask.
	f.ask(t, f.entryPath(), `{"key":"PLAIN","plain":true}`)
	f.ask(t, f.entryPath(), `{"key":"APP_KEY_FILE","plain":true}`)
	status, env := f.call(t, f.viewerT, http.MethodPost, f.entryPath()+"/value-requests", `{"key":"MODE","plain":true}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
}

// plainSecretForms are values rule 4 refuses, put together here so that no scanner
// takes this file for a leak.
func plainSecretForms() map[string]string {
	a := strings.Repeat("a1", 20)
	return map[string]string{
		"private key": "-----BEGIN RSA PRIVATE " + "KEY-----" + a, "openssh key": "-----BEGIN OPENSSH PRIVATE " + "KEY-----" + a,
		"address": "postgres://app:" + "hunter2@db.example.com/app", "address without a user": "redis://:" + "hunter2@cache:6379",
		"github": "gh" + "p_" + a, "github fine-grained": "github" + "_pat_" + a, "gitlab": "gl" + "pat-" + a, "slack": "xo" + "xb-" + a,
		"stripe": "sk" + "_live_" + a, "stripe restricted": "rk" + "_test_" + a, "npm": "np" + "m_" + a, "docker": "dckr" + "_pat_" + a,
		"deploybot": "bot" + "_join_" + a, "inside text": "use gh" + "p_" + a + " here",
	}
}

func TestPlainRequestRefusesASecretValue(t *testing.T) {
	f := newPlainFixture(t)
	for place, path := range map[string]string{"set": envPath(f.project, "svc"), "entry": f.entryPath()} {
		id := f.ask(t, path, `{"key":"CLIENT","plain":true}`)
		before, rows := stored(f.w.mem), len(f.w.mem.AllAudits())
		for name, value := range plainSecretForms() {
			status, env, raw := mustCall(t, f.w, f.tok, http.MethodPost, reqPath(id)+"/fill", `{"value":"`+value+`"}`)
			if status != http.StatusBadRequest || env.Msg != msgSecretValue || strings.Contains(raw, value) {
				t.Errorf("%s, %s: %d %q", place, name, status, env.Msg)
			}
			f.assertNoValue(t, value)
		}
		for body, msg := range map[string]string{
			`{"generate":{"kind":"hex"}}`: "a generated value is secret; send value",
			`{"value":""}`:                "value must not be empty",
			`{"value":"two\nlines"}`:      "invalid env value",
			`{"value":"x","plain":false}`: "invalid json",
			`{}`:                          "send value or generate, not both",
		} {
			status, env := f.call(t, f.tok, http.MethodPost, reqPath(id)+"/fill", body)
			if status != http.StatusBadRequest || env.Msg != msg {
				t.Errorf("%s, %s: %d %q", place, body, status, env.Msg)
			}
		}
		if stored(f.w.mem) != before || len(f.w.mem.AllAudits()) != rows || f.state(t, id) != "pending" {
			t.Fatalf("%s: a refused value changed something", place)
		}
	}
	// Forms their issuer calls public pass.
	a := strings.Repeat("a1", 20)
	for name, value := range map[string]string{
		"stripe publishable": "pk" + "_live_" + a, "anon key": "ey" + "JhbGciOi." + a + "." + a, "sentry": "https://" + a + "@o1.ingest.example.com/2",
		"address": "https://app.example.com:8443/path?mail=a@example.com", "client id": "Ov23liExample", "public key": "-----BEGIN PUBLIC KEY-----" + a,
	} {
		id := f.ask(t, f.entryPath(), `{"key":"CLIENT","plain":true}`)
		if status, env := f.save(t, id, value); status != http.StatusOK {
			t.Errorf("%s: %d %q", name, status, env.Msg)
		}
	}
}

// A key that became a secret after the link was made is refused at save, and
// a secret link never saves plain.
func TestPlainRequestKeyBecameSecret(t *testing.T) {
	f := newPlainFixture(t)
	set := f.ask(t, envPath(f.project, "svc"), `{"key":"LATER","plain":true}`)
	entry := f.ask(t, f.entryPath(), `{"key":"LATER","plain":true}`)
	putKey(t, f.w, f.tok, f.project, "svc", "LATER", "a-secret-value", nil)
	status, env := f.call(t, f.tok, http.MethodPut, f.entryPath(), `{"kind":"image","spec":{"kind":"service","image":"nginx","secret_env":{"LATER":"svc.LATER"}}}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	before := stored(f.w.mem)
	for _, id := range []string{set, entry} {
		status, env := f.save(t, id, plainClientID)
		mustHTTP(t, status, env, http.StatusConflict, "conflict", "LATER is a secret; ask for it without plain")
	}
	if stored(f.w.mem) != before {
		t.Fatal("changed")
	}
	id := f.create(t, f.mcp, "PH", "")
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if snap := envSnap(t, f.w, f.sc.project.ID, "svc"); strings.Contains(snap, plainClientID) {
		t.Fatalf("a secret link saved plain: %s", snap)
	}
}

// The same for a key that became a secret only in a set the entry uses.
func TestPlainRequestKeyBecameSecretInASet(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, f.entryPath(), `{"key":"LATER","plain":true}`)
	putKey(t, f.w, f.tok, f.project, "svc", "LATER", "a-secret-value", nil)
	before := stored(f.w.mem)
	status, env := f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "LATER is a secret; ask for it without plain")
	if _, has := f.entryEnv(t, f.tok)["LATER"]; has || stored(f.w.mem) != before {
		t.Fatal("changed")
	}
}

// changingStore edits the entry between the handler's read and its save.
type changingStore struct {
	store.Store
	change func()
}

func (c changingStore) FillEntryValueRequest(ctx context.Context, hash []byte, userID uuid.UUID, base string, in store.CatalogWrite) (string, store.CatalogEntry, error) {
	c.change()
	return c.Store.FillEntryValueRequest(ctx, hash, userID, base, in)
}

func TestPlainRequestEntryChangedMeanwhile(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, f.entryPath(), `{"key":"CLIENT","plain":true}`)
	base := f.w.srv.Store
	f.w.srv.Store = changingStore{base, func() {
		e, err := base.GetCatalogEntry(context.Background(), f.sc.project.ID, "web")
		if err != nil {
			t.Error(err)
		}
		if _, _, err := base.ReplaceCatalogEntry(context.Background(), f.sc.project.ID, "web", store.CatalogWrite{
			Name: "web", Kind: "image", ImageRaw: e.ImageRaw, SpecHash: "moved", CommandDisplay: "nginx", Actor: f.owner.ID, At: f.w.now}); err != nil {
			t.Error(err)
		}
	}}
	status, env := f.save(t, id, plainClientID)
	f.w.srv.Store = base
	mustHTTP(t, status, env, http.StatusConflict, "conflict", msgEntryChanged)
	if _, has := f.entryEnv(t, f.tok)["CLIENT"]; has || f.state(t, id) != "pending" {
		t.Fatal("saved over a change")
	}
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
}

// A catalog edit the agent planned before the save cannot undo the value.
func TestPlainRequestOldPlanIsRefused(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, f.entryPath(), `{"key":"CLIENT","plain":true}`)
	status, env := f.call(t, f.mcp, http.MethodPut, f.entryPath(), `{"kind":"image","idempotency_key":"plan-1","spec":{"kind":"service","image":"nginx","env":{"MODE":"dev"}}}`)
	if status != http.StatusAccepted {
		t.Fatalf("plan %d %s %q", status, env.Code, env.Msg)
	}
	plan, _ := objectPayload(t, env)["confirmation_id"].(string)
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = f.call(t, f.mcp, http.MethodPost, "/v1/confirmations/"+plan, `{"idempotency_key":"plan-1"}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "conflict")
	if got := f.entryEnv(t, f.tok); got["CLIENT"] != plainClientID || got["MODE"] != "prod" {
		t.Fatalf("env %v", got)
	}
}

func TestPlainRequestEndsWithItsEntry(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, f.entryPath(), `{"key":"CLIENT","plain":true}`)
	declined := f.ask(t, f.entryPath(), `{"key":"OTHER","plain":true}`)
	status, env := f.call(t, f.tok, http.MethodPost, reqPath(declined)+"/decline", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if d := f.lastAudit(t, audit.ActionEnvSetValueRequestDeclined); d["entry"] != "web" || d["plain"] != true || d["set"] != nil {
		t.Fatalf("audit %v", d)
	}
	status, env = f.call(t, f.tok, http.MethodDelete, f.entryPath(), "")
	if status != http.StatusOK {
		t.Fatalf("delete %d %q", status, env.Msg)
	}
	status, env = f.save(t, id, plainClientID)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
}

// TestProtectedPlainFill: a protected project refuses the save of a plain
// value without a passkey check, in a set and in an entry.
func TestProtectedPlainFill(t *testing.T) {
	g := newGuardWorld(t)
	pid := g.sc.project.ID
	entry, err := g.mem.GetCatalogEntry(context.Background(), pid, "web")
	if err != nil {
		t.Fatal(err)
	}
	for name, req := range map[string]store.ValueRequest{
		"set": {Set: "svc", Key: "CLIENT", Plain: true}, "entry": {EntryID: entry.ID, Key: "CLIENT", Plain: true},
	} {
		plain, hash, _ := secret.NewToken()
		req.RequestMeta = store.RequestMeta{UserID: g.owner.ID, ProjectID: pid, CreatedAt: g.at, ExpiresAt: g.at.Add(store.RequestTTL)}
		if err := g.mem.CreateValueRequest(context.Background(), hash, req); err != nil {
			t.Fatal(err)
		}
		before := stored(g.mem)
		status, env, _ := mustCall(t, g.world, g.token(g.owner.ID), http.MethodPost, reqPath(plain)+"/fill", `{"value":"x"}`)
		mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", errProtectedStepUp)
		if stored(g.mem) != before {
			t.Fatalf("%s: changed", name)
		}
		status, env, _ = mustCall(t, g.world, g.checked(t, g.owner.ID), http.MethodPost, reqPath(plain)+"/fill", `{"value":"x"}`)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	}
}
