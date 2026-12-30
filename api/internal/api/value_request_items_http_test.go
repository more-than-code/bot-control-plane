package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Requests for several values (api-v1 v1.147, docs/spec-fill-several-values.md).

const askPair = `{"values":[{"key":"S3_ID","plain":true},{"key":"S3_SECRET"}],"reason":"storage"}`

func (f vrFixture) fill(t *testing.T, id, body string) (int, envelope) {
	t.Helper()
	return f.call(t, f.tok, http.MethodPost, reqPath(id)+"/fill", body)
}

// refusedKey is the key a refusal names, "" for none.
func refusedKey(env envelope) string {
	p, _ := env.Payload.(map[string]any)
	key, _ := p["key"].(string)
	return key
}

// rows are the audit details of action with this request's reference.
func (f vrFixture) rows(t *testing.T, action string) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, row := range f.w.mem.AllAudits() {
		if row.Action == action {
			var d map[string]any
			if err := json.Unmarshal(row.Detail, &d); err != nil {
				t.Fatal(err)
			}
			if d["request"] != nil {
				out = append(out, d)
			}
		}
	}
	return out
}

func TestSeveralValuesForASet(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, envPath(f.project, "svc"), `{"values":[{"key":"S3_ID","plain":true},{"key":"HAS"},{"key":"HOOK","generate":{}}],"reason":"storage"}`)
	asked := f.rows(t, audit.ActionEnvSetValueRequested)
	if len(asked) != 1 || fmt.Sprint(asked[0]["keys"]) != "[S3_ID HAS HOOK]" || asked[0]["set"] != "svc" || len(asked[0]) != 3 {
		t.Fatalf("audit %v", asked)
	}
	status, env := f.call(t, f.mcp, http.MethodGet, reqPath(id), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got := objectPayload(t, env)
	raw, _ := json.Marshal(got["values"])
	want := `[{"generate":null,"key":"S3_ID","plain":true},{"generate":null,"key":"HAS","plain":false},{"generate":{"kind":"hex","length":null},"key":"HOOK","plain":false}]`
	if got["key"] != "" || got["plain"] != false || got["generate"] != nil || got["set"] != "svc" || string(raw) != want {
		t.Fatalf("read %v", got)
	}
	page := f.page(t, id)
	raw, _ = json.Marshal(page["values"])
	if page["replace"] != false || strings.Count(string(raw), `"replace":true`) != 1 || !strings.Contains(string(raw), `"key":"HAS","plain":false,"replace":true`) {
		t.Fatalf("page %v", page)
	}
	_, _, open := mustCall(t, f.w, f.tok, http.MethodGet, "/v1/me/requests", "")
	if !strings.Contains(open, `"subject":"svc: S3_ID, HAS, HOOK"`) {
		t.Fatalf("open requests %s", open)
	}

	// The order of the answers does not matter.
	status, env = f.fill(t, id, `{"values":[{"key":"HOOK","generate":{"kind":"hex"}},{"key":"HAS","value":"`+vrSecret+`"},{"key":"S3_ID","value":"`+plainClientID+`"}]}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if out := objectPayload(t, env); out["state"] != "filled" || fmt.Sprint(out["reveal_pending"]) != "[HOOK]" || len(out) != 2 {
		t.Fatalf("answer %v", out)
	}
	set := envSnap(t, f.w, f.sc.project.ID, "svc")
	if !strings.Contains(set, plainClientID) || strings.Contains(set, vrSecret) {
		t.Fatalf("set %s", set)
	}
	saved := f.rows(t, audit.ActionEnvSetKeyPut)
	if len(saved) != 3 || saved[0]["key"] != "S3_ID" || saved[0]["plain"] != true || saved[1]["key"] != "HAS" || saved[1]["replaced"] != true ||
		saved[2]["generated"] != "hex" || saved[0]["request"] != asked[0]["request"] || saved[2]["request"] != asked[0]["request"] {
		t.Fatalf("audit %v", saved)
	}
	f.assertNoValue(t, plainClientID)
	f.assertNoValue(t, vrSecret)
	// The link works once.
	status, env = f.fill(t, id, `{"values":[]}`)
	mustHTTP(t, status, env, http.StatusConflict, "conflict", "this request was already used")
}

func TestSeveralValuesForAnEntry(t *testing.T) {
	f := newPlainFixture(t)
	before := createImageGet(t, f.w, f.tok, f.sc.project.ID, "web")
	id := f.ask(t, f.entryPath(), `{"values":[{"key":"APP_ID","plain":true},{"key":"PRIV"}]}`)
	status, env := f.call(t, f.mcp, http.MethodGet, reqPath(id), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if got := objectPayload(t, env); got["set"] != "" || got["entry"] != "web" {
		t.Fatalf("read %v", got)
	}
	status, env = f.fill(t, id, `{"values":[{"key":"APP_ID","value":"`+plainClientID+`"},{"key":"PRIV","value":"`+vrSecret+`"}]}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	after := createImageGet(t, f.w, f.tok, f.sc.project.ID, "web")
	if f.entryEnv(t, f.mcp)["APP_ID"] != plainClientID || before["spec_hash"] == after["spec_hash"] {
		t.Fatalf("entry %v", after)
	}
	up, put := f.rows(t, audit.ActionCatalogUpdate), f.rows(t, audit.ActionEnvSetKeyPut)
	if len(up) != 1 || up[0]["key"] != "APP_ID" || up[0]["spec_hash"] != after["spec_hash"] || up[0]["old_spec_hash"] != before["spec_hash"] ||
		len(put) != 1 || put[0]["key"] != "PRIV" || put[0]["set"] != "@web" || put[0]["request"] != up[0]["request"] {
		t.Fatalf("audit %v %v", up, put)
	}
	f.assertNoValue(t, plainClientID)
	f.assertNoValue(t, vrSecret)
	// The same edit in the console gives the same spec_hash.
	status, env = f.call(t, f.tok, http.MethodPut, f.entryPath(), `{"kind":"image","spec":{"kind":"service","image":"nginx","env":{"MODE":"prod","APP_ID":"`+plainClientID+`"},"env_sets":["svc"],"secret_env":{"PRIV":"@web.PRIV"}}}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if h := objectPayload(t, env)["spec_hash"]; h != after["spec_hash"] {
		t.Fatalf("hash %v, by hand %v", after["spec_hash"], h)
	}
}

func TestSeveralValuesRefusedWhenAsking(t *testing.T) {
	f := newPlainFixture(t)
	set, job := envPath(f.project, "svc"), catalogItem(f.sc.project.ID, "job")
	many := []string{}
	for i := range maxCreateKeys + 1 {
		many = append(many, fmt.Sprintf(`{"key":"K%d"}`, i))
	}
	before := stored(f.w.mem)
	// The first key is good, the second is the refused one.
	second := func(ask string) string { return `{"values":[{"key":"GOOD"},` + ask + `]}` }
	for _, c := range []struct {
		name, path, body string
		status           int
		key, msg         string
	}{
		{"both forms", set, `{"key":"A","values":[{"key":"B"}]}`, 400, "", "send values, or key with generate or plain, not both"},
		{"plain beside values", set, `{"plain":true,"values":[{"key":"B"}]}`, 400, "", "send values, or key with generate or plain, not both"},
		{"none", set, `{"values":[]}`, 400, "", "values must have 1 to 64 keys"},
		{"too many", set, `{"values":[` + strings.Join(many, ",") + `]}`, 400, "", "values must have 1 to 64 keys"},
		{"twice", set, second(`{"key":"GOOD","plain":true}`), 400, "GOOD", "GOOD is in values twice"},
		{"a reserved name", set, second(`{"key":"PATH"}`), 400, "PATH", "PATH is reserved"},
		{"a name that changes what runs", set, second(`{"key":"NODE_OPTIONS"}`), 400, "NODE_OPTIONS", "NODE_OPTIONS: this variable changes what the program runs"},
		{"a secret name", set, second(`{"key":"DB_PASSWORD","plain":true}`), 400, "DB_PASSWORD", "DB_PASSWORD looks like a secret; ask for it without plain"},
		{"plain and generate", set, second(`{"key":"NEW","plain":true,"generate":{}}`), 400, "NEW", "NEW: " + msgPlainGenerate},
		{"a bad kind", set, second(`{"key":"NEW","generate":{"kind":"uuid"}}`), 400, "NEW", ""},
		{"a secret key", set, second(`{"key":"HAS","plain":true}`), 409, "HAS", "HAS is a secret; ask for it without plain"},
		{"a plain key with a value", set, second(`{"key":"PLAIN"}`), 409, "PLAIN", keyHasValueMsg("PLAIN")},
		{"a secret of the entry", f.entryPath(), `{"values":[{"key":"MODE","plain":true},{"key":"PRIV","plain":true}]}`, 409, "PRIV", "PRIV is a secret; ask for it without plain"},
		{"a secret of a set the entry uses", f.entryPath(), `{"values":[{"key":"MODE","plain":true},{"key":"HAS","plain":true}]}`, 409, "HAS", "HAS is a secret; ask for it without plain"},
		{"no private key", f.entryPath(), `{"values":[{"key":"MODE","plain":true},{"key":"NOPE"}]}`, 404, "NOPE", `NOPE: entry web has no private key NOPE; add it to secret_env as {"fill": true} first`},
		{"a program", job, `{"values":[{"key":"MODE","plain":true},{"key":"OTHER","plain":true}]}`, 400, "MODE", "MODE: " + msgPlainProgram},
	} {
		status, env := f.call(t, f.mcp, http.MethodPost, c.path+"/value-requests", c.body)
		if status != c.status || c.msg != "" && env.Msg != c.msg || refusedKey(env) != c.key {
			t.Errorf("%s: %d %q %q", c.name, status, env.Msg, refusedKey(env))
		}
	}
	if stored(f.w.mem) != before {
		t.Fatal("a refused request changed something")
	}
	// A list of one is today's form.
	id := f.ask(t, set, `{"values":[{"key":"ONLY","plain":true}]}`)
	if page := f.page(t, id); page["key"] != "ONLY" || page["plain"] != true {
		t.Fatalf("page %v", page)
	}
	status, env := f.fill(t, id, `{"values":[{"key":"ONLY","value":"x"}]}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "this request has one key; send value or generate")
	status, env = f.save(t, id, "x")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
}

func TestSeveralValuesRefusedWhenSaving(t *testing.T) {
	f := newPlainFixture(t)
	for place, id := range map[string]string{
		"set":   f.ask(t, envPath(f.project, "svc"), askPair),
		"entry": f.ask(t, f.entryPath(), `{"values":[{"key":"S3_ID","plain":true},{"key":"PRIV"}]}`),
	} {
		hidden := "S3_SECRET"
		if place == "entry" {
			hidden = "PRIV"
		}
		before, rows := stored(f.w.mem), len(f.w.mem.AllAudits())
		for _, c := range []struct{ name, body, key, msg string }{
			{"one value", `{"value":"x"}`, "", "this request has several keys; send values with each of them"},
			{"missing", `{"values":[{"key":"S3_ID","value":"x"}]}`, hidden, hidden + " is missing in values"},
			{"unknown", `{"values":[{"key":"S3_ID","value":"x"},{"key":"OTHER","value":"y"}]}`, "", "values has a key this request does not ask for"},
			{"twice", `{"values":[{"key":"S3_ID","value":"x"},{"key":"S3_ID","value":"y"}]}`, "S3_ID", "S3_ID is in values twice"},
			{"plain generated", `{"values":[{"key":"S3_ID","generate":{}},{"key":"HIDDEN","value":"y"}]}`, "S3_ID", "S3_ID: a generated value is secret; send value"},
			{"neither", `{"values":[{"key":"S3_ID","value":"x"},{"key":"HIDDEN"}]}`, hidden, hidden + ": send value or generate, not both"},
			{"empty", `{"values":[{"key":"S3_ID","value":"x"},{"key":"HIDDEN","value":""}]}`, hidden, hidden + ": value must not be empty"},
			{"two lines", `{"values":[{"key":"S3_ID","value":"x"},{"key":"HIDDEN","value":"a\nb"}]}`, hidden, hidden + ": invalid env value"},
			{"the same text", `{"values":[{"key":"S3_ID","value":"same-text-1"},{"key":"HIDDEN","value":"same-text-1"}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
			{"the same text and a space", `{"values":[{"key":"S3_ID","value":"same-text-1 "},{"key":"HIDDEN","value":"same-text-1"}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
			{"the same text after a space", `{"values":[{"key":"S3_ID","value":"same-text-1"},{"key":"HIDDEN","value":" same-text-1"}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
			{"a short one and a space", `{"values":[{"key":"S3_ID","value":"ab "},{"key":"HIDDEN","value":"ab"}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
			{"the hidden text inside the other", `{"values":[{"key":"S3_ID","value":"id-123:same-text-1"},{"key":"HIDDEN","value":"same-text-1"}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
			{"the hidden text with a space inside the other", `{"values":[{"key":"S3_ID","value":"id-123:same-text-1"},{"key":"HIDDEN","value":"same-text-1 "}]}`, "S3_ID", "S3_ID and " + hidden + " hold the same text, and S3_ID is not hidden; check which value belongs where"},
		} {
			status, env := f.fill(t, id, strings.ReplaceAll(c.body, "HIDDEN", hidden))
			if status != http.StatusBadRequest || env.Msg != c.msg || refusedKey(env) != c.key {
				t.Errorf("%s, %s: %d %q %q", place, c.name, status, env.Msg, refusedKey(env))
			}
		}
		for name, value := range plainSecretForms() {
			status, env, raw := mustCall(t, f.w, f.tok, http.MethodPost, reqPath(id)+"/fill", `{"values":[{"key":"S3_ID","value":"`+value+`"},{"key":"`+hidden+`","value":"y"}]}`)
			if status != http.StatusBadRequest || env.Msg != "S3_ID: "+msgSecretValue || refusedKey(env) != "S3_ID" || strings.Contains(raw, value) {
				t.Errorf("%s, %s: %d %q", place, name, status, env.Msg)
			}
			f.assertNoValue(t, value)
		}
		if stored(f.w.mem) != before || len(f.w.mem.AllAudits()) != rows || f.state(t, id) != "pending" {
			t.Fatalf("%s: a refused save changed something", place)
		}
		// An agent never saves.
		if status, _ := f.call(t, f.mcp, http.MethodPost, reqPath(id)+"/fill", `{}`); status != http.StatusForbidden {
			t.Errorf("%s: agent %d", place, status)
		}
	}
}

// One key that changed after the link was made refuses all of them.
func TestSeveralValuesKeyChangedMeanwhile(t *testing.T) {
	f := newPlainFixture(t)
	path := envPath(f.project, "svc")
	secretNow := f.ask(t, path, `{"values":[{"key":"A_SECRET"},{"key":"LATER","plain":true}]}`)
	valueNow := f.ask(t, path, `{"values":[{"key":"B_ID","plain":true},{"key":"LATER2"}]}`)
	entry := f.ask(t, f.entryPath(), `{"values":[{"key":"MODE","plain":true},{"key":"PRIV"}]}`)
	putKey(t, f.w, f.tok, f.project, "svc", "LATER", "a-secret-value", nil)
	no := false
	putKey(t, f.w, f.tok, f.project, "svc", "LATER2", "plain-now", &no)
	status, env := f.call(t, f.tok, http.MethodPut, f.entryPath(), `{"kind":"image","spec":{"kind":"service","image":"nginx"}}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	before := stored(f.w.mem)
	for _, c := range []struct {
		id, body, key, msg string
		status             int
	}{
		{secretNow, `{"values":[{"key":"A_SECRET","value":"x"},{"key":"LATER","value":"y"}]}`, "LATER", "LATER is a secret; ask for it without plain", 409},
		{valueNow, `{"values":[{"key":"B_ID","value":"x"},{"key":"LATER2","value":"y"}]}`, "LATER2", keyHasValueMsg("LATER2"), 409},
		{entry, `{"values":[{"key":"MODE","value":"x"},{"key":"PRIV","value":"y"}]}`, "PRIV", `PRIV: entry web has no private key PRIV; add it to secret_env as {"fill": true} first`, 404},
	} {
		status, env := f.fill(t, c.id, c.body)
		if status != c.status || env.Msg != c.msg || refusedKey(env) != c.key || f.state(t, c.id) != "pending" {
			t.Errorf("%d %q %q", status, env.Msg, refusedKey(env))
		}
	}
	if stored(f.w.mem) != before {
		t.Fatal("changed")
	}
}

// A protected project asks for the passkey once, before anything is saved.
func TestSeveralValuesInAProtectedProject(t *testing.T) {
	f := newPlainFixture(t)
	if _, err := f.w.mem.SetProjectProtected(context.Background(), f.sc.project.ID, true, f.w.now); err != nil {
		t.Fatal(err)
	}
	id := f.ask(t, envPath(f.project, "svc"), askPair)
	before := stored(f.w.mem)
	body := `{"values":[{"key":"S3_ID","value":"id-1"},{"key":"S3_SECRET","value":"` + vrSecret + `"}]}`
	status, env := f.fill(t, id, body)
	if status == http.StatusOK || stored(f.w.mem) != before || f.state(t, id) != "pending" {
		t.Fatalf("locked: %d %q", status, env.Msg)
	}
	if _, err := f.w.mem.SetProjectProtected(context.Background(), f.sc.project.ID, false, f.w.now); err != nil {
		t.Fatal(err)
	}
	if f.state(t, id) != "pending" {
		id = f.ask(t, envPath(f.project, "svc"), askPair)
	}
	status, env = f.fill(t, id, body)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
}

func TestSeveralValuesDecline(t *testing.T) {
	f := newPlainFixture(t)
	id := f.ask(t, envPath(f.project, "svc"), askPair)
	status, env := f.call(t, f.tok, http.MethodPost, reqPath(id)+"/decline", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if d := f.lastAudit(t, audit.ActionEnvSetValueRequestDeclined); fmt.Sprint(d["keys"]) != "[S3_ID S3_SECRET]" || f.state(t, id) != "declined" {
		t.Fatalf("audit %v", d)
	}
}

// A short secret can be part of another value by chance, and a secret may hold
// the plain value; both are saved (DD dn3t).
func TestSameTextIgnoresChance(t *testing.T) {
	items := []store.ValueItem{{Key: "PLAIN", Plain: true}, {Key: "HIDDEN"}}
	for _, c := range []struct {
		plain, hidden string
		same          bool
	}{
		{"region-1", "1", false},
		{"region-abcde", "abcde", false},
		{"region-abcdef", "abcdef", true},
		{"id-123", "id-123:the-secret", false},
		{"id-123", " ", false},
	} {
		plain, hidden := sameText(items, map[string]string{"PLAIN": c.plain, "HIDDEN": c.hidden})
		if (plain == "PLAIN" && hidden == "HIDDEN") != c.same {
			t.Errorf("%q and %q: %q %q", c.plain, c.hidden, plain, hidden)
		}
	}
}
