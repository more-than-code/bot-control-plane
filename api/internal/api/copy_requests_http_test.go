package api

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copy requests (api-v1 v1.90, spec docs/spec-secret-copy.md).

const (
	cpValueID  = "copy-marker-id-value-81Zk"
	cpValueKey = "copy-marker-key-value-92Yq"
	cpPlain    = "copy-marker-plain-value-37Wd"
)

// cpFixture is a source project (set src) and a target project (set dst) of
// one organization. src: ID and KEY (secret), HOST (plain), EMPTY (plain,
// no value) and PH (placeholder). dst: HAS (secret), HASP (plain), PHS
// (secret placeholder) and PHP (plain placeholder). admin is an admin member
// of both projects and viewer a viewer of both. Every answer is checked for
// the source values.
type cpFixture struct {
	*pkWorld
	t             *testing.T
	source, dest  store.Project
	owner, admin  store.User
	viewer        store.User
	tok, mcp      string // owner: console and api_delegated
	logs          *bytes.Buffer
	authenticator *passkeytest.Authenticator
	passkeyID     string
}

func newCPFixture(t *testing.T) *cpFixture {
	t.Helper()
	pw := newPKWorld(t)
	w := pw.world
	logs := captureLog(w)
	owner, admin, viewer := w.user("owner@ex.com", "Owner"), w.user("admin@ex.com", "Admin"), w.user("viewer@ex.com", "Viewer")
	sc := w.scene(owner, admin, viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	ctx := context.Background()
	dest, err := seedProject(ctx, w.mem, sc.project.OrgID, owner.ID, "Dest", "dest", w.now)
	if err != nil {
		t.Fatal(err)
	}
	for user, role := range map[uuid.UUID]string{admin.ID: "admin", viewer.ID: "viewer"} {
		if _, err := seedMember(ctx, w.mem, dest.ID, user, role, owner.ID, w.now); err != nil {
			t.Fatal(err)
		}
	}
	tok := w.token(owner.ID)
	src, dst := sc.project.ID.String(), dest.ID.String()
	secretOf, plainOf := true, false
	put := func(project, set, key, value string, secret *bool) {
		t.Helper()
		if status, env, _ := putKey(t, w, tok, project, set, key, value, secret); env.Code != "ok" {
			t.Fatalf("put %s: %d %s %s", key, status, env.Code, env.Msg)
		}
	}
	put(src, "src", "ID", cpValueID, &secretOf)
	put(src, "src", "KEY", cpValueKey, &secretOf)
	put(src, "src", "HOST", cpPlain, &plainOf)
	put(src, "src", "EMPTY", "", &plainOf)
	put(src, "src", "PH", "x", &secretOf)
	put(dst, "dst", "HAS", "already-there-secret", &secretOf)
	put(dst, "dst", "HASP", "already-there-plain", &plainOf)
	put(dst, "dst", "PHS", "x", &secretOf)
	put(dst, "dst", "PHP", "x", &plainOf)
	for _, p := range []struct {
		id       uuid.UUID
		set, key string
	}{{sc.project.ID, "src", "PH"}, {dest.ID, "dst", "PHS"}, {dest.ID, "dst", "PHP"}} {
		if !w.mem.SetNeedsValue(p.id, p.set, p.key) {
			t.Fatalf("no %s", p.key)
		}
	}
	return &cpFixture{pkWorld: pw, t: t, source: sc.project, dest: dest, owner: owner, admin: admin, viewer: viewer,
		tok: tok, mcp: tokenKind(t, w, owner.ID, store.KindDelegated), logs: logs}
}

// call is one request whose answer must hold no value.
func (f *cpFixture) call(tok, method, path, body string) (int, envelope) {
	f.t.Helper()
	status, env, raw := pkCall(f.t, f.world, tok, method, path, body)
	f.noValue("answer of "+method+" "+path, raw)
	return status, env
}

func (f *cpFixture) noValue(where, text string) {
	f.t.Helper()
	for _, v := range []string{cpValueID, cpValueKey, cpPlain, "already-there"} {
		if strings.Contains(text, v) {
			f.t.Fatalf("%s holds a value", where)
		}
	}
}

// noValueKept fails when a value is in an audit row or a log line.
func (f *cpFixture) noValueKept() {
	f.t.Helper()
	for _, row := range f.mem.AllAudits() {
		f.noValue("audit "+row.Action, string(row.Detail))
	}
	f.noValue("log", f.logs.String())
}

func cpCreatePath(project uuid.UUID, set string) string {
	return envPath(project.String(), set) + "/copy-requests"
}

func cpPath(id string) string { return "/v1/copy-requests/" + id }

// body is a create body from the source set; keys are "FROM" or "FROM>TO".
func (f *cpFixture) body(keys ...string) string {
	return cpBody(f.source.ID.String(), "src", keys...)
}

func cpBody(project, set string, keys ...string) string {
	rows := []map[string]string{}
	for _, k := range keys {
		from, to, named := strings.Cut(k, ">")
		row := map[string]string{"from": from}
		if named {
			row["to"] = to
		}
		rows = append(rows, row)
	}
	raw, _ := json.Marshal(map[string]any{"from": map[string]string{"project_id": project, "set": set}, "keys": rows})
	return string(raw)
}

func (f *cpFixture) create(tok string, keys ...string) string {
	f.t.Helper()
	status, env := f.call(tok, http.MethodPost, cpCreatePath(f.dest.ID, "dst"), f.body(keys...))
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
	out := objectPayload(f.t, env)
	id, _ := out["request_id"].(string)
	if len(id) != 43 || out["url"] != testConsoleOrigin+"/copy/"+id || out["expires_at"] == nil || len(out) != 3 {
		f.t.Fatalf("create %v", out)
	}
	return id
}

// check gives the owner's console session a current passkey check.
func (f *cpFixture) check() {
	f.t.Helper()
	f.authenticator = passkeytest.New(testConsoleOrigin)
	f.passkeyID = addPasskey(f.t, f.world, f.tok, f.authenticator, "Phone")
}

func (f *cpFixture) approve(tok, id string, keys ...string) (int, envelope) {
	f.t.Helper()
	raw, _ := json.Marshal(map[string]any{"keys": keys})
	return f.call(tok, http.MethodPost, cpPath(id)+"/approve", string(raw))
}

func (f *cpFixture) state(id string) string {
	f.t.Helper()
	status, env := f.call(f.mcp, http.MethodGet, cpPath(id), "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	s, _ := objectPayload(f.t, env)["state"].(string)
	return s
}

func (f *cpFixture) stored(project uuid.UUID, set, key string) (store.EnvMaterial, bool) {
	f.t.Helper()
	mats, err := f.mem.ListEnvMaterial(context.Background(), project, set)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range mats {
		if m.Key == key {
			return m, true
		}
	}
	return store.EnvMaterial{}, false
}

// opened is the target key's secret value, opened as a deploy opens it.
func (f *cpFixture) opened(key string) string {
	f.t.Helper()
	m, ok := f.stored(f.dest.ID, "dst", key)
	if !ok || !m.IsSecret || m.NeedsValue || m.Plain != "" {
		f.t.Fatalf("%s is no stored secret: %v secret=%v needs=%v", key, ok, m.IsSecret, m.NeedsValue)
	}
	plain, err := f.srv.Secrets.Open(f.t.Context(), seal.EnvAAD(f.dest.ID.String(), "dst", key), seal.Sealed{Nonce: m.Nonce, Ciphertext: m.Ciphertext, KeyVersion: seal.KeyVersion})
	if err != nil {
		f.t.Fatalf("open %s: %v", key, err)
	}
	return string(plain)
}

// absent fails when the target has a saved value for key.
func (f *cpFixture) absent(key string) {
	f.t.Helper()
	if m, ok := f.stored(f.dest.ID, "dst", key); ok && !m.NeedsValue {
		f.t.Fatalf("%s was written", key)
	}
}

// details are the audit rows of an action in a project.
func (f *cpFixture) details(project uuid.UUID, action string) []map[string]any {
	f.t.Helper()
	var out []map[string]any
	for _, row := range auditRows(f.t, f.world, project) {
		if row.Action != action {
			continue
		}
		var d map[string]any
		if err := json.Unmarshal(row.Detail, &d); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

func (f *cpFixture) refusals() string {
	f.t.Helper()
	// Newest first in the list, oldest first here.
	var out []string
	for _, d := range f.details(f.source.ID, audit.ActionEnvSetCopyRefused) {
		out = append([]string{d["reason"].(string)}, out...)
	}
	return strings.Join(out, ",")
}

func TestCopyRequestApprove(t *testing.T) {
	f := newCPFixture(t)
	before, _ := f.stored(f.source.ID, "src", "ID")
	id := f.create(f.mcp, "ID", "KEY>SKF_KEY", "HOST", "HOST>PHS", "HOST>PHP")
	ref := auditRequestRef(secret.Hash(id))

	// No passkey check: refused, nothing written, audited, still pending.
	status, env := f.approve(f.tok, id, "ID", "SKF_KEY")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", msgCopyStepUp)
	f.absent("ID")
	if f.state(id) != store.RequestPending || f.refusals() != "passkey" {
		t.Fatalf("after refusal %s %s", f.state(id), f.refusals())
	}

	f.check()
	status, env = f.approve(f.tok, id, "ID", "SKF_KEY", "PHS", "PHP")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	out := objectPayload(t, env)
	if out["state"] != store.RequestApproved || out["done_at"] == nil {
		t.Fatalf("approved %v", out)
	}
	states := map[string]any{}
	for _, k := range out["keys"].([]any) {
		row := k.(map[string]any)
		states[row["to"].(string)] = row["state"]
	}
	if fmt.Sprint(states) != "map[HOST:skipped ID:copied PHP:copied PHS:copied SKF_KEY:copied]" {
		t.Fatalf("states %v", states)
	}

	// Values open under the target's associated data. A plain source in a
	// secret placeholder is secret, in a plain one plain. HOST was unticked.
	if f.opened("ID") != cpValueID || f.opened("SKF_KEY") != cpValueKey || f.opened("PHS") != cpPlain {
		t.Fatal("copied values differ")
	}
	if m, _ := f.stored(f.dest.ID, "dst", "PHP"); m.IsSecret || m.Plain != cpPlain || m.NeedsValue {
		t.Fatalf("PHP %v %v", m.IsSecret, m.NeedsValue)
	}
	f.absent("HOST")
	// The source row is unchanged and the copy has its own nonce.
	after, _ := f.stored(f.source.ID, "src", "ID")
	if copied, _ := f.stored(f.dest.ID, "dst", "ID"); !bytes.Equal(after.Ciphertext, before.Ciphertext) || !bytes.Equal(after.Nonce, before.Nonce) || bytes.Equal(copied.Nonce, before.Nonce) {
		t.Fatal("source changed or nonce reused")
	}
	set, err := f.mem.GetEnvSet(context.Background(), f.dest.ID, "dst")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range set.Keys {
		if k.Key == "ID" && (k.Generated || k.RevealPending || k.NeedsValue) {
			t.Fatalf("copy flags %+v", k)
		}
	}

	// Audit: one row per key on each side.
	outRows, inRows := f.details(f.source.ID, audit.ActionEnvSetKeyCopyOut), f.details(f.dest.ID, audit.ActionEnvSetKeyPut)
	var found, puts int
	for _, d := range outRows {
		if d["key"] == "KEY" && d["set"] == "src" && d["passkey"] == f.passkeyID && d["request"] == ref &&
			fmt.Sprint(d["to"]) == "map[key:SKF_KEY project:dest set:dst]" {
			found++
		}
	}
	for _, d := range inRows {
		if d["via"] != "copy_request" {
			continue
		}
		puts++
		if d["key"] == "SKF_KEY" && d["set"] == "dst" && d["request"] == ref && fmt.Sprint(d["from"]) == "map[key:KEY project:proj set:src]" {
			found++
		}
	}
	if len(outRows) != 4 || puts != 4 || found != 2 {
		t.Fatalf("audit out %d in %d found %d", len(outRows), puts, found)
	}

	// It cannot run again, or be declined.
	status, env = f.approve(f.tok, id, "HOST")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrRequestUsed.Error())
	status, env = f.call(f.tok, http.MethodPost, cpPath(id)+"/decline", "")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrRequestUsed.Error())
	f.noValueKept()
}

func TestCopyRequestCreateRefusals(t *testing.T) {
	f := newCPFixture(t)
	ctx := context.Background()
	src, dst := f.source.ID.String(), f.dest.ID.String()
	stranger := f.user("x@ex.com", "X")
	theirs, err := seedProject(ctx, f.mem, f.mem.PersonalOrg(stranger.ID), stranger.ID, "Theirs", "theirs", f.now)
	if err != nil {
		t.Fatal(err)
	}
	otherOrg, err := f.mem.CreateOrg(ctx, f.owner.ID, "Second", "second", "", f.now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := seedProject(ctx, f.mem, otherOrg.ID, f.owner.ID, "Second", "second", f.now)
	if err != nil {
		t.Fatal(err)
	}
	// An organization admin with no project role reaches both projects.
	orgAdmin := f.user("oa@ex.com", "OrgAdmin")
	if _, err := seedOrgMember(ctx, f.mem, f.source.OrgID, orgAdmin.ID, store.OrgRoleAdmin, f.owner.ID, f.now); err != nil {
		t.Fatal(err)
	}
	many := make([]string, maxCopyKeys+1)
	for i := range many {
		many[i] = fmt.Sprintf("ID>K%d", i)
	}
	noRole := "you must be an owner or admin member of Proj to copy its secrets"
	base := cpCreatePath(f.dest.ID, "dst")
	for _, tc := range []struct {
		name, tok, path, body string
		status                int
		code, msg             string
	}{
		{"viewer of the target", f.token(f.viewer.ID), base, f.body("ID"), 403, "forbidden", "forbidden"},
		{"no reach on the target", f.token(stranger.ID), base, f.body("ID"), 404, "not_found", "not found"},
		{"no reach on the source", f.tok, base, cpBody(theirs.ID.String(), "src", "ID"), 404, "not_found", "not found"},
		{"unknown source", f.tok, base, cpBody(uuid.NewString(), "src", "ID"), 404, "not_found", "not found"},
		{"org admin without a source role", f.token(orgAdmin.ID), base, f.body("ID"), 403, "forbidden", noRole},
		// The refusal comes before any set or key of the source is read.
		{"org admin asks for an unknown key", f.token(orgAdmin.ID), base, cpBody(src, "nope", "NOPE"), 403, "forbidden", noRole},
		{"another organization", f.tok, base, cpBody(second.ID.String(), "src", "ID"), 400, "bad_request", store.ErrCopyOrgs.Error()},
		{"same project", f.tok, base, cpBody(dst, "dst", "HAS>NEW"), 400, "bad_request", msgCopySameProject},
		{"no target set", f.tok, cpCreatePath(f.dest.ID, "nope"), f.body("ID"), 404, "not_found", "no env set nope"},
		{"no source set", f.tok, base, cpBody(src, "nope", "ID"), 404, "not_found", "no env set nope"},
		{"private source set", f.tok, base, cpBody(src, "@web", "ID"), 400, "bad_request", "invalid from.set"},
		{"no keys", f.tok, base, f.body(), 400, "bad_request", msgCopyKeys},
		{"too many keys", f.tok, base, f.body(many...), 400, "bad_request", msgCopyKeys},
		{"repeated target", f.tok, base, f.body("ID>A", "KEY>A"), 400, "bad_request", "duplicate key A"},
		{"source key absent", f.tok, base, f.body("ID", "NOPE"), 400, "bad_request", "no value to copy in the source set for NOPE"},
		{"source placeholder and empty", f.tok, base, f.body("PH>A", "EMPTY>B", "ID"), 400, "bad_request", "no value to copy in the source set for PH, EMPTY"},
		{"target has a secret", f.tok, base, f.body("ID>HAS"), 409, "conflict", keyHasValueMsg("HAS")},
		{"target has a plain value", f.tok, base, f.body("ID>HASP"), 409, "conflict", keyHasValueMsg("HASP")},
		{"line break in the reason", f.tok, base, strings.TrimSuffix(f.body("ID"), "}") + `,"reason":"a\nb"}`, 400, "bad_request", msgReason},
	} {
		status, env := f.call(tc.tok, http.MethodPost, tc.path, tc.body)
		if status != tc.status || env.Code != tc.code || env.Msg != tc.msg {
			t.Errorf("%s: %d %s %q", tc.name, status, env.Code, env.Msg)
		}
	}
	// Names that break the key and set rules.
	for _, tc := range [][2]string{{base, f.body("ID>bad key")}, {base, f.body("1BAD")}, {cpCreatePath(f.dest.ID, "@web"), f.body("ID")}, {base, `{"from":{"project_id":"x","set":"src"},"keys":[{"from":"ID"}]}`}} {
		if status, env := f.call(f.tok, http.MethodPost, tc[0], tc[1]); status != http.StatusBadRequest {
			t.Errorf("%s: %d %s %s", tc[1], status, env.Code, env.Msg)
		}
	}
	// Placeholders of both kinds are free, for a project admin too.
	f.create(f.token(f.admin.ID), "ID>PHS", "KEY>PHP")
	// Nothing to hand out without the secrets key or the console origin.
	f.srv.ConsoleOrigin = ""
	status, env := f.call(f.tok, http.MethodPost, base, f.body("ID"))
	if status != http.StatusServiceUnavailable || env.Code != "unavailable" {
		t.Fatalf("no origin %d %s", status, env.Code)
	}
	f.srv.ConsoleOrigin = testConsoleOrigin
	f.srv.Secrets = nil
	status, env = f.call(f.tok, http.MethodPost, base, f.body("ID"))
	if status != http.StatusServiceUnavailable || env.Code != "unavailable" {
		t.Fatalf("no secrets key %d %s", status, env.Code)
	}
	if n := len(f.details(f.source.ID, audit.ActionEnvSetCopyRequested)); n != 1 {
		t.Fatalf("requested rows %d", n)
	}
	f.noValueKept()
}

func TestCopyRequestPage(t *testing.T) {
	f := newCPFixture(t)
	body := strings.TrimSuffix(f.body("ID", "HOST", "KEY>SKF_KEY"), "}") + `,"reason":"reuse the backup storage"}`
	status, env := f.call(f.mcp, http.MethodPost, cpCreatePath(f.dest.ID, "dst"), body)
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id := objectPayload(t, env)["request_id"].(string)
	handle := "h-" + hex.EncodeToString(secret.Hash(id))

	// Requested: one row in each project, names only, no reason.
	for _, p := range []uuid.UUID{f.source.ID, f.dest.ID} {
		rows := f.details(p, audit.ActionEnvSetCopyRequested)
		if len(rows) != 1 || rows[0]["via"] != "mcp" || rows[0]["reason"] != nil || rows[0]["request"] != auditRequestRef(secret.Hash(id)) {
			t.Fatalf("requested %v", rows)
		}
	}
	// The delegated read has the request and no reason; not by handle.
	status, env = f.call(f.mcp, http.MethodGet, cpPath(id), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got := objectPayload(t, env)
	if got["reason"] != nil || got["state"] != "pending" || got["done_at"] != nil ||
		fmt.Sprint(got["from"]) != "map[project_id:"+f.source.ID.String()+" set:src]" || fmt.Sprint(got["to"]) != "map[project_id:"+f.dest.ID.String()+" set:dst]" {
		t.Fatalf("read %v", got)
	}
	status, env = f.call(f.mcp, http.MethodGet, cpPath(handle), "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	// Page, approve and decline refuse a delegated session.
	for _, c := range [][2]string{{http.MethodGet, "/page"}, {http.MethodPost, "/approve"}, {http.MethodPost, "/decline"}} {
		if status, env := f.call(f.mcp, c[0], cpPath(id)+c[1], ""); status != http.StatusForbidden {
			t.Fatalf("delegated %s: %d %s", c[1], status, env.Code)
		}
	}

	// The page reads the live state: HOST gets a value, KEY loses its own.
	plain := false
	putKey(t, f.world, f.tok, f.dest.ID.String(), "dst", "HOST", "typed", &plain)
	if status, _, _ := pkCall(t, f.world, f.tok, http.MethodDelete, envKeyPath(f.source.ID.String(), "src", "KEY"), ""); status >= 300 {
		t.Fatalf("delete KEY %d", status)
	}
	for _, ref := range []string{id, handle} {
		status, env = f.call(f.tok, http.MethodGet, cpPath(ref)+"/page", "")
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		page := objectPayload(t, env)
		if page["from_project_name"] != "Proj" || page["to_project_name"] != "Dest" || page["org_name"] == "" || page["reason"] != "reuse the backup storage" || page["used_by"] == nil {
			t.Fatalf("page %v", page)
		}
		var why []string
		for _, k := range page["keys"].([]any) {
			row := k.(map[string]any)
			why = append(why, fmt.Sprintf("%v %v %v %v", row["to"], row["can_copy"], row["why"], row["is_secret"]))
		}
		if strings.Join(why, ";") != "ID true <nil> true;HOST false target_has_value false;SKF_KEY false source_missing false" {
			t.Fatalf("keys %v", why)
		}
	}

	// A key that changed refuses the whole copy and leaves it pending.
	f.check()
	status, env = f.approve(f.tok, handle, "ID", "HOST", "SKF_KEY")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "nothing was copied; no value to copy any more: KEY; already set in the target: HOST")
	f.absent("ID")
	if f.state(id) != store.RequestPending {
		t.Fatal("not pending")
	}
	// Approve takes 1 or more of the request's names, each once.
	for _, keys := range [][]string{{}, {"NOPE"}, {"ID", "ID"}, {"ID", "NOPE"}, {"KEY"}} {
		status, env = f.approve(f.tok, id, keys...)
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", msgCopyTicked)
	}
	// The rest can still be copied, by handle.
	status, env = f.approve(f.tok, handle, "ID")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if f.opened("ID") != cpValueID {
		t.Fatal("value")
	}
	f.noValueKept()
}

func TestCopyRequestOwnership(t *testing.T) {
	ctx := context.Background()
	routes := [][3]string{{http.MethodGet, "", ""}, {http.MethodGet, "/page", ""}, {http.MethodPost, "/approve", `{"keys":["ID"]}`}, {http.MethodPost, "/decline", ""}}
	gone := func(f *cpFixture, tok, id string) {
		f.t.Helper()
		for _, r := range routes {
			status, env := f.call(tok, r[0], cpPath(id)+r[1], r[2])
			mustHTTP(f.t, status, env, http.StatusNotFound, "not_found", "not found")
		}
		f.absent("ID")
	}
	t.Run("someone else, an owner of both projects", func(t *testing.T) {
		f := newCPFixture(t)
		id := f.create(f.token(f.admin.ID), "ID")
		f.check()
		gone(f, f.tok, id)
		gone(f, f.tok, strings.Repeat("A", 43))
	})
	for name, project := range map[string]func(f *cpFixture) uuid.UUID{
		"source": func(f *cpFixture) uuid.UUID { return f.source.ID },
		"target": func(f *cpFixture) uuid.UUID { return f.dest.ID },
	} {
		t.Run("demoted on the "+name, func(t *testing.T) {
			f := newCPFixture(t)
			tok := f.token(f.admin.ID)
			id := f.create(tok, "ID")
			if _, err := seedRole(ctx, f.mem, project(f), f.admin.ID, "viewer"); err != nil {
				t.Fatal(err)
			}
			gone(f, tok, id)
			if f.refusals() != "role" {
				t.Fatalf("refusals %s", f.refusals())
			}
		})
		t.Run("deleted "+name, func(t *testing.T) {
			f := newCPFixture(t)
			id := f.create(f.tok, "ID")
			f.check()
			if err := f.mem.DeleteProject(ctx, project(f), f.now); err != nil {
				t.Fatal(err)
			}
			for _, r := range routes {
				status, env := f.call(f.tok, r[0], cpPath(id)+r[1], r[2])
				mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
			}
		})
	}
	t.Run("moved to another organization", func(t *testing.T) {
		f := newCPFixture(t)
		id := f.create(f.tok, "ID")
		f.check()
		org, err := f.mem.CreateOrg(ctx, f.owner.ID, "Second", "second", "", f.now)
		if err != nil {
			t.Fatal(err)
		}
		f.mem.SetProjectOrg(f.dest.ID, org.ID)
		status, env := f.approve(f.tok, id, "ID")
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", store.ErrCopyOrgs.Error())
		f.absent("ID")
	})
}

func TestCopyRequestLifecycle(t *testing.T) {
	f := newCPFixture(t)
	first := f.create(f.tok, "ID")
	second := f.create(f.mcp, "KEY") // same pair of sets: replaces the first
	if f.state(first) != store.RequestExpired || f.state(second) != store.RequestPending {
		t.Fatalf("replace %s %s", f.state(first), f.state(second))
	}
	f.check()
	status, env := f.approve(f.tok, first, "ID")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrRequestExpired.Error())

	// The Requests page lists it, kind copy, with its handle.
	status, env = f.call(f.tok, http.MethodGet, "/v1/me/requests", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	raw, _ := json.Marshal(env.Payload)
	if n := strings.Count(string(raw), `"copy"`); n != 1 || !strings.Contains(string(raw), hex.EncodeToString(secret.Hash(second))) || !strings.Contains(string(raw), f.dest.ID.String()) {
		t.Fatalf("requests %s", raw)
	}

	// Decline needs no passkey: another session of the same person.
	status, env = f.call(f.token(f.owner.ID), http.MethodPost, cpPath(second)+"/decline", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if f.state(second) != store.RequestDeclined || objectPayload(t, env)["state"] != "declined" {
		t.Fatal("not declined")
	}
	for _, p := range []uuid.UUID{f.source.ID, f.dest.ID} {
		if n := len(f.details(p, audit.ActionEnvSetCopyDeclined)); n != 1 {
			t.Fatalf("declined rows %d", n)
		}
	}
	status, env = f.approve(f.tok, second, "KEY")
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrRequestUsed.Error())

	// It lasts 24 hours.
	third := f.create(f.tok, "ID")
	hash := secret.Hash(third)
	if got, _ := f.mem.GetCopyRequest(context.Background(), hash); got.OpenErr(got.CreatedAt.Add(24*time.Hour-time.Second)) != nil ||
		got.OpenErr(got.CreatedAt.Add(24*time.Hour)) == nil {
		t.Fatalf("expiry %v", got.ExpiresAt.Sub(got.CreatedAt))
	}

	// 20 open requests per person, one per pair of sets.
	secretOf := true
	for i := range store.MaxOpenRequests - 1 {
		set := fmt.Sprintf("dst%d", i)
		putKey(t, f.world, f.tok, f.dest.ID.String(), set, "A", "v", &secretOf)
		status, env = f.call(f.tok, http.MethodPost, cpCreatePath(f.dest.ID, set), f.body("ID"))
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	}
	putKey(t, f.world, f.tok, f.dest.ID.String(), "over", "A", "v", &secretOf)
	status, env = f.call(f.tok, http.MethodPost, cpCreatePath(f.dest.ID, "over"), f.body("ID"))
	mustHTTP(t, status, env, http.StatusConflict, "conflict", store.ErrTooManyCopyRequests.Error())

	// Deleting a set removes its requests.
	if err := f.mem.DeleteEnvSet(context.Background(), f.source.ID, "src"); err != nil {
		t.Fatal(err)
	}
	status, env = f.call(f.tok, http.MethodGet, cpPath(third), "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	f.noValueKept()
}

// TestCopyRequestRateLimit: a copy takes one reveal unit per key, all or none.
func TestCopyRequestRateLimit(t *testing.T) {
	f := newCPFixture(t)
	f.check()
	src := f.source.ID.String()
	for range revealAgainRule.Limit - 2 {
		reveal(t, f.world, f.tok, src, "src", "ID")
	}
	id := f.create(f.tok, "ID", "KEY", "HOST")
	status, env := f.approve(f.tok, id, "ID", "KEY", "HOST")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	f.absent("ID")
	if f.state(id) != store.RequestPending || f.refusals() != "rate" {
		t.Fatalf("%s %s", f.state(id), f.refusals())
	}
	// The refusal used no unit: the two left are enough for two keys.
	status, env = f.approve(f.tok, id, "ID", "KEY")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, _, env, _ = revealRaw(t, f.world, f.tok, src, "src", "ID")
	mustHTTP(t, status, env, http.StatusTooManyRequests, "rate_limited", "rate limited")
	f.noValueKept()
}

// TestCopyRequestPasskeySession: a check belongs to its session and runs out.
func TestCopyRequestPasskeySession(t *testing.T) {
	f := newCPFixture(t)
	id := f.create(f.tok, "ID")
	f.check()
	status, env := f.approve(f.token(f.owner.ID), id, "ID")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", msgCopyStepUp)
	f.advance(5 * time.Minute)
	status, env = f.approve(f.tok, id, "ID")
	mustHTTP(t, status, env, http.StatusForbidden, "step_up_required", msgCopyStepUp)
	status, env = passkeyCheck(t, f.world, f.tok, f.authenticator)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env = f.approve(f.tok, id, "ID")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
}
