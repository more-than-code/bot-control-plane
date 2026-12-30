package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/ingest"
	"github.com/more-than-code/bot-control-plane/api/internal/kms"
	"github.com/more-than-code/bot-control-plane/api/internal/kms/kmstest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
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

// TestNoValueOpens: SQL answers and what a command on a host prints are masked
// without one value that does not open, and not shown when none does.
func TestNoValueOpens(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok, project := w.token(owner.ID), sc.project.ID.String()
	keeper := func(b string) *seal.Keeper {
		box, err := seal.New([]byte(strings.Repeat(b, 32)))
		if err != nil {
			t.Fatal(err)
		}
		return seal.NewKeeper(box, nil, 0)
	}
	check := func(want error, some bool) {
		t.Helper()
		one, err := w.srv.projectSecretForms(t.Context(), sc.project.ID)
		all, err2 := w.srv.orgSecretForms(t.Context(), sc.project.OrgID, owner.ID)
		if !errors.Is(err, want) || !errors.Is(err2, want) || some != (len(one) > 0) || some != (len(all) > 0) {
			t.Fatalf("%v %v, %d and %d forms", err, err2, len(one), len(all))
		}
	}
	w.srv.Secrets = keeper("a")
	check(nil, false)
	putEnv(t, w, tok, project, "svc", "FOO="+envSecret+"\n")
	w.srv.Secrets = keeper("b")
	putEnv(t, w, tok, project, "two", "BAR="+regSecret+"\n")
	check(nil, true)
	w.srv.Secrets = keeper("c")
	check(errNoneOpens, false)
}

// TestRevealKeepsItsChance: a generated value is shown once, and a try while AWS
// does not open it does not count.
func TestRevealKeepsItsChance(t *testing.T) {
	w := newWorld(t)
	var aws *kmstest.Server
	w.srv.Secrets, aws = kmsBox(t)
	owner := w.user("owner@ex.com", "Owner")
	sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	tok, project := w.token(owner.ID), sc.project.ID.String()
	genKey(t, w, tok, project, "svc", "PW", `{"kind":"password"}`)
	aws.Fail("DisabledException")
	status, env, _ := mustCall(t, w, tok, http.MethodPost, revealPath(project, "svc", "PW"), "")
	mustHTTP(t, status, env, http.StatusServiceUnavailable, "unavailable", msgKeysRefused)
	aws.Fail("")
	if reveal(t, w, tok, project, "svc", "PW") == "" {
		t.Fatal("not shown")
	}
}

// TestValueDoesNotOpen: a saved secret that is there and does not open can't be
// taken out of what a host writes. No log is shown then, and a short action
// hides every free text, for a container and for a program.
func TestValueDoesNotOpen(t *testing.T) {
	aws := func(kind string) func(*testing.T, *world, *kmstest.Server) {
		return func(_ *testing.T, _ *world, s *kmstest.Server) { s.Fail(kind) }
	}
	for name, c := range map[string]struct {
		breaks func(*testing.T, *world, *kmstest.Server)
		status int
		code   string
		msg    string
	}{
		"IncorrectKeyException":      {aws("IncorrectKeyException"), http.StatusInternalServerError, "error", msgLogHidden},
		"InvalidCiphertextException": {aws("InvalidCiphertextException"), http.StatusInternalServerError, "error", msgLogHidden},
		"another KMS key": {func(t *testing.T, w *world, _ *kmstest.Server) {
			client, err := kms.New(kms.Options{Key: kmstest.Key[:len(kmstest.Key)-1] + "c", AccessKeyID: kmstest.AccessKeyID, Secret: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"})
			if err != nil {
				t.Fatal(err)
			}
			w.srv.Secrets = seal.NewKeeper(nil, client, 0)
		}, http.StatusServiceUnavailable, "unavailable", msgKeysOther},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			var s *kmstest.Server
			w.srv.Secrets, s = kmsBox(t)
			owner := w.user("owner@ex.com", "Owner")
			sc := w.scene(owner, w.user("a@ex.com", "A"), w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
			tok, project, host := w.token(owner.ID), sc.project.ID.String(), sc.host.ID.String()
			putEnv(t, w, tok, project, "svc", "FOO="+envSecret+"\n")
			createImage(t, w, tok, sc.project.ID, "web", `{"kind":"service","image":"ghcr.io/joe/app","env_sets":["svc"]}`)
			status, env := w.do(tok, http.MethodPost, "/v1/projects/"+project+"/catalog", progBody("prog", map[string]any{"env_sets": []string{"svc"}}))
			mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
			programs := secretsPrograms(true, nil)
			for k, v := range allowImages() {
				programs[k] = v
			}
			conn := helloAgent(t, w, sc.host, sc.credPlain, sc.credID, programs, nil)
			tasks := watchTasks(t, conn, func(msg map[string]any) map[string]any {
				var payload map[string]any
				switch msg["kind"] {
				case "image_logs", "image_status", "image_stop", "image_restart":
					payload = map[string]any{"container": "web", "lines": []string{envSecret}, "truncated": false,
						"status": map[string]any{"container": envSecret, "state": "running", "restart_count": 0, "ports": []int{}}}
				default:
					return runReply(envSecret)(msg)
				}
				return map[string]any{"v": 1, "type": "task_result", "task_id": msg["task_id"], "state": "succeeded", "payload": payload}
			})
			c.breaks(t, w, s)
			for _, entry := range []string{"web", "prog"} {
				before := tasks.count()
				status, env, raw := postImage(t, w, tok, project, entry, "logs", host, "", nil)
				mustHTTP(t, status, env, c.status, c.code, c.msg)
				assertNoSecret(t, raw)
				if tasks.count() != before {
					t.Fatal("a log that can't be masked was asked for")
				}
				for _, action := range []string{"status", "stop"} {
					status, env, raw := postImage(t, w, tok, project, entry, action, host, entry+action, nil)
					mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
					assertNoSecret(t, raw)
				}
				if tasks.count() != before+2 {
					t.Fatalf("%s: %d tasks", entry, tasks.count()-before)
				}
			}
		})
	}
}

// TestMaskingFailures: which failures of masking hide everything, and which one
// counts of two.
func TestMaskingFailures(t *testing.T) {
	gone := errors.Join(errDecrypt, errGone)
	order := []error{nil, errGone, errDecrypt, kms.ErrRefused}
	for i, a := range order {
		for j, b := range order {
			if got := worse(a, b); got != order[max(i, j)] {
				t.Errorf("worse(%v, %v) = %v", a, b, got)
			}
		}
	}
	for err, want := range map[error]bool{errGone: false, gone: false, errDecrypt: true, seal.ErrOtherKey: true, kms.ErrUnreachable: true} {
		if notOpened(err) != want {
			t.Errorf("notOpened(%v) = %v", err, !want)
		}
	}
	if err := unread(errors.New("the database is away")); !errors.Is(err, errDecrypt) {
		t.Errorf("a value that can't be read: %v", err)
	}
	if err := unread(store.ErrNotFound); err != nil {
		t.Errorf("a set that is not there: %v", err)
	}
	var said *agentws.CallError
	if err := new(Server).logRefusal(worse(errGone, unread(errors.New("the database is away")))); !errors.As(err, &said) || said.Msg != msgLogNotRead {
		t.Errorf("values that were not read: %v", err)
	}
	for _, msg := range []string{msgKeysOther, msgKeysNoneOpens, msgLogHidden, msgLogNotRead} {
		if got := ingest.RedactCmdline(msg); got != msg {
			t.Errorf("masked: %q", got)
		}
	}
}
