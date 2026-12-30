package api

import (
	"net/http"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// kmsBox is a keeper that writes the new form and keeps nothing in memory.
func kmsBox(t *testing.T) (*seal.Keeper, *kmstest.Server) {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	aws := kmstest.New(t)
	k := seal.NewKeeper(nil, aws.Client(t), 0)
	if err := k.UseRecovery(id.Recipient().String()); err != nil {
		t.Fatal(err)
	}
	return k, aws
}

// TestKeysDown (docs/spec-keys-in-kms.md, "Errors"): while AWS does not open the
// saved secrets, nothing that could hold one is shown, what needs one is refused
// with the reason, and what needs none goes on.
func TestKeysDown(t *testing.T) {
	for kind, msg := range map[string]string{"DisabledException": msgKeysRefused, "KMSInternalException": msgKeysUnreachable} {
		t.Run(kind, func(t *testing.T) { testKeysDown(t, kind, msg) })
	}
}

func testKeysDown(t *testing.T, kind, msg string) {
	t.Parallel()
	w := newWorld(t)
	var aws *kmstest.Server
	w.srv.Secrets, aws = kmsBox(t)
	logged := captureLog(w)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok := w.token(owner.ID)
	project, host := sc.project.ID.String(), sc.host.ID.String()
	putEnv(t, w, tok, project, "svc", "FOO="+envSecret+"\n")
	putRegistry(t, w, tok, project, "ghcr.io", "bot", regSecret)
	createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"ghcr.io/joe/app","env_sets":["svc"]}`)
	conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, allowImages(), nil)
	tasks := watchTasks(t, conn, func(msg map[string]any) map[string]any {
		payload := map[string]any{"status": map[string]any{
			"container": secretEcho(), "state": "running", "restart_count": 0, "ports": []int{},
			"started_at": envSecret, "finished_at": regSecret,
		}}
		switch msg["kind"] {
		case "image_logs":
			payload = map[string]any{"container": "web", "lines": secretEchoLines(), "truncated": false}
		case "image_deploy":
			reply := imageDeployReply(msg, shaDigest(7))
			reply["payload"].(map[string]any)["lines"] = secretEchoLines()
			return reply
		}
		return map[string]any{"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded", "payload": payload}
	})

	status, env, raw := postImage(t, w, tok, project, "web", "deploy", host, "before", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertNoSecret(t, raw)
	status, env, raw = postImage(t, w, tok, project, "web", "logs", host, "", nil)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertNoSecret(t, raw)
	done := tasks.count()

	refused := func(what string, status int, env envelope, raw string) {
		t.Helper()
		if status != http.StatusServiceUnavailable || env.Code != "unavailable" || env.Msg != msg {
			t.Fatalf("%s: %d %s %q", what, status, env.Code, env.Msg)
		}
		assertNoSecret(t, raw)
	}
	aws.Fail(kind)
	for _, action := range []string{"logs", "deploy"} {
		status, env, raw = postImage(t, w, tok, project, "web", action, host, "down-"+action, nil)
		refused(action, status, env, raw)
	}
	if tasks.count() != done {
		t.Fatal("a refused action reached the host")
	}
	status, env, raw = mustCall(t, w, tok, http.MethodPut, envPath(project, "svc"), `{"dotenv":"FOO=other-secret-value\n"}`)
	refused("saving", status, env, raw)

	// Without a secret to open: the person can still stop an app and see its state.
	for _, action := range []string{"status", "stop", "restart"} {
		status, env, raw = postImage(t, w, tok, project, "web", action, host, "down-"+action, nil)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		assertNoSecret(t, raw)
		if got := objectPayload(t, env); got["state"] != "running" || got["container"] != "[REDACTED]" {
			t.Fatalf("%s: %s", action, raw)
		}
	}
	status, env, raw = mustCall(t, w, tok, http.MethodGet, "/v1/projects/"+project+"/catalog/web/deploys?host_id="+host, "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	assertNoSecret(t, raw)
	status, env, raw = mustCall(t, w, tok, http.MethodGet, envPath(project, "svc"), "")
	if status == http.StatusOK && strings.Contains(raw, envSecret) {
		t.Fatal("the env set shows a value")
	}

	// The masking of SQL, of commands on a host and of an automatic deploy's log.
	if forms, err := w.srv.projectSecretForms(t.Context(), sc.project.ID); keysDown(err) != msg || forms != nil {
		t.Fatalf("SQL would be shown: %v", err)
	}
	entry, err := w.mem.GetCatalogEntry(t.Context(), sc.project.ID, "web")
	if err != nil {
		t.Fatal(err)
	}
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		t.Fatal(err)
	}
	if tail, ok := w.srv.AutoTailHook(t.Context(), sc.project.ID, entry.ID, img, []string{"x " + envSecret}); ok || tail != nil {
		t.Fatal("an automatic deploy's log is kept")
	}

	aws.Fail("")
	for _, action := range []string{"logs", "deploy"} {
		status, env, raw = postImage(t, w, tok, project, "web", action, host, "after-"+action, nil)
		mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
		assertNoSecret(t, raw)
	}
	text := logged.String()
	assertNoSecret(t, text)
	if strings.Contains(text, "marker-aws-text") || strings.Contains(text, kmstest.Key) || strings.Contains(text, kmstest.AccessKeyID) {
		t.Fatalf("the log shows AWS's words: %s", text)
	}
}

// TestKeysUnconfirmed: a server without an old key saves nothing before its
// recovery key is confirmed.
func TestKeysUnconfirmed(t *testing.T) {
	w := newWorld(t)
	w.srv.Secrets = seal.NewKeeper(nil, kmstest.New(t).Client(t), 0)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	status, env, _ := mustCall(t, w, w.token(owner.ID), http.MethodPut, envPath(sc.project.ID.String(), "svc"), `{"dotenv":"FOO=x\n"}`)
	if status != http.StatusServiceUnavailable || env.Code != "unavailable" || env.Msg != msgKeysUnconfirmed {
		t.Fatalf("%d %s %q", status, env.Code, env.Msg)
	}
}
