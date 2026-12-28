package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func TestEnvKeyPreviewAndPut(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	const long = "abcdefghij0123456789"
	const plain = "visible-plain"

	status, env, _ := mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")

	status, env, raw := putKey(t, w, tok, project, "svc", "TOKEN", long, nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), catalog.SecretPreview(long))
	if _, ok := objectPayload(t, env)["keys"]; ok || strings.Contains(raw, long) {
		t.Fatalf("key put returned the set or the value %s", raw)
	}
	status, env, raw = mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got := keysByName(t, env)
	assertSecretKey(t, got["TOKEN"], catalog.SecretPreview(long))
	if strings.Contains(raw, long) {
		t.Fatal("get returned the secret")
	}
	if catalog.SecretPreview(long) != "abcd…" {
		t.Fatalf("preview %q", catalog.SecretPreview(long))
	}

	status, env, _ = putKey(t, w, tok, project, "svc", "VISIBLE", plain, boolPtr(false))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPlainKey(t, objectPayload(t, env), plain)

	status, env, raw = putKey(t, w, tok, project, "svc", "TOKEN", long+"-next", boolPtr(true))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), catalog.SecretPreview(long+"-next"))
	if strings.Contains(raw, long) {
		t.Fatal("update echoed the value")
	}

	status, env, raw = putKey(t, w, tok, project, "svc", "TOKEN", "should-not-echo-zz", boolPtr(false))
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "secret flag is fixed; delete and re-add the key")
	if strings.Contains(raw, "should-not-echo-zz") || strings.Contains(raw, long) {
		t.Fatalf("flag error echoed a value %s", raw)
	}
	status, env, _ = mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got = keysByName(t, env)
	assertSecretKey(t, got["TOKEN"], catalog.SecretPreview(long+"-next"))
	assertPlainKey(t, got["VISIBLE"], plain)

	status, env, _ = mustCall(t, w, tok, http.MethodGet, "/v1/projects/"+project+"/env-sets", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	items := listItems(t, env)
	if len(items) != 1 {
		t.Fatalf("list %#v", items)
	}
	listed := map[string]map[string]any{}
	for _, item := range items[0]["keys"].([]any) {
		row, _ := item.(map[string]any)
		listed[row["key"].(string)] = row
	}
	assertSecretKey(t, listed["TOKEN"], catalog.SecretPreview(long+"-next"))
	assertPlainKey(t, listed["VISIBLE"], plain)

	puts := map[string]map[string]any{}
	var tokenCreated []any
	for _, row := range auditRows(t, w, sc.project.ID) {
		if row.Action != audit.ActionEnvSetKeyPut || row.Decision != audit.DecisionAllowed {
			continue
		}
		if row.Via != audit.ViaConsole {
			t.Fatalf("via %s", row.Via)
		}
		detail := detailMap(t, row.Detail)
		name, _ := detail["key"].(string)
		if detail["set"] != "svc" || len(detail) != 3 {
			t.Fatalf("key_put detail %#v", detail)
		}
		puts[name] = detail
		if name == "TOKEN" {
			tokenCreated = append(tokenCreated, detail["created"])
		}
		if strings.Contains(string(row.Detail), long) || strings.Contains(string(row.Detail), plain) || strings.Contains(string(row.Detail), "should-not-echo-zz") {
			t.Fatalf("audit held a value %s", row.Detail)
		}
	}
	// ListAudit is newest first: the value update, then the create.
	if len(tokenCreated) != 2 || tokenCreated[0] != false || tokenCreated[1] != true {
		t.Fatalf("token created flags %#v", tokenCreated)
	}
	if puts["VISIBLE"]["created"] != true {
		t.Fatalf("visible audit %#v", puts["VISIBLE"])
	}
}

func TestEnvKeyValidation(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()

	status, env, raw := putKey(t, w, tok, project, "bad", "TOKEN", "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), "••••")

	status, env, raw = mustCall(t, w, tok, http.MethodPut, envKeyPath(project, "bad", "TOKEN"), `{"value":"kept","is_secret":null}`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), catalog.SecretPreview("kept"))

	status, env, raw = mustCall(t, w, tok, http.MethodPut, envKeyPath(project, "bad", "TOKEN"), `{"value":"nope","extra":true}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid json")
	if strings.Contains(raw, "nope") {
		t.Fatalf("unknown field echoed %s", raw)
	}

	for _, tc := range []struct {
		key, msg string
	}{
		{"1NO", "invalid env key"},
		{"PATH", "PATH is reserved"},
		{"LD_PRELOAD", "this variable changes what the program runs"},
	} {
		status, env, raw = putKey(t, w, tok, project, "bad", tc.key, "ZZKEYMARKER", nil)
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", tc.msg)
		if strings.Contains(raw, "ZZKEYMARKER") {
			t.Fatalf("%s echoed the value %s", tc.key, raw)
		}
	}

	longOK := strings.Repeat("b", 4096)
	status, env, raw = putKey(t, w, tok, project, "bad", "BOUND", longOK, nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), "bbbb…")
	if strings.Contains(raw, strings.Repeat("b", 20)) {
		t.Fatal("4096-byte value was returned")
	}
	for _, value := range []string{"ZZNEWLINE\nMARKER", "ZZNULMARKER\x00", strings.Repeat("c", 4097)} {
		body, err := json.Marshal(map[string]string{"value": value})
		if err != nil {
			t.Fatal(err)
		}
		status, env, raw = mustCall(t, w, tok, http.MethodPut, envKeyPath(project, "bad", "BOUND"), string(body))
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid env value")
		if strings.Contains(raw, "ZZNEWLINE") || strings.Contains(raw, "ZZNULMARKER") || strings.Contains(raw, strings.Repeat("c", 20)) {
			t.Fatalf("invalid value echoed %s", raw)
		}
	}

	w.srv.Secrets = nil
	status, env, raw = putKey(t, w, tok, project, "bad", "BOUND", "ZZUNSETMARKER", boolPtr(false))
	mustHTTP(t, status, env, http.StatusServiceUnavailable, "unavailable", "secrets key not configured")
	if strings.Contains(raw, "ZZUNSETMARKER") {
		t.Fatalf("unset key echoed %s", raw)
	}
	body, err := json.Marshal(map[string]string{"value": "ZZBAD\nMARKER"})
	if err != nil {
		t.Fatal(err)
	}
	status, env, raw = mustCall(t, w, tok, http.MethodPut, envKeyPath(project, "bad", "BOUND"), string(body))
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "invalid env value")
	if strings.Contains(raw, "ZZBAD") {
		t.Fatalf("validation echoed %s", raw)
	}
	status, env, raw = mustCall(t, w, tok, http.MethodGet, envPath(project, "bad"), "")
	mustHTTP(t, status, env, http.StatusServiceUnavailable, "unavailable", "secrets key not configured")
	if strings.Contains(raw, "kept") {
		t.Fatal("get without a key returned a secret")
	}
}

func TestEnvKeySecretEmpty(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	const kept = "kept-secret-value"

	status, env, _ := putKey(t, w, tok, project, "svc", "TOKEN", kept, nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	status, env, _ = putKey(t, w, tok, project, "svc", "PLAIN", "x", boolPtr(false))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	before := countAction(w.mem.AllAudits(), audit.ActionEnvSetKeyPut)
	for _, secret := range []*bool{nil, boolPtr(true)} {
		status, env, _ = putKey(t, w, tok, project, "svc", "TOKEN", "", secret)
		mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", "a secret value cannot be empty; delete the key instead")
	}
	if countAction(w.mem.AllAudits(), audit.ActionEnvSetKeyPut) != before {
		t.Fatal("refused empty secret wrote an env_set.key_put audit row")
	}
	status, env, _ = mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, keysByName(t, env)["TOKEN"], catalog.SecretPreview(kept))

	status, env, _ = putKey(t, w, tok, project, "svc", "PLAIN", "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPlainKey(t, objectPayload(t, env), "")
	status, env, _ = putKey(t, w, tok, project, "svc", "FRESH", "", boolPtr(true))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), "••••")
}

func TestEnvKeyPatchAbsent(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	putKey(t, w, tok, project, "svc", "TOKEN", envSecret, nil)
	path := envKeyPath(project, "svc", "TOKEN")
	status, env, raw := mustCall(t, w, tok, http.MethodPatch, path, `{"is_secret":false}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	if !strings.Contains(raw, `"payload":null`) {
		t.Fatalf("patch body %s", raw)
	}
	delegated := tokenKind(t, w, owner.ID, store.KindDelegated)
	before := countAction(w.mem.AllAudits(), audit.ActionDelegatedDenied)
	status, env, raw = mustCall(t, w, delegated, http.MethodPatch, path, `{"is_secret":false}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	if countAction(w.mem.AllAudits(), audit.ActionDelegatedDenied) != before {
		t.Fatal("unregistered patch audited delegated.denied")
	}
	status, env, _ = mustCall(t, w, tok, http.MethodGet, "/v1/no-such-route", "")
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
	status, env, _ = mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, keysByName(t, env)["TOKEN"], catalog.SecretPreview(envSecret))
}

func TestEnvNewKeysSecret(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	const long = "abcdefghij0123456789"
	body, err := json.Marshal(map[string]any{"dotenv": "VISIBLE=visible-plain\n", "new_keys_secret": false})
	if err != nil {
		t.Fatal(err)
	}
	status, env, _ := mustCall(t, w, tok, http.MethodPut, envPath(project, "svc"), string(body))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPlainKey(t, keysByName(t, env)["VISIBLE"], "visible-plain")
	body, err = json.Marshal(map[string]string{"dotenv": "VISIBLE=visible-next\nSECRET=" + long + "\n"})
	if err != nil {
		t.Fatal(err)
	}
	status, env, raw := mustCall(t, w, tok, http.MethodPut, envPath(project, "svc"), string(body))
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got := keysByName(t, env)
	assertPlainKey(t, got["VISIBLE"], "visible-next")
	assertSecretKey(t, got["SECRET"], catalog.SecretPreview(long))
	if strings.Contains(raw, long) {
		t.Fatal("dotenv put returned the secret")
	}
}

func TestEnvKeyRoles(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	admin := w.user("a@ex.com", "A")
	sc := w.scene(owner, admin, w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	project := sc.project.ID.String()
	path := envKeyPath(project, "svc", "TOKEN")
	viewer := w.token(sc.spare.ID)
	status, env := w.do(viewer, http.MethodPut, path, `{"value":"nope"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	status, env = w.do(viewer, http.MethodDelete, path, "")
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	status, env = w.do(w.token(sc.extra.ID), http.MethodPut, path, `{"value":"nope"}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")

	delegated := tokenKind(t, w, owner.ID, store.KindDelegated)
	before := len(w.mem.AllAudits())
	status, env = w.do(delegated, http.MethodPut, path, `{"value":"nope-delegated"}`)
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	rows := w.mem.AllAudits()
	if len(rows) != before+1 {
		t.Fatalf("delegated put audits %d", len(rows)-before)
	}
	assertDelegatedDenied(t, rows[len(rows)-1], owner.ID, "PUT /v1/projects/{id}/env-sets/{set}/keys/{key}")
	before = len(rows)
	status, env = w.do(delegated, http.MethodDelete, path, "")
	mustHTTP(t, status, env, http.StatusForbidden, "forbidden", "forbidden")
	rows = w.mem.AllAudits()
	if len(rows) != before+1 {
		t.Fatalf("delegated delete audits %d", len(rows)-before)
	}
	assertDelegatedDenied(t, rows[len(rows)-1], owner.ID, "DELETE /v1/projects/{id}/env-sets/{set}/keys/{key}")
	if _, err := w.mem.GetEnvSet(context.Background(), sc.project.ID, "svc"); err != store.ErrNotFound {
		t.Fatal("delegated key route wrote a set")
	}

	status, env, _ = putKey(t, w, w.token(admin.ID), project, "svc", "TOKEN", "admin-secret-value", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertSecretKey(t, objectPayload(t, env), catalog.SecretPreview("admin-secret-value"))
}

func TestEnvSecretRedactionShowsNoPreview(t *testing.T) {
	const long = "abcdefghij0123456789"
	const short = "abcd1234"
	const fileSecret = "file-secret-piece-xyz"
	const reg = "registry-token-value"
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	putEnv(t, w, tok, project, "svc", "LONG="+long+"\nSHORT="+short+"\n")
	putFile(t, w, tok, project, "key.json", fileSecret, nil)
	putRegistry(t, w, tok, project, "docker.io", "bot", reg)
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"nginx","env_sets":["svc"],"files":[{"file":"key.json","target":"/run/secrets/key.json"}]}`)
	programs := allowImages()
	programs["files"] = true
	b64 := base64.StdEncoding.EncodeToString([]byte(long))
	// The last line is what an agent sends: it has put the preview in already.
	lines := []string{"long " + long, "b64 " + b64, "short " + short, "file " + fileSecret, "reg " + reg, "agent " + catalog.SecretPreview(long)}
	want := []string{
		"long [REDACTED]",
		"b64 [REDACTED]",
		"short [REDACTED]",
		"file [REDACTED]",
		"reg [REDACTED]",
		"agent [REDACTED]",
	}
	if catalog.SecretPreview(long) != "abcd…" {
		t.Fatalf("preview %q", catalog.SecretPreview(long))
	}
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, programs, nil)
	log := watchTasks(t, conn, func(msg map[string]any) map[string]any {
		kind, _ := msg["kind"].(string)
		if kind == "image_logs" {
			return map[string]any{
				"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded",
				"payload": map[string]any{"container": "web", "lines": lines, "truncated": false},
			}
		}
		reply := imageDeployReply(msg, shaDigest(8))
		reply["payload"].(map[string]any)["lines"] = lines
		return reply
	})
	host := sc.host.ID.String()
	status, env, raw := postImage(t, w, tok, project, "web", "deploy", host, "prev-1", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPreviewLines(t, "deploy", env, raw, want, []string{long, short, fileSecret, reg, b64, catalog.SecretPreview(long)})
	status, env, raw = postImage(t, w, tok, project, "web", "logs", host, "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPreviewLines(t, "logs", env, raw, want, []string{long, short, fileSecret, reg, b64, catalog.SecretPreview(long)})
	if log.count() != 2 {
		t.Fatalf("tasks %d", log.count())
	}
}

func TestEnvSecretForms(t *testing.T) {
	v := "ab\"cd-0123456789"
	raw, err := json.Marshal(v)
	if err != nil || len(raw) < 2 {
		t.Fatal(err)
	}
	inner := string(raw[1 : len(raw)-1])
	forms := envSecretForms([]string{v})
	for _, form := range []string{v, inner, base64.StdEncoding.EncodeToString([]byte(v)), catalog.SecretPreview(v)} {
		if got := redactExact("x "+form, forms); got != "x [REDACTED]" {
			t.Fatalf("form %q redacted to %q", form, got)
		}
	}
	// The marker of a short value says nothing about it and stays.
	if got := redactExact("x "+catalog.SecretPreview(""), envSecretForms([]string{"abcd1234"})); got != "x "+catalog.SecretPreview("") {
		t.Fatalf("short value's marker %q", got)
	}
}

// An env value has no line break, so a private key is saved with \n written out,
// or inside JSON. A program that reads it prints its lines (DD 6g2c).
func TestEnvSecretOfSeveralLines(t *testing.T) {
	const first, second, last = "-----BEGIN A TEST KEY-----", "MIIfirstLineOfTheKey0123456789", "endOfTheKey0123456789=="
	const key = first + `\n` + second + `\r\n` + last + `\n`
	account := `{"type":"x","key":"` + second + `\n` + last + `"}`
	w := newWorld(t)
	w.srv.Secrets = testBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project := sc.project.ID.String()
	status, env, _ := putKey(t, w, tok, project, "svc", "TLS_KEY", key, nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"nginx","env_sets":["svc"]}`)
	lines := []string{"TLS_KEY=" + first, second, "  " + last, "started"}
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, allowImages(), nil)
	watchTasks(t, conn, func(msg map[string]any) map[string]any {
		return map[string]any{
			"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded",
			"payload": map[string]any{"container": "web", "lines": lines, "truncated": false},
		}
	})
	status, env, raw := postImage(t, w, tok, project, "web", "logs", sc.host.ID.String(), "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertPreviewLines(t, "logs", env, raw, []string{"TLS_KEY=[REDACTED]", "[REDACTED]", "  [REDACTED]", "started"}, []string{first, second, last})

	for _, c := range []struct{ name, value, line, want string }{
		{"the whole value", key, "x " + key, "x [REDACTED]"},
		{"a line of a string in a JSON value", account, "key " + second, "key [REDACTED]"},
		{"a line under 16 bytes stays", `listen 8080\n` + second, "listen 8080", "listen 8080"},
		{"JSON that does not escape HTML", `a"b&c<d>0123`, `{"v":"a\"b&c<d>0123"}`, `{"v":"[REDACTED]"}`},
	} {
		if got := redactExact(c.line, envSecretForms([]string{c.value})); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// Every form is looked for in every line of a log, so the number of forms is
// the cost of a read: it stays bounded at the most an entry can have.
func TestEnvSecretFormsAreBounded(t *testing.T) {
	part := func(i int) string { return fmt.Sprintf("%017d", i) }
	value := func(from, n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = part(from + i)
		}
		return strings.Join(parts, `\n`)
	}
	// 8 sets of 256 keys, each value about 4096 bytes.
	var values []string
	for i := range 8 * 256 {
		values = append(values, value(i*215, 215))
	}
	forms := envSecretForms(values)
	if len(forms) != 1 || redactExact("up "+part(7), forms) != "[REDACTED]" || redactExact("", forms) != "" {
		t.Fatalf("%d forms, %q", len(forms), redactExact("up", forms))
	}
	if merged := mergeSecretForms(secretForms([]string{"another"}), forms); len(merged) != 1 || redactExact("up", merged) != "[REDACTED]" {
		t.Errorf("merged with others: %d forms", len(merged))
	}
	forms = envSecretForms([]string{value(0, envPartsMax)})
	if len(forms) < envPartsMax || len(forms) > envPartsMax+8 {
		t.Errorf("%d forms for %d parts", len(forms), envPartsMax)
	}
	if got := redactExact("up "+part(envPartsMax-1), forms); got != "up [REDACTED]" {
		t.Errorf("%q", got)
	}
}

func putKey(t *testing.T, w *world, tok, project, set, key, value string, secret *bool) (int, envelope, string) {
	t.Helper()
	body := map[string]any{"value": value}
	if secret != nil {
		body["is_secret"] = *secret
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return mustCall(t, w, tok, http.MethodPut, envKeyPath(project, set, key), string(raw))
}

func envKeyPath(project, set, key string) string {
	return envPath(project, set) + "/keys/" + key
}

func keysByName(t *testing.T, env envelope) map[string]map[string]any {
	t.Helper()
	raw, ok := objectPayload(t, env)["keys"].([]any)
	if !ok {
		t.Fatalf("keys %#v", objectPayload(t, env)["keys"])
	}
	out := map[string]map[string]any{}
	for _, item := range raw {
		row, _ := item.(map[string]any)
		name, _ := row["key"].(string)
		out[name] = row
	}
	return out
}

func assertSecretKey(t *testing.T, row map[string]any, preview string) {
	t.Helper()
	if row["is_secret"] != true || row["value"] != nil || row["preview"] != preview {
		t.Fatalf("secret key %#v want preview %q", row, preview)
	}
}

func assertPlainKey(t *testing.T, row map[string]any, value string) {
	t.Helper()
	if row["is_secret"] != false || row["value"] != value || row["preview"] != nil {
		t.Fatalf("plain key %#v want %q", row, value)
	}
}

func assertPreviewLines(t *testing.T, label string, env envelope, raw string, want []string, absent []string) {
	t.Helper()
	got, _ := objectPayload(t, env)["lines"].([]any)
	if len(got) != len(want) {
		t.Fatalf("%s lines %#v", label, got)
	}
	for i, line := range want {
		if got[i] != line {
			t.Fatalf("%s line %d %q want %q", label, i, got[i], line)
		}
	}
	for _, secret := range absent {
		if secret != "" && strings.Contains(raw, secret) {
			t.Fatalf("%s still contains a %d-byte secret form", label, len(secret))
		}
	}
}
