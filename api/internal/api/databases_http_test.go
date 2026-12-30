package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
	"github.com/more-than-code/product-kit/server/safefetch"
)

// Database backups (api-v1 v1.91, spec docs/spec-database-backup.md).

const (
	bkPassword   = "marker-db-password"
	bkURL        = "postgres://app:" + bkPassword + "@127.0.0.1:5432/shop"
	bkStorageKey = "marker-storage-secret"
)

type fixedIP string

func (r fixedIP) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr(string(r))}, nil
}

// bkStorage is an S3 stand-in. status, when set, is every answer.
type bkStorage struct {
	mu     sync.Mutex
	files  map[string]int
	status int
}

func (b *bkStorage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.status != 0 {
		w.WriteHeader(b.status)
		return
	}
	size, ok := b.files[r.URL.Path]
	switch {
	case r.Method == http.MethodPut:
		b.files[r.URL.Path] = len(body)
	case r.Method == http.MethodDelete:
		delete(b.files, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	case ok:
		w.Header().Set("Content-Length", fmt.Sprint(size))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (b *bkStorage) set(path string, size int) {
	b.mu.Lock()
	b.files[path] = size
	b.mu.Unlock()
}

func (b *bkStorage) answer(status int) {
	b.mu.Lock()
	b.status = status
	b.mu.Unlock()
}

func (b *bkStorage) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.files)
}

// bkFixture is a project with a database secret, an online host and an
// organization storage. deploy answers each backup task; nil is a good run.
type bkFixture struct {
	*pkWorld
	t       *testing.T
	sc      scene
	owner   store.User
	tok     string // console, with a passkey check
	phone   *passkeytest.Authenticator
	mcp     string
	viewer  string
	reader  store.User // whose token viewer is
	logs    *bytes.Buffer
	storage *bkStorage
	conn    *websocket.Conn
	mu      sync.Mutex
	deploy  func(task map[string]any) map[string]any
	remove  func(task map[string]any) map[string]any
	other   func(task map[string]any) map[string]any
	tasks   *taskLog
}

func newBKFixture(t *testing.T) *bkFixture {
	t.Helper()
	pw := newPKWorld(t)
	w := pw.world
	logs := captureLog(w)
	owner, viewer := w.user("owner@ex.com", "Owner"), w.user("v@ex.com", "V")
	f := &bkFixture{pkWorld: pw, t: t, owner: owner, reader: viewer, logs: logs, storage: &bkStorage{files: map[string]int{}}}
	f.sc = w.scene(owner, w.user("a@ex.com", "A"), viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	f.tok, f.mcp, f.viewer = w.token(owner.ID), tokenKind(t, w, owner.ID, store.KindDelegated), w.token(viewer.ID)

	srv := httptest.NewTLSServer(f.storage)
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	w.srv.objectOptions = safefetch.Options{
		Resolver: fixedIP("93.184.216.34"),
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
		TLS: &tls.Config{RootCAs: roots},
	}
	w.srv.databaseRuns.checkPauses = []time.Duration{time.Millisecond}
	// A hub on the clock the test moves.
	clock := func() time.Time { return pw.at }
	w.hub = agentws.New(w.mem, w.srv.Audit, w.srv.logger(), clock)
	w.srv.Hub, w.ws = w.hub, httptest.NewServer(w.hub)
	t.Cleanup(w.ws.Close)
	t.Cleanup(w.hub.CloseAll)
	w.hub.SetLateHook(w.srv.LateResultHook)
	t.Cleanup(w.srv.databaseRuns.background.Wait)

	yes := true
	if status, env, _ := putKey(t, w, f.tok, f.sc.project.ID.String(), "db", "PASSWORD", bkPassword, &yes); env.Code != "ok" {
		t.Fatal(status, env)
	}
	if status, env, _ := putKey(t, w, f.tok, f.sc.project.ID.String(), "db", "URL", "postgres://app:${PASSWORD}@127.0.0.1:5432/shop", &yes); env.Code != "ok" {
		t.Fatal(status, env)
	}
	f.agent(w)
	f.phone = passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, f.tok, f.phone, "Phone")
	return f
}

// agent connects the host to w and answers its container tasks.
func (f *bkFixture) agent(w *world) {
	f.t.Helper()
	programs := allowImages()
	programs["host_network"], programs["files"] = true, true
	f.conn = helloAgent(f.t, w, f.sc.host, f.sc.credPlain, f.sc.credID, programs, nil)
	f.tasks = watchTasks(f.t, f.conn, func(task map[string]any) map[string]any {
		f.mu.Lock()
		deploy, remove, other := f.deploy, f.remove, f.other
		f.mu.Unlock()
		switch task["kind"] {
		case "image_deploy":
			if deploy == nil {
				return f.good(task)
			}
			return deploy(task)
		case "image_remove":
			if remove != nil {
				return remove(task)
			}
		}
		if other != nil {
			if reply := other(task); reply != nil {
				return reply
			}
		}
		return imageStatusReply(task)
	})
}

func (f *bkFixture) onDeploy(fn func(map[string]any) map[string]any) {
	f.mu.Lock()
	f.deploy = fn
	f.mu.Unlock()
}

func (f *bkFixture) onRemove(fn func(map[string]any) map[string]any) {
	f.mu.Lock()
	f.remove = fn
	f.mu.Unlock()
}

// onOther answers the other container tasks; nil is the usual answer.
func (f *bkFixture) onOther(fn func(map[string]any) map[string]any) {
	f.mu.Lock()
	f.other = fn
	f.mu.Unlock()
}

func bkEnv(task map[string]any) map[string]any {
	return task["spec"].(map[string]any)["env"].(map[string]any)
}

// good uploads both files as the program would and answers its result.
func (f *bkFixture) good(task map[string]any) map[string]any {
	for key, size := range map[string]int{backup.EnvDumpLink: 5000, backup.EnvManifestLink: 300} {
		u, err := url.Parse(bkEnv(task)[key].(string))
		if err != nil {
			f.t.Error(err)
			return nil
		}
		f.storage.set(u.Path, size)
	}
	sum := strings.Repeat("a", 64)
	return bkReply(task, 0, "step dump", `result {"v":1,"ok":true,"dump":{"bytes":5000,"sha256":"`+sum+`"},"manifest":{"bytes":300,"sha256":"`+sum+
		`"},"server":180001,"tables":3,"rows":42,"other":["audit"],"other_total":1,"large_objects":2}`)
}

func bkReply(task map[string]any, exit int, lines ...string) map[string]any {
	r := imageDeployReply(task, shaDigest(1))
	p := r["payload"].(map[string]any)
	p["exit_code"], p["lines"] = exit, lines
	st := p["status"].(map[string]any)
	st["state"], st["exit_code"] = "exited", exit
	if exit != 0 {
		r["state"], p["outcome"] = "failed", "failed"
	}
	return r
}

func bkFailed(reason string) func(map[string]any) map[string]any {
	return func(task map[string]any) map[string]any {
		return bkReply(task, 1, "step connect", `result {"v":1,"ok":false,"reason":"`+reason+`"}`)
	}
}

func (f *bkFixture) call(tok, method, path, body string) (int, envelope) {
	f.t.Helper()
	status, env, raw := pkCall(f.t, f.world, tok, method, path, body)
	f.noValue("answer of "+method+" "+path, raw)
	return status, env
}

func (f *bkFixture) noValue(where, text string) {
	f.t.Helper()
	if strings.Contains(text, "marker") || strings.Contains(text, "X-Amz") {
		f.t.Fatalf("%s holds a secret: %s", where, text)
	}
}

func (f *bkFixture) orgPath() string {
	return "/v1/orgs/" + f.sc.project.OrgID.String() + "/backup-storage"
}

func (f *bkFixture) path(rest string) string {
	return "/v1/projects/" + f.sc.project.ID.String() + "/databases" + rest
}

func bkStorageBody(more string) string {
	return `{"endpoint":"https://s3.example.com/","region":"ap-southeast-2","bucket":"backups","key_id":"KEY1"` + more + `}`
}

// setStorage sets the organization storage and returns the recovery key.
func (f *bkFixture) setStorage() string {
	f.t.Helper()
	status, env := f.call(f.tok, http.MethodPost, f.orgPath()+"/recovery-key", "")
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
	key := objectPayload(f.t, env)["recovery_key"].(string)
	status, env = f.call(f.tok, http.MethodPut, f.orgPath(), bkStorageBody(`,"secret":"`+bkStorageKey+`","recovery_key":"`+key+`"`))
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	return key
}

func (f *bkFixture) settings(more string) string {
	return `{"host_id":"` + f.sc.host.ID.String() + `","url_ref":"db.URL","network":"host","schemas":["public"],"test":"off"` + more + `}`
}

func (f *bkFixture) put(more string) {
	f.t.Helper()
	status, env := f.call(f.tok, http.MethodPut, f.path("/shop"), f.settings(more))
	if env.Code != "ok" {
		f.t.Fatal(status, env)
	}
}

// sweep runs one sweep and everything it started. The first sweep of a run
// leaves its follow-up work to the wake, which the test does not run.
func (f *bkFixture) sweep() {
	f.srv.SweepDatabases(context.Background())
	f.srv.databaseRuns.background.Wait()
}

func (f *bkFixture) runs() []map[string]any {
	f.t.Helper()
	status, env := f.call(f.mcp, http.MethodGet, f.path("/shop/runs"), "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	var out []map[string]any
	for _, v := range objectPayload(f.t, env)["items"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func (f *bkFixture) backUp() {
	f.t.Helper()
	f.later(time.Second) // runs are listed by time
	status, env := f.call(f.mcp, http.MethodPost, f.path("/shop/backup"), "")
	mustHTTP(f.t, status, env, http.StatusAccepted, "ok", "ok")
}

// later moves the clock and keeps the host online.
func (f *bkFixture) later(d time.Duration) {
	f.t.Helper()
	f.advance(d)
	writeFrame(f.t, f.conn, map[string]any{"v": 1, "type": "ping"})
	waitUntil(f.t, func() bool { return f.hub.Status(f.sc.host, f.at) == "online" })
}

func noteCode(v any) string {
	m, _ := v.(map[string]any)
	code, _ := m["code"].(string)
	if code != "" && m["msg"] == "" {
		return "no sentence for " + code
	}
	return code
}

func TestBackupStorage(t *testing.T) {
	f := newBKFixture(t)
	status, env := f.call(f.mcp, http.MethodGet, f.orgPath(), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if objectPayload(t, env)["storage"] != nil {
		t.Fatal("a storage before one is set")
	}
	if status, env := f.call(f.viewer, http.MethodGet, f.orgPath(), ""); status != http.StatusForbidden {
		t.Fatal(status, env)
	}
	unchecked := f.token(f.owner.ID)
	for _, c := range [][3]string{
		{http.MethodPut, "", bkStorageBody(`,"secret":"` + bkStorageKey + `"`)}, {http.MethodDelete, "", ""}, {http.MethodPost, "/recovery-key", ""},
	} {
		if status, env := f.call(unchecked, c[0], f.orgPath()+c[1], c[2]); env.Code != "step_up_required" {
			t.Fatal(c, status, env)
		}
	}

	key := f.setStorage()
	if f.storage.count() != 0 {
		t.Fatal("the check left a file")
	}
	st, err := f.mem.GetBackupStorage(context.Background(), f.sc.project.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := age.ParseX25519Identity(key)
	if st.RecoveryRecipient != id.Recipient().String() || st.Endpoint != "https://s3.example.com" || bytes.Contains(st.Ciphertext, []byte("marker")) {
		t.Fatalf("stored %+v", st)
	}
	if plain, err := f.srv.Secrets.Open(t.Context(), seal.BackupStorageAAD(st.OrgID.String(), st.ID.String()), seal.Sealed{Nonce: st.Nonce, Ciphertext: st.Ciphertext, KeyVersion: seal.KeyVersion}); err != nil || string(plain) != bkStorageKey {
		t.Fatal("the secret does not open")
	}

	other, _ := age.GenerateX25519Identity()
	for name, c := range map[string]struct{ body, msg string }{
		"same key, new region":  {`{"endpoint":"https://s3.example.com","region":"auto","bucket":"backups","key_id":"KEY1"}`, ""},
		"secret to a new place": {`{"endpoint":"https://evil.example.com","region":"auto","bucket":"backups","key_id":"KEY1"}`, msgStorageSecret},
		"public recovery key":   {bkStorageBody(`,"recovery_key":"` + other.Recipient().String() + `"`), ""},
		"bad recovery key":      {bkStorageBody(`,"recovery_key":"AGE-SECRET-KEY-1NO"`), msgRecoveryKey},
		"http":                  {`{"endpoint":"http://s3.example.com","region":"auto","bucket":"backups","key_id":"KEY1"}`, storageFieldMsgs["endpoint"]},
	} {
		status, env := f.call(f.tok, http.MethodPut, f.orgPath(), c.body)
		if c.msg == "" && env.Code != "ok" || c.msg != "" && (env.Code != "bad_request" || env.Msg != c.msg) {
			t.Errorf("%s: %d %s %s", name, status, env.Code, env.Msg)
		}
	}
	f.storage.answer(http.StatusForbidden)
	if _, env := f.call(f.tok, http.MethodPut, f.orgPath(), bkStorageBody("")); env.Msg != msgStorageRefused {
		t.Fatal(env)
	}
	status, env = f.call(f.tok, http.MethodDelete, f.orgPath(), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if status, _ := f.call(f.tok, http.MethodDelete, f.orgPath(), ""); status != http.StatusNotFound {
		t.Fatal(status)
	}
	for _, row := range f.mem.AllAudits() {
		f.noValue("audit "+row.Action, string(row.Detail))
		if strings.Contains(string(row.Detail), "AGE-SECRET") {
			t.Fatal("an audit row holds a recovery key")
		}
	}
}

func TestBackupRun(t *testing.T) {
	f := newBKFixture(t)
	recovery, _ := age.ParseX25519Identity(f.setStorage())
	f.put("")
	f.sweep()

	run := f.runs()[0]
	if run["state"] != "succeeded" || run["stored"] != true || run["bytes"] != 5000.0 || run["rows"] != 42.0 || run["large_objects"] != 2.0 ||
		run["trigger"] != "schedule" || run["other_schemas"].([]any)[0] != "audit" || len(run["log_tail"].([]any)) != 0 {
		t.Fatalf("run %v", run)
	}
	if f.tasks.count() != 2 || f.tasks.raw(1)["kind"] != "image_remove" {
		t.Fatalf("%d tasks", f.tasks.count())
	}
	spec := f.tasks.raw(0)["spec"].(map[string]any)
	env := bkEnv(f.tasks.raw(0))
	body := spec["spec"].(map[string]any)
	if spec["entry"] != "deploybot-backup-shop" || spec["registry_auth"] != nil || body["image"] != backupImage || body["kind"] != "job" || body["network"] != "host" {
		t.Fatalf("spec %v", spec)
	}
	if env[backup.EnvDatabaseURL] != bkURL || env[backup.EnvPassword] != bkPassword {
		t.Fatal("the references of the secret are not resolved")
	}
	db, _ := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "shop")
	var keys []string
	if json.Unmarshal([]byte(env[backup.EnvRecipients].(string)), &keys) != nil || len(keys) != 2 || keys[0] != db.Recipient || keys[1] != recovery.Recipient().String() {
		t.Fatalf("recipients %v", keys)
	}
	secrets := fmt.Sprint(spec["secret_keys"])
	for _, k := range []string{backup.EnvDatabaseURL, backup.EnvPassword, backup.EnvDumpLink, backup.EnvManifestLink} {
		if !strings.Contains(secrets, k) {
			t.Errorf("%s is not marked secret", k)
		}
	}
	link, _ := url.Parse(env[backup.EnvDumpLink].(string))
	if want := "/backups/" + f.sc.project.OrgID.String() + "/" + f.sc.project.ID.String() + "/shop/"; !strings.HasPrefix(link.Path, want) || !strings.HasSuffix(link.Path, ".dump.age") {
		t.Fatalf("file %s", link.Path)
	}

	// Nothing is due until the next hour; then one run, however late.
	f.sweep()
	if len(f.runs()) != 1 {
		t.Fatal("a second run at once")
	}
	f.later(5 * time.Hour)
	f.sweep()
	f.sweep()
	if len(f.runs()) != 2 {
		t.Fatalf("%d runs after five hours", len(f.runs()))
	}
	if limit := bkEnv(f.tasks.raw(2))[backup.EnvTimeoutSec]; limit != "300" {
		t.Fatalf("limit %v", limit)
	}
	for _, row := range f.mem.AllAudits() {
		f.noValue("audit "+row.Action, string(row.Detail))
	}
	f.noValue("log", f.logs.String())
}

func TestBackupRunFailures(t *testing.T) {
	refuse := func(code, cause string) func(map[string]any) map[string]any {
		return func(task map[string]any) map[string]any {
			return map[string]any{"v": 1, "type": "task_reject", "task_id": task["task_id"], "error_code": code, "cause": cause}
		}
	}
	for name, c := range map[string]struct {
		deploy func(*bkFixture) func(map[string]any) map[string]any
		state  string
		reason string
	}{
		"the program's reason": {func(*bkFixture) func(map[string]any) map[string]any { return bkFailed("login") }, "failed", "login"},
		"killed": {func(*bkFixture) func(map[string]any) map[string]any {
			return func(task map[string]any) map[string]any { return bkReply(task, 137, "step dump") }
		}, "failed", reasonRunMemory},
		"no result line": {func(*bkFixture) func(map[string]any) map[string]any {
			return func(task map[string]any) map[string]any { return bkReply(task, 2, "panic") }
		}, "failed", reasonRunCrashed},
		"image refused":   {func(*bkFixture) func(map[string]any) map[string]any { return refuse("policy_denied", "image") }, "failed", reasonRunImage},
		"project refused": {func(*bkFixture) func(map[string]any) map[string]any { return refuse("policy_denied", "project") }, "failed", reasonRunProject},
		"busy":            {func(*bkFixture) func(map[string]any) map[string]any { return refuse("busy", "") }, "queued", ""},
		"file missing": {func(f *bkFixture) func(map[string]any) map[string]any {
			return func(task map[string]any) map[string]any {
				r := f.good(task)
				f.storage.mu.Lock()
				clear(f.storage.files)
				f.storage.mu.Unlock()
				return r
			}
		}, "failed", reasonRunFileMissing},
		"storage refuses": {func(f *bkFixture) func(map[string]any) map[string]any {
			return func(task map[string]any) map[string]any {
				f.storage.answer(http.StatusForbidden)
				return f.good(task)
			}
		}, "failed", reasonRunStorage},
	} {
		t.Run(name, func(t *testing.T) {
			f := newBKFixture(t)
			f.setStorage()
			f.put("")
			f.onDeploy(c.deploy(f))
			f.sweep()
			run := f.runs()[0]
			if run["state"] != c.state || noteCode(run["reason"]) != c.reason || run["stored"] != false {
				t.Fatalf("run %v", run)
			}
			if c.state == "queued" && noteCode(run["wait"]) != waitHostBusy {
				t.Fatalf("wait %v", run["wait"])
			}
			if got := f.srv.problemOpen(context.Background(), store.ProblemBackupStorage, f.sc.project.OrgID.String()); got != (c.reason == reasonRunStorage) {
				t.Errorf("storage problem open: %v", got)
			}
		})
	}
}

func TestBackupWaitsAndRefusals(t *testing.T) {
	f := newBKFixture(t)
	f.put("")
	last := func() map[string]any { f.sweep(); return f.runs()[0] }
	if run := last(); noteCode(run["wait"]) != waitStorage {
		t.Fatalf("without storage: %v", run)
	}
	f.setStorage()
	f.mem.InsertBatch(context.Background(), f.sc.host.ID, uuid.New(), bkMemory(f.at, 1_000_000_000, 100<<20), f.at)
	if run := last(); noteCode(run["wait"]) != waitMemory {
		t.Fatalf("without memory: %v", run)
	}
	f.later(time.Second)
	f.mem.InsertBatch(context.Background(), f.sc.host.ID, uuid.New(), bkMemory(f.at, 1_000_000_000, 400<<20), f.at)

	// Trouble a wait cannot fix ends the run with its reason.
	setPrograms(t, f.world, f.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, Docker: true, HostNetwork: true, Projects: []string{"another"}})
	if run := last(); noteCode(run["reason"]) != reasonRunProject {
		t.Fatalf("project not allowed: %v", run)
	}
	_, env := f.call(f.mcp, http.MethodGet, f.path("/shop"), "")
	if missing := objectPayload(t, env)["missing"].([]any); len(missing) != 1 || noteCode(missing[0]) != reasonRunProject {
		t.Fatalf("missing %v", missing)
	}
	setPrograms(t, f.world, f.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, Docker: true})
	f.backUp()
	if run := last(); noteCode(run["reason"]) != reasonRunHostNetwork {
		t.Fatalf("host network: %v", run)
	}
	setPrograms(t, f.world, f.sc.host.ID, &store.HostPrograms{Enabled: true, Images: true, Docker: true, HostNetwork: true})
	if !f.mem.SetNeedsValue(f.sc.project.ID, "db", "PASSWORD") {
		t.Fatal("no key")
	}
	f.backUp()
	if run := last(); noteCode(run["reason"]) != reasonRunSecret {
		t.Fatalf("secret: %v", run)
	}
	if f.tasks.count() != 0 {
		t.Fatal("a refused run reached the host")
	}
}

func bkMemory(at time.Time, total, available int64) []store.Sample {
	return []store.Sample{{M: "mem", T: at, Ints: map[string]int64{"total": total, "available": available}}}
}

// One database's run holds up a small host, and nobody else's other host.
func TestBackupOneAtATimePerSmallHost(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put("")
	if _, env := f.call(f.tok, http.MethodPut, f.path("/second"), f.settings("")); env.Code != "ok" {
		t.Fatal(env)
	}
	release := make(chan struct{})
	f.onDeploy(func(task map[string]any) map[string]any { <-release; return f.good(task) })
	ctx := context.Background()
	f.srv.SweepDatabases(ctx)
	f.srv.SweepDatabases(ctx)
	runs, _ := f.mem.ListActiveRuns(ctx)
	if len(runs) != 2 || runs[0].State == runs[1].State {
		t.Fatalf("active %+v", runs)
	}
	close(release)
	f.srv.databaseRuns.background.Wait()
	f.sweep()
	if runs, _ := f.mem.ListActiveRuns(ctx); len(runs) != 0 || f.storage.count() != 4 {
		t.Fatalf("%d left, %d files", len(runs), f.storage.count())
	}
}

// An API restart loses neither a result that arrives later nor a run whose
// result never does.
func TestBackupRunSurvivesRestart(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put("")
	ctx := context.Background()
	start := func() (store.DatabaseRun, map[string]any) {
		t.Helper()
		if len(f.runs()) == 0 {
			if err := f.srv.queueDue(ctx); err != nil {
				t.Fatal(err)
			}
		}
		active, _ := f.mem.ListActiveRuns(ctx)
		st, _ := f.mem.GetBackupStorage(ctx, f.sc.project.OrgID)
		task, at, end := uuid.New(), f.at, f.at.Add(10*time.Minute)
		key := "org/proj/shop/" + active[0].ID.String()
		if err := f.mem.StartRun(ctx, active[0].ID, f.sc.host.ID, store.RunStart{StorageID: &st.ID, ObjectKey: key, TaskID: &task, StartedAt: &at, LimitSec: 300, DeadlineAt: &end}); err != nil {
			t.Fatal(err)
		}
		return active[0], map[string]any{"task_id": task.String(), "spec": map[string]any{"env": map[string]any{
			backup.EnvDumpLink: "https://s3.example.com/backups/" + key + ".dump.age", backup.EnvManifestLink: "https://s3.example.com/backups/" + key + ".manifest.age"}}}
	}

	_, task := start()
	late := f.good(task)
	late["late"] = true
	writeFrame(t, f.conn, late)
	waitUntil(t, func() bool { return f.runs()[0]["state"] == "succeeded" })
	f.srv.databaseRuns.background.Wait()

	// The second run's result is lost: its container still has it.
	f.backUp()
	start()
	f.sweep()
	if f.runs()[0]["state"] != "running" {
		t.Fatal("ended before its deadline")
	}
	f.later(11 * time.Minute)
	f.sweep()
	if run := f.runs()[0]; noteCode(run["reason"]) != reasonRunNoResult {
		t.Fatalf("run %v", run)
	}
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}

func TestBackupContainerRemovalIsRepeated(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put("")
	f.onRemove(func(task map[string]any) map[string]any {
		return map[string]any{"v": 1, "type": "task_reject", "task_id": task["task_id"], "error_code": "busy"}
	})
	f.sweep()
	if left, _ := f.mem.ListRunCleanups(context.Background()); len(left) != 1 {
		t.Fatalf("%d containers to remove", len(left))
	}
	f.onRemove(nil)
	f.sweep()
	if left, _ := f.mem.ListRunCleanups(context.Background()); len(left) != 0 {
		t.Fatal("not removed")
	}
}

// hostBusy answers a task as an agent without a free slot does.
func hostBusy(task map[string]any) map[string]any {
	return map[string]any{"v": 1, "type": "task_reject", "task_id": task["task_id"], "error_code": "busy"}
}

// A host that says it is busy, to a backup or to a removal, is asked again at
// the next minute and not at once.
func TestBackupBusyHostIsNotAskedAtOnce(t *testing.T) {
	for name, set := range map[string]func(*bkFixture){
		"backup":  func(f *bkFixture) { f.onDeploy(hostBusy) },
		"removal": func(f *bkFixture) { f.onRemove(hostBusy) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newBKFixture(t)
			f.setStorage()
			f.put("")
			set(f)
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			f.srv.RunDatabaseSweep(ctx) // woken by the put
			f.srv.databaseRuns.background.Wait()
			// One backup, the removal at its end, and at most two repeats: by
			// the sweep that started the backup, when the backup ends before
			// that sweep comes to the leftovers, and by the one the end wakes.
			if kinds := f.tasks.kinds(); len(kinds) == 0 || len(kinds) > 4 {
				t.Fatalf("%d tasks sent: %v", len(kinds), kinds)
			}
		})
	}
}

// A container left by an earlier run does not keep the next run from being
// sent once it is marked running.
func TestBackupStartsBesideALeftoverContainer(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put(`,"schedule":{"every":"off"}`)
	leftovers := func() int {
		left, _ := f.mem.ListRunCleanups(context.Background())
		return len(left)
	}
	for i := range 10 {
		f.later(30 * time.Minute) // a person may ask for six an hour
		f.onRemove(hostBusy)
		f.backUp()
		f.sweep()
		if leftovers() == 0 {
			t.Fatal("nothing left to remove")
		}
		f.onRemove(nil)
		f.backUp()
		f.sweep()
		if run := f.runs()[0]; run["state"] != "succeeded" {
			t.Fatalf("round %d: %v", i, run)
		}
		f.sweep()
		if n := leftovers(); n != 0 {
			t.Fatalf("round %d: %d containers left", i, n)
		}
	}
}

// A database set up again under the name of a removed one has the same
// container name on the host.
func TestBackupOfARecreatedDatabase(t *testing.T) {
	ctx := context.Background()
	again := func(f *bkFixture) {
		f.t.Helper()
		if status, env := f.call(f.tok, http.MethodDelete, f.path("/shop"), ""); env.Code != "ok" {
			f.t.Fatal(status, env)
		}
		f.put("")
	}
	going := func(map[string]any) map[string]any { return map[string]any{"v": 1, "type": "ping"} }
	// On a big host, which has room for two runs.
	setUp := func(t *testing.T) *bkFixture {
		f := newBKFixture(t)
		f.setStorage()
		f.mem.InsertBatch(ctx, f.sc.host.ID, uuid.New(), bkMemory(f.at, 8<<30, 4<<30), f.at)
		f.put("")
		return f
	}

	t.Run("the old container is not removed during the new run", func(t *testing.T) {
		f := setUp(t)
		f.onRemove(hostBusy)
		f.sweep()
		// A backup and its refused removal, which the same sweep may already
		// have repeated: that depends on whether the backup ended before the
		// sweep came to the leftovers.
		before := f.tasks.count()
		again(f)
		f.onRemove(nil)
		f.onDeploy(going)
		f.srv.SweepDatabases(ctx)
		waitUntil(t, func() bool { return f.tasks.count() > before })
		f.srv.SweepDatabases(ctx)
		time.Sleep(100 * time.Millisecond)
		if kinds := f.tasks.kinds(); !slices.Equal(kinds[before:], []string{"image_deploy"}) {
			t.Fatalf("the new run's container was removed: %v, then %v", kinds[:before], kinds[before:])
		}
		f.hub.CloseAll() // ends the wait for the run that never answers
	})

	t.Run("the new run waits for the old one", func(t *testing.T) {
		f := setUp(t)
		f.onDeploy(going)
		f.srv.SweepDatabases(ctx)
		waitUntil(t, func() bool { return f.tasks.count() == 1 })
		again(f)
		// Also after an API restart, when nothing in this process holds the old run.
		held := f.srv.databaseRuns.busy
		f.srv.databaseRuns.mu.Lock()
		f.srv.databaseRuns.busy = nil
		f.srv.databaseRuns.mu.Unlock()
		f.srv.SweepDatabases(ctx)
		runs, _ := f.mem.ListActiveRuns(ctx)
		f.srv.databaseRuns.mu.Lock()
		f.srv.databaseRuns.busy = held
		f.srv.databaseRuns.mu.Unlock()
		slices.SortFunc(runs, func(a, b store.DatabaseRun) int { return strings.Compare(a.State, b.State) }) // both have the same time
		if len(runs) != 2 || runs[0].State != store.RunQueued || runs[0].Wait != waitHostBusy || runs[1].State != store.RunRunning {
			t.Fatalf("active %+v", runs)
		}
		f.hub.CloseAll() // ends the wait for the run that never answers
	})
}

func TestDatabaseSettings(t *testing.T) {
	f := newBKFixture(t)
	no := false
	for key, value := range map[string]string{
		"PLAIN":     "postgres://app@127.0.0.1/shop",
		"PLAIN_REF": "postgres://app:${PLAIN}@127.0.0.1/shop",
		"LITERAL":   "postgres://app:$${PASSWORD}@127.0.0.1/shop",
		"OPEN":      "postgres://app:${PASSWORD}@127.0.0.1/${shop",
	} {
		putKey(t, f.world, f.tok, f.sc.project.ID.String(), "db", key, value, &no)
	}
	for name, c := range map[string]struct{ path, body, msg string }{
		"name":            {"/Shop", f.settings(""), msgDatabaseName},
		"suffix":          {"/shop-prev", f.settings(""), msgDatabaseName},
		"no secret":       {"/x", strings.Replace(f.settings(""), "db.URL", "db.NOPE", 1), fmt.Sprintf(msgDatabaseNoSecret, "db.NOPE")},
		"plain value":     {"/x", strings.Replace(f.settings(""), "db.URL", "db.PLAIN", 1), fmt.Sprintf(msgDatabasePlain, "db.PLAIN")},
		"plain ref":       {"/x", strings.Replace(f.settings(""), "db.URL", "db.PLAIN_REF", 1), fmt.Sprintf(msgDatabasePlain, "db.PLAIN_REF")},
		"literal ref":     {"/x", strings.Replace(f.settings(""), "db.URL", "db.LITERAL", 1), fmt.Sprintf(msgDatabasePlain, "db.LITERAL")},
		"broken ref":      {"/x", strings.Replace(f.settings(""), "db.URL", "db.OPEN", 1), fmt.Sprintf(msgDatabasePlain, "db.OPEN")},
		"plain read":      {"/x", f.settings(`,"read_url_ref":"db.PLAIN"`), fmt.Sprintf(msgDatabasePlain, "db.PLAIN")},
		"private set":     {"/x", strings.Replace(f.settings(""), "db.URL", "@web.URL", 1), msgDatabaseURLRef},
		"host":            {"/x", strings.Replace(f.settings(""), f.sc.host.ID.String(), uuid.NewString(), 1), msgDatabaseHost},
		"network":         {"/x", strings.Replace(f.settings(""), `"host","s`, `"bridge","s`, 1), msgDatabaseNetwork},
		"both networks":   {"/x", f.settings(`,"networks":["shared"]`), msgDatabaseNetworks},
		"system schema":   {"/x", strings.Replace(f.settings(""), `"public"`, `"pg_catalog"`, 1), msgDatabaseSchemas},
		"schedule at":     {"/x", f.settings(`,"schedule":{"every":"daily","at":"3:00"}`), msgDatabaseSchedule},
		"schedule day":    {"/x", f.settings(`,"schedule":{"every":"weekly","at":"03:00","day":"mon"}`), msgDatabaseSchedule},
		"schedule hourly": {"/x", f.settings(`,"schedule":{"every":"hourly","at":"03:00"}`), msgDatabaseSchedule},
		"keep":            {"/x", f.settings(`,"keep":{"hourly_days":0,"daily_days":31}`), msgDatabaseKeep},
	} {
		if status, env := f.call(f.tok, http.MethodPut, f.path(c.path), c.body); env.Code != "bad_request" || env.Msg != c.msg {
			t.Errorf("%s: %d %s", name, status, env.Msg)
		}
	}
	if _, env := f.call(f.viewer, http.MethodPut, f.path("/shop"), f.settings("")); env.Code != "forbidden" {
		t.Fatal(env)
	}

	status, env := f.call(f.tok, http.MethodPut, f.path("/shop"), f.settings(`,"schedule":{"every":"weekly","at":"03:05","day":"monday"}`))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	got := objectPayload(t, env)
	if s := got["schedule"].(map[string]any); s["at"] != "03:05" || s["day"] != "monday" || got["host_name"] != "pi4" || got["next_run_at"] == nil {
		t.Fatalf("%v", got)
	}
	first, _ := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "shop")

	// Keeping for less asks for a passkey; anything else does not.
	unchecked := f.token(f.owner.ID)
	shorter := f.settings(`,"keep":{"hourly_days":2,"daily_days":7}`)
	if _, env := f.call(unchecked, http.MethodPut, f.path("/shop"), shorter); env.Code != "step_up_required" {
		t.Fatal(env)
	}
	if status, env := f.call(unchecked, http.MethodPut, f.path("/shop"), f.settings(`,"keep":{"hourly_days":3,"daily_days":31}`)); status != http.StatusOK {
		t.Fatal(env)
	}
	if status, env := f.call(f.tok, http.MethodPut, f.path("/shop"), shorter); status != http.StatusOK {
		t.Fatal(env)
	}
	now, _ := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "shop")
	if now.Recipient != first.Recipient || now.ID != first.ID || now.KeepDailyDays != 7 {
		t.Fatal("a change of settings changed the key")
	}
	if key, err := f.srv.Secrets.Open(t.Context(), seal.DatabaseKeyAAD(now.ProjectID.String(), now.ID.String()), seal.Sealed{Nonce: now.Nonce, Ciphertext: now.Ciphertext, KeyVersion: seal.KeyVersion}); err != nil {
		t.Fatal(err)
	} else if id, err := age.ParseX25519Identity(string(key)); err != nil || id.Recipient().String() != now.Recipient {
		t.Fatal("the sealed key does not match")
	}

	setLimits(t, f.srv, map[string]string{limits.DatabaseManualRuns: "4"})
	for i := range 5 {
		status, env := f.call(f.mcp, http.MethodPost, f.path("/shop/backup"), "")
		if want := map[bool]int{true: http.StatusAccepted, false: http.StatusTooManyRequests}[i < 4]; status != want {
			t.Fatal(i, status, env)
		}
		if i == 0 {
			if status, _ := f.call(f.tok, http.MethodPost, f.path("/shop/backup"), ""); status != http.StatusConflict {
				t.Fatal("two waiting runs", status)
			}
		}
		if active, _ := f.mem.ListActiveRuns(context.Background()); len(active) > 0 {
			_ = f.mem.FinishRun(context.Background(), active[0].ID, store.RunFinish{Reason: "login"}, f.at)
		}
	}
	// Removing lets every copy go in time, so it asks for a passkey too.
	if status, env := f.call(unchecked, http.MethodDelete, f.path("/shop"), ""); status != http.StatusForbidden || env.Code != "step_up_required" {
		t.Fatal(status, env)
	}
	if row := latestAudit(t, f.world, f.sc.project.ID, audit.ActionDatabaseRemove); row.Decision != audit.DecisionDenied || row.ErrorCode == nil || *row.ErrorCode != "step_up_required" {
		t.Fatalf("%+v", row)
	}
	if status, _ := f.call(f.tok, http.MethodGet, f.path("/shop"), ""); status != http.StatusOK {
		t.Fatal("a refused removal removed the database")
	}
	if status, env := f.call(unchecked, http.MethodDelete, f.path("/none"), ""); status != http.StatusNotFound {
		t.Fatal(status, env)
	}
	status, env = f.call(f.tok, http.MethodDelete, f.path("/shop"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if status, _ := f.call(f.tok, http.MethodGet, f.path("/shop"), ""); status != http.StatusNotFound {
		t.Fatal(status)
	}
}

func TestDatabaseRequests(t *testing.T) {
	f := newBKFixture(t)
	create := func(more string) string {
		t.Helper()
		status, env := f.call(f.mcp, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/database-requests",
			`{"kind":"setup","name":"shop",`+strings.TrimPrefix(f.settings(more), "{"))
		mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
		out := objectPayload(t, env)
		id := out["request_id"].(string)
		if out["url"] != testConsoleOrigin+"/database/"+id {
			t.Fatal(out)
		}
		return id
	}
	path := func(id, action string) string { return "/v1/database-requests/" + id + action }
	id := create(`,"reason":"because"`)
	if status, env := f.call(f.mcp, http.MethodPost, path(id, "/approve"), ""); env.Code != "forbidden" {
		t.Fatal(status, env)
	}
	if status, _ := f.call(f.viewer, http.MethodGet, path(id, ""), ""); status != http.StatusNotFound {
		t.Fatal(status)
	}
	status, env := f.call(f.tok, http.MethodGet, path(id, "/page"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	page := objectPayload(t, env)
	if page["current"] != nil || page["needs_passkey"] != false || page["reason"] != "because" || page["host_name"] != "pi4" || page["current_host_name"] != "" || noteCode(page["missing"].([]any)[0]) != waitStorage {
		t.Fatalf("page %v", page)
	}
	status, env = f.call(f.tok, http.MethodPost, path(id, "/approve"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if objectPayload(t, env)["state"] != "approved" {
		t.Fatal(env)
	}
	if status, _ := f.call(f.tok, http.MethodPost, path(id, "/approve"), ""); status != http.StatusConflict {
		t.Fatal(status)
	}
	if _, err := f.mem.GetDatabase(context.Background(), f.sc.project.ID, "shop"); err != nil {
		t.Fatal(err)
	}

	// A request cannot shorten the time backups are kept without a passkey.
	id = create(`,"keep":{"hourly_days":1,"daily_days":1}`)
	unchecked := f.token(f.owner.ID)
	_, env = f.call(unchecked, http.MethodGet, path(id, "/page"), "")
	if page := objectPayload(t, env); page["needs_passkey"] != true || page["current"] == nil || page["current_host_name"] != "pi4" {
		t.Fatalf("page %v", page)
	}
	if _, env := f.call(unchecked, http.MethodPost, path(id, "/approve"), ""); env.Code != "step_up_required" {
		t.Fatal(env)
	}
	status, env = f.call(unchecked, http.MethodPost, path(id, "/decline"), "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	_, env = f.call(f.mcp, http.MethodGet, path(id, ""), "")
	if objectPayload(t, env)["state"] != "declined" {
		t.Fatal(env)
	}
}

func TestBackupProblems(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put("")
	ctx := context.Background()
	db, _ := f.mem.GetDatabase(ctx, f.sc.project.ID, "shop")
	open := func(kind string) bool {
		f.srv.sweepBackupProblems(ctx, f.at)
		return f.srv.problemOpen(ctx, kind, db.ID.String())
	}
	f.onDeploy(bkFailed("login"))
	f.sweep()
	if open(store.ProblemBackupStale) || open(store.ProblemBackupFailed) {
		t.Fatal("open after one failure")
	}
	f.later(2 * time.Hour)
	f.sweep()
	if open(store.ProblemBackupStale) || !open(store.ProblemBackupFailed) {
		t.Fatal("two failures are not reported")
	}
	f.later(2 * time.Hour)
	if !open(store.ProblemBackupStale) {
		t.Fatal("a database without a backup for four hours is not reported")
	}
	status, env := f.call(f.tok, http.MethodGet, "/v1/projects/"+f.sc.project.ID.String()+"/problems", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if text := fmt.Sprint(env.Payload); !strings.Contains(text, "?tab=databases") || !strings.Contains(text, runReasons["login"]) {
		t.Fatalf("problems %s", text)
	}
	f.onDeploy(nil)
	f.sweep()
	if open(store.ProblemBackupStale) || open(store.ProblemBackupFailed) {
		t.Fatal("still open after a good backup")
	}
	f.later(4 * time.Hour)
	if !open(store.ProblemBackupStale) {
		t.Fatal("not opened again")
	}
	f.put(`,"schedule":{"every":"off"}`)
	if open(store.ProblemBackupStale) {
		t.Fatal("open with the schedule off")
	}
}

func TestBackupNamesAreReserved(t *testing.T) {
	f := newBKFixture(t)
	status, env := f.call(f.tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/catalog", `{"kind":"image","name":"deploybot-backup-x","spec":{"kind":"service","image":"nginx"}}`)
	mustHTTP(t, status, env, http.StatusBadRequest, "bad_request", msgReservedBackup)
	status, env = f.call(f.tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/hosts/"+f.sc.host.ID.String()+"/services/deploybot-backup-x/remove", `{}`)
	mustHTTP(t, status, env, http.StatusNotFound, "not_found", "not found")
}

func TestOldBackups(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 30, 0, 0, time.UTC)
	long := now.Add(-365 * 24 * time.Hour)
	db := store.Database{DatabaseSettings: store.DatabaseSettings{KeepHourlyDays: 2, KeepDailyDays: 5, Test: store.TestOff}}
	good := func(age time.Duration, trigger string) store.DatabaseRun {
		at := now.Add(-age)
		return store.DatabaseRun{ID: uuid.New(), Kind: store.RunBackup, State: store.RunSucceeded, Trigger: trigger, CreatedAt: at, RunStart: store.RunStart{StartedAt: &at, LimitSec: 300}}
	}
	var hourly []store.DatabaseRun
	for h := range 24 * 10 {
		hourly = append(hourly, good(time.Duration(h)*time.Hour, store.RunBySchedule))
	}
	left := func(db store.Database, runs []store.DatabaseRun) int {
		return len(runs) - len(oldBackups(db, runs, nil, 14*24*time.Hour, now))
	}
	// 49 hourly copies (0 to 48 hours) and the last of each of 3 earlier days.
	if n := left(db, hourly); n != 52 {
		t.Errorf("hourly: %d left", n)
	}
	changed := now.Add(-29 * 24 * time.Hour)
	db.SourceChangedAt = &changed
	if n := left(db, hourly); n != len(hourly) {
		t.Errorf("after a change of the source: %d left", n)
	}
	db.SourceChangedAt = &long
	old := []store.DatabaseRun{good(100*24*time.Hour, store.RunBySchedule), good(101*24*time.Hour, store.RunByPerson), good(102*24*time.Hour, store.RunBySchedule), good(103*24*time.Hour, store.RunBySchedule)}
	if n := left(db, old); n != 3 {
		t.Errorf("the newest three: %d left", n)
	}
	db.Gone = true
	if n := left(db, old); n != 0 {
		t.Errorf("a removed database: %d left", n)
	}
	if n := left(db, []store.DatabaseRun{good(13*24*time.Hour, store.RunByPerson), good(15*24*time.Hour, store.RunByPerson)}); n != 1 {
		t.Errorf("made by hand: %d left", n)
	}
	failed := good(10*time.Minute, store.RunBySchedule)
	failed.State = store.RunFailed
	stale := good(time.Hour, store.RunBySchedule)
	stale.State = store.RunFailed
	if n := left(db, []store.DatabaseRun{failed, stale}); n != 1 {
		t.Errorf("failed: %d left", n)
	}
}

// A copy made by hand goes when the owner's setting says so.
func TestManualBackupsStayAsLongAsSet(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put(`,"keep":{"hourly_days":1,"daily_days":1}`)
	if status, env := f.call(f.tok, http.MethodPost, f.path("/shop/backup"), ""); status != http.StatusAccepted {
		t.Fatal(status, env)
	}
	f.sweep()
	days := func(n int) {
		for range 2 * n {
			f.later(12 * time.Hour)
			f.sweep()
		}
	}
	setLimits(t, f.srv, map[string]string{limits.DatabaseManualKeep: "6"})
	// The newest three of the schedule, two files each, and this copy.
	days(5)
	if n := f.storage.count(); n != 8 {
		t.Fatalf("%d files before its time", n)
	}
	days(2)
	if n := f.storage.count(); n != 6 {
		t.Fatalf("%d files after its time", n)
	}
}

func TestOldBackupsAreDeleted(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	f.put(`,"keep":{"hourly_days":1,"daily_days":1}`)
	f.sweep()
	for range 8 {
		f.later(12 * time.Hour)
		f.sweep()
	}
	if n := f.storage.count(); n != 6 {
		t.Fatalf("%d files, want 3 backups of 2", n)
	}
	if status, env := passkeyCheck(t, f.world, f.tok, f.phone); env.Code != "ok" {
		t.Fatal(status, env)
	}
	if status, env := f.call(f.tok, http.MethodDelete, f.path("/shop"), ""); env.Code != "ok" {
		t.Fatal(status, env)
	}
	f.later(3 * 24 * time.Hour)
	f.sweep()
	if n := f.storage.count(); n != 0 {
		t.Fatalf("%d files of a removed database", n)
	}
}

// Every reason and wait has a sentence.
func TestRunTexts(t *testing.T) {
	for _, code := range []string{waitStorage, waitHostOffline, waitHostBusy, waitMemory, waitCheck} {
		if runWaits[code] == "" {
			t.Error(code)
		}
	}
	// Every reason the program can print, from its own list.
	src, err := os.ReadFile("../../../backup/wire.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^\tReason\w+ +Reason = "(\w+)"`).FindAllSubmatch(src, -1)
	if len(found) < 15 {
		t.Fatalf("%d reasons found", len(found))
	}
	for _, m := range found {
		if runReasons[string(m[1])] == "" {
			t.Errorf("no text for %s", m[1])
		}
	}
}

// TestBackupImageIsReal: the digest is one that the image workflow printed.
func TestBackupImageIsReal(t *testing.T) {
	name, digest, _ := strings.Cut(backupImage, "@sha256:")
	if name != "ghcr.io/more-than-code/deploybot-backup" || len(digest) != 64 || strings.Trim(digest, "0") == "" {
		t.Fatalf("image %s", backupImage)
	}
}

// A plain URL that takes its password from a secret of the same set works like
// a secret one (DD otz4): an agent asks for it, the person approves it, and
// the password is filled in when the backup runs.
func TestDatabasePlainURLTemplate(t *testing.T) {
	f := newBKFixture(t)
	f.setStorage()
	no, project := false, f.sc.project.ID.String()
	putKey(t, f.world, f.tok, project, "db", "TEMPLATE", "postgres://app:${PASSWORD}@127.0.0.1:5432/shop", &no)
	putKey(t, f.world, f.tok, project, "db", "READ_TEMPLATE", "postgres://reader:${PASSWORD}@127.0.0.1:5432/shop", &no)

	settings := strings.Replace(f.settings(`,"read_url_ref":"db.READ_TEMPLATE"`), "db.URL", "db.TEMPLATE", 1)
	status, env := f.call(f.mcp, http.MethodPost, "/v1/projects/"+project+"/database-requests", `{"kind":"setup","name":"shop",`+strings.TrimPrefix(settings, "{"))
	mustHTTP(t, status, env, http.StatusCreated, "ok", "ok")
	id := objectPayload(t, env)["request_id"].(string)
	status, env = f.call(f.tok, http.MethodPost, "/v1/database-requests/"+id+"/approve", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")

	f.backUp()
	f.sweep()
	if run := f.runs()[0]; run["state"] != "succeeded" {
		t.Fatalf("run %v", run)
	}
	if got := bkEnv(f.tasks.raw(0)); got[backup.EnvDatabaseURL] != bkURL || got[backup.EnvPassword] != bkPassword {
		t.Fatal("the password is not filled in")
	}
	f.noValue("the log", f.logs.String())
}
