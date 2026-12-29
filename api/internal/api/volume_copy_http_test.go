package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"crypto/ed25519"
	"crypto/rand"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// Copies of a volume between two hosts (api-v1 v1.141, spec
// docs/spec-volume-copy.md). The program itself is tested in volumecopy.

// vcHost is a host whose agent keeps containers.
type vcHost struct {
	f     *vcFixture
	host  store.Host
	cred  string
	id    uuid.UUID
	conn  *websocket.Conn
	mu    sync.Mutex
	state map[string]string // of the project's containers, by entry
	did   []string
	// The copy's container: its task, and that nobody answered it yet.
	copy    map[string]any
	copies  int
	refuse  map[string]any // answers the next copy task
	edgeOff bool           // edge tasks stay unanswered
	stuck   bool           // containers do not stop
	keep    bool           // containers can't be removed
	config  string         // of the web proxy
	changed int64          // files that the program saw changing
}

// vcFixture is a project with the app web, which has the volume data, on the
// host pi4 with a public hostname, and a second host.
type vcFixture struct {
	*pkWorld
	t        *testing.T
	sc       scene
	owner    store.User
	admin    store.User
	viewer   store.User
	tok, mcp string
	phone    *passkeytest.Authenticator
	dns      *fakeTXT
	old, new *vcHost
	id       string // of the last request
}

func newVCFixture(t *testing.T) *vcFixture {
	t.Helper()
	pw := newPKWorld(t)
	w := pw.world
	f := &vcFixture{pkWorld: pw, t: t, owner: w.user("owner@ex.com", "Owner"), dns: &fakeTXT{}}
	f.admin, f.viewer = w.user("a@ex.com", "A"), w.user("v@ex.com", "V")
	f.sc = w.scene(f.owner, f.admin, f.viewer, w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	f.tok, f.mcp = w.token(f.owner.ID), tokenKind(t, w, f.owner.ID, store.KindDelegated)
	w.srv.Resolver = f.dns
	t.Cleanup(w.srv.databaseRuns.background.Wait)
	t.Cleanup(w.srv.waitEdges)
	w.hub = agentws.New(w.mem, w.srv.Audit, w.srv.logger(), func() time.Time { return pw.at })
	w.srv.Hub, w.ws = w.hub, httptest.NewServer(w.hub)
	t.Cleanup(w.ws.Close)
	t.Cleanup(w.hub.CloseAll)
	w.hub.SetLateHook(w.srv.LateResultHook)
	w.hub.SetEdgeHook(w.srv.EdgeHook)

	f.old = &vcHost{f: f, host: f.sc.host, cred: f.sc.credPlain, id: f.sc.credID, state: map[string]string{"web": "running"}}
	f.new = f.addHost("azure1")
	createImage(t, w, f.tok, f.sc.project.ID, "web", `{"kind":"service","image":"nginx","ports":[{"host":18788,"container":8788}],"volumes":[{"name":"data","target":"/data"}]}`)
	cast := edgeCast{w: w, sc: f.sc, owner: f.owner, tok: f.tok, dns: f.dns, org: "/v1/orgs/" + f.sc.project.OrgID.String()}
	cast.verifiedDomain(t, "example.com")
	cast.planAndConfirm(t, f.tok, "web", `[{"hostname":"app.example.com","port":8788}]`, "r1")
	f.old.connect(ownedWeb(18788))
	f.new.connect()
	f.old.edge(true)
	f.deployed(f.old, "web")
	f.phone = passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, f.tok, f.phone, "Phone")
	return f
}

func (f *vcFixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

// addHost enrolls a host that the project may deploy to.
func (f *vcFixture) addHost(name string) *vcHost {
	f.t.Helper()
	ctx := context.Background()
	_, join, _ := secret.NewToken()
	_, err := f.mem.CreateJoinToken(ctx, f.sc.project.OrgID, join, nil, &store.TokenGrant{ProjectID: f.sc.project.ID, Level: "deploy"}, f.owner.ID, f.at.Add(time.Hour), f.at)
	f.must(err)
	cred, hash, _ := secret.NewToken()
	id := uuid.New()
	host, err := f.mem.ConsumeJoinToken(ctx, join, store.EnrollInput{Name: name, OS: "linux", Arch: "amd64", AlwaysOn: true, AgentVersion: "0.1.0"}, id, hash, f.at)
	f.must(err)
	return &vcHost{f: f, host: host, cred: cred, id: id, state: map[string]string{}}
}

// deployed stores a good deploy of an entry, as its spec stands now.
func (f *vcFixture) deployed(h *vcHost, name string) {
	f.t.Helper()
	ctx := context.Background()
	entry, err := f.mem.GetCatalogEntry(ctx, f.sc.project.ID, name)
	f.must(err)
	var spec struct {
		Volumes []struct{ Name string }
	}
	f.must(json.Unmarshal(entry.ImageRaw, &spec))
	volumes := []string{}
	for _, v := range spec.Volumes {
		volumes = append(volumes, v.Name)
	}
	row, err := f.mem.BeginImageOp(ctx, entry.ID, h.host.ID, entry.SpecHash, f.owner.ID, "console", f.at, f.at.Add(time.Minute))
	f.must(err)
	f.must(f.mem.SetImageOpTask(ctx, row.ID, uuid.New(), "deploy", volumes))
	_, err = f.mem.FinishImageDeployWith(ctx, row.ID, store.DeployFinish{Outcome: "succeeded", At: f.at})
	f.must(err)
	h.set(func() {
		if h.state[name] == "" {
			h.state[name] = "running"
		}
	})
}

func (h *vcHost) connect(services ...any) {
	h.f.t.Helper()
	programs := edgePrograms(true)
	programs["docker"], programs["files"] = true, true
	h.conn = sendHello(h.f.t, h.f.world, h.host, h.cred, h.id, programs, services)
	known := make(chan bool)
	go h.serve(h.conn, known)
	<-known
}

// serve answers the tasks until the connection ends. known is closed when the
// server has accepted the host, or never will.
func (h *vcHost) serve(conn *websocket.Conn, known chan bool) {
	accepted := sync.OnceFunc(func() { close(known) })
	defer accepted()
	for {
		_, raw, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		var task map[string]any
		if json.Unmarshal(raw, &task) == nil && task["type"] == "hello_ok" {
			accepted()
		}
		if task["type"] != "task" {
			continue
		}
		reply := h.answer(task)
		if reply == nil {
			continue
		}
		out, _ := json.Marshal(reply)
		_ = conn.Write(context.Background(), websocket.MessageText, out)
	}
}

func (h *vcHost) answer(task map[string]any) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	kind, _ := task["kind"].(string)
	spec, _ := task["spec"].(map[string]any)
	if strings.HasPrefix(kind, "edge_") {
		if h.edgeOff {
			return nil
		}
		config, _ := json.Marshal(spec["config"])
		h.config = string(config)
		return edgeAgent(task)
	}
	name, _ := spec["entry"].(string)
	if strings.HasPrefix(name, store.VolumeCopyEntryPrefix) {
		switch kind {
		case "image_deploy":
			if refuse := h.refuse; refuse != nil {
				h.refuse = nil
				refuse["v"], refuse["task_id"] = 1, task["task_id"]
				return refuse
			}
			h.copy, h.copies = task, h.copies+1
			h.did = append(h.did, "copy")
			return nil // it runs until exit answers
		case "image_remove":
			if h.keep {
				return map[string]any{"v": 1, "type": "task_reject", "task_id": task["task_id"], "error_code": "busy"}
			}
			h.did, h.copy = append(h.did, "remove copy"), nil
		}
		return imageStatusReply(task)
	}
	state, there := h.state[name]
	if !there {
		return map[string]any{"v": 1, "type": "task_reject", "task_id": task["task_id"], "error_code": "not_found"}
	}
	switch kind {
	case "image_stop":
		h.did = append(h.did, "stop "+name)
		if !h.stuck {
			state = "exited"
		}
	case "image_start":
		h.did, state = append(h.did, "start "+name), "running"
	}
	h.state[name] = state
	reply := imageStatusReply(task)
	reply["payload"].(map[string]any)["status"].(map[string]any)["state"] = state
	return reply
}

func (h *vcHost) set(fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	fn()
}

// started counts the containers of copies this host has started.
func (h *vcHost) started() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.copies
}

func (h *vcHost) took() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := strings.Join(h.did, ", ")
	h.did = nil
	return out
}

func (h *vcHost) running() map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.copy
}

func (h *vcHost) proxy() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.config
}

func (h *vcHost) edge(on bool) {
	h.f.t.Helper()
	body := `{"enabled":false}`
	if on {
		body = `{"enabled":true}`
	}
	status, env := h.f.do(h.f.tok, http.MethodPut, "/v1/hosts/"+h.host.ID.String()+"/edge", body)
	mustHTTP(h.f.t, status, env, http.StatusOK, "ok", "ok")
	h.f.srv.waitEdges()
}

// exit ends the copy's container with the program's last line.
func (h *vcHost) exit(state volumecopy.State, reason volumecopy.Reason) {
	h.f.t.Helper()
	counts := vcCounts
	counts.Changed = h.changed
	line, _ := json.Marshal(volumecopy.Report{State: state, Reason: reason, Counts: counts})
	code := 0
	if state == volumecopy.StateFailed {
		code = 1
	}
	h.exitWith(code, "step x", "result "+string(line))
}

func (h *vcHost) exitWith(code int, lines ...string) {
	h.f.t.Helper()
	task := h.running()
	if task == nil {
		h.f.t.Fatal("no container of a copy")
	}
	writeFrame(h.f.t, h.conn, bkReply(task, code, lines...))
}

var vcCounts = volumecopy.Counts{Items: 12, Files: 9, Bytes: 5000}

// vcSide is the program in one of the two containers.
type vcSide struct {
	f     *vcFixture
	token string
	key   string
	env   map[string]any
}

func vcKey() string {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key, _ := ssh.NewPublicKey(pub)
	return publicKeyText(key)
}

func (h *vcHost) side() *vcSide {
	h.f.t.Helper()
	h.f.until("a container on "+h.host.Name, func() bool { return h.running() != nil })
	env := bkEnv(h.running())
	return &vcSide{f: h.f, token: env[volumecopy.EnvAPIToken].(string), key: vcKey(), env: env}
}

// report sends one report. do is "" for a refused one.
func (s *vcSide) report(rep volumecopy.Report) (status int, a volumecopy.Answer) {
	s.f.t.Helper()
	body, _ := json.Marshal(rep)
	req, _ := http.NewRequest(http.MethodPost, s.f.http.URL+copyJobURL, strings.NewReader(string(body)))
	req.Header.Set(volumecopy.TokenHeader, s.token)
	res, err := s.f.client.Do(req)
	s.f.must(err)
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		s.f.must(json.NewDecoder(res.Body).Decode(&a))
	}
	return res.StatusCode, a
}

func (s *vcSide) say(state volumecopy.State) volumecopy.Answer {
	s.f.t.Helper()
	status, a := s.report(volumecopy.Report{State: state, Key: s.key, Counts: vcCounts})
	if status != http.StatusOK {
		s.f.t.Fatalf("%s: %d", state, status)
	}
	return a
}

// told reports state until the answer is do.
func (s *vcSide) told(state volumecopy.State, do volumecopy.Do) (a volumecopy.Answer) {
	s.f.t.Helper()
	s.f.until(string(do), func() bool { a = s.say(state); return a.Do == do })
	return a
}

// until sweeps and waits for cond.
func (f *vcFixture) until(what string, cond func() bool) {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(3 * time.Millisecond) {
		f.srv.SweepDatabases(context.Background())
		if cond() {
			return
		}
	}
	c := f.copied()
	f.t.Fatalf("never: %s; copy %+v", what, c)
}

// later moves the clock and keeps both hosts online.
func (f *vcFixture) later(d time.Duration) {
	f.t.Helper()
	f.advance(d)
	for _, h := range []*vcHost{f.old, f.new} {
		writeFrame(f.t, h.conn, map[string]any{"v": 1, "type": "ping"})
		waitUntil(f.t, func() bool { return f.hub.Status(h.host, f.at) == "online" })
	}
}

func (f *vcFixture) body(mode, more string) string {
	return `{"entry":"web","volume":"data","from_host_id":"` + f.old.host.ID.String() + `","to_host_id":"` + f.new.host.ID.String() + `","mode":"` + mode + `"` + more + `}`
}

func (f *vcFixture) ask(tok, body string) (int, envelope) {
	f.t.Helper()
	return f.do(tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/volume-copy-requests", body)
}

func (f *vcFixture) asked(mode, more string) {
	f.t.Helper()
	status, env := f.ask(f.mcp, f.body(mode, more))
	mustHTTP(f.t, status, env, http.StatusCreated, "ok", "ok")
	out := objectPayload(f.t, env)
	f.id = out["request_id"].(string)
	if out["url"] != testConsoleOrigin+"/copy-volume/"+f.id {
		f.t.Fatal(out)
	}
}

func (f *vcFixture) request(tok, method, action, body string) (int, envelope) {
	f.t.Helper()
	return f.do(tok, method, "/v1/volume-copy-requests/"+f.id+action, body)
}

func (f *vcFixture) page() map[string]any {
	f.t.Helper()
	status, env := f.request(f.tok, http.MethodGet, "/page", "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	return objectPayload(f.t, env)
}

func (f *vcFixture) approve(stops string) (int, envelope) {
	f.t.Helper()
	return f.request(f.tok, http.MethodPost, "/approve", `{"stops":[`+stops+`]}`)
}

// start asks for a copy and approves it.
func (f *vcFixture) start(mode string) {
	f.t.Helper()
	stops := ""
	if mode == store.VolumeCopyFinal {
		stops = `"web"`
	}
	f.asked(mode, "")
	status, env := f.approve(stops)
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
}

func (f *vcFixture) copied() store.VolumeCopy {
	f.t.Helper()
	c, err := f.mem.GetVolumeCopy(context.Background(), volumeCopyID(secret.Hash(f.id)))
	f.must(err)
	return c
}

// failed waits for the end of the copy and its reason.
func (f *vcFixture) failed(reason string) {
	f.t.Helper()
	f.until("failed for "+reason, func() bool { return f.copied().State == store.RunFailed })
	status, env := f.request(f.mcp, http.MethodGet, "", "")
	mustHTTP(f.t, status, env, http.StatusOK, "ok", "ok")
	if got := objectPayload(f.t, env)["copy"].(map[string]any); got["state"] != "failed" || noteCode(got["reason"]) != reason {
		f.t.Fatalf("%v, want %s", got, reason)
	}
}

// closed waits until nothing of the copy is left.
func (f *vcFixture) closed() store.VolumeCopy {
	f.t.Helper()
	f.until("closed", func() bool { return !f.copied().Open })
	if strings.Contains(f.old.proxy()+f.new.proxy(), volumecopy.PathPrefix) {
		f.t.Error("the route is still there")
	}
	return f.copied()
}

// filled brings a copy to where the new side writes.
func (f *vcFixture) filled() (o, n *vcSide) {
	f.t.Helper()
	o, n = f.old.side(), f.new.side()
	o.told(volumecopy.StateStarted, volumecopy.DoWait)
	n.told(volumecopy.StateStarted, volumecopy.DoConnect)
	o.told(volumecopy.StateStarted, volumecopy.DoConnect)
	o.say(volumecopy.StateChecked)
	n.told(volumecopy.StateChecked, volumecopy.DoCopy)
	o.told(volumecopy.StateChecked, volumecopy.DoCopy)
	return o, n
}

func TestVolumeCopyFinal(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o, n := f.old.side(), f.new.side()
	c := f.copied()
	if c.State != store.RunRunning || c.Listens != volumecopy.SideOld || c.Hostname != "app.example.com" {
		t.Fatalf("%+v", c)
	}

	// What the containers get.
	for _, v := range []struct {
		h        *vcHost
		env      map[string]any
		readOnly bool
	}{{f.old, o.env, true}, {f.new, n.env, false}} {
		task := v.h.running()["spec"].(map[string]any)
		spec := task["spec"].(map[string]any)
		raw, _ := json.Marshal(spec)
		if spec["memory_mb"] != float64(165) || v.env["GOMEMLIMIT"] != "138412032" || !strings.Contains(string(raw), `"read_only":`+map[bool]string{true: "true", false: "false"}[v.readOnly]) {
			t.Fatalf("%s", raw)
		}
		listens := v.h == f.old
		if strings.Contains(string(raw), "21900") != listens || (v.env[volumecopy.EnvPath] != nil) != listens {
			t.Fatalf("ports %s", raw)
		}
		hidden, _ := json.Marshal(task["secret_keys"])
		if !strings.Contains(string(hidden), volumecopy.EnvAPIToken) || listens && !strings.Contains(string(hidden), volumecopy.EnvPath) {
			t.Fatalf("not secret: %s", hidden)
		}
	}
	if o.token == n.token {
		t.Fatal("one token for both")
	}

	// The keys, one certificate for this copy, and the address once the web
	// proxy has it.
	if a := o.say(volumecopy.StateStarted); a.Do != volumecopy.DoWait {
		t.Fatal(a)
	}
	a := n.told(volumecopy.StateStarted, volumecopy.DoConnect)
	b := o.say(volumecopy.StateStarted)
	if a.PeerKey != o.key || a.URL != "https://app.example.com"+c.Path || a.SigningKey != "" || b.SigningKey == "" || b.Certificate != "" || b.URL != "" {
		t.Fatalf("%+v %+v", a, b)
	}
	if !strings.Contains(f.old.proxy(), c.Path) {
		t.Fatal("not in the web proxy")
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(a.Certificate))
	f.must(err)
	cert := key.(*ssh.Certificate)
	if !slices.Equal(cert.ValidPrincipals, []string{c.ID.String()}) || cert.KeyId != c.ID.String() || publicKeyText(cert.Key) != n.key || publicKeyText(cert.SignatureKey) != b.SigningKey ||
		len(cert.Extensions) != 0 || cert.ValidBefore-cert.ValidAfter > 3600+300 {
		t.Fatalf("%+v", cert)
	}

	// Nothing stops before both are fit.
	o.say(volumecopy.StateChecked)
	if a := n.say(volumecopy.StateStarted); a.Certificate == "" || f.old.took() != "copy" {
		t.Fatal("early", a)
	}
	if a := n.say(volumecopy.StateChecked); a.Do != volumecopy.DoWait {
		t.Fatal(a)
	}
	n.told(volumecopy.StateChecked, volumecopy.DoCopy)
	if did := f.old.took(); did != "stop web" {
		t.Fatal(did)
	}
	// Held on both hosts.
	for _, h := range []*vcHost{f.old, f.new} {
		status, env := f.do(f.tok, http.MethodPost, "/v1/projects/"+f.sc.project.ID.String()+"/catalog/web/deploy", `{"host_id":"`+h.host.ID.String()+`","idempotency_key":"k-`+h.host.Name+`"}`)
		if status != http.StatusConflict || !strings.Contains(env.Msg, "volume data") {
			t.Fatal(status, env)
		}
	}
	o.told(volumecopy.StateChecked, volumecopy.DoCopy)
	n.say(volumecopy.StateCopying)
	n.say(volumecopy.StateCopied)
	if f.copied().State != store.RunRunning {
		t.Fatal("ended with one side")
	}
	if a := o.say(volumecopy.StateCopied); a.Do != volumecopy.DoStop {
		t.Fatal(a)
	}
	if c := f.copied(); c.State != store.RunSucceeded || c.Target != store.VolumeFilling {
		t.Fatalf("%+v", c)
	}
	if a := n.say(volumecopy.StateCopied); a.Do != volumecopy.DoFinish {
		t.Fatal(a)
	}
	n.say(volumecopy.StateDone)
	o.say(volumecopy.StateDone)
	f.old.exit(volumecopy.StateDone, "")
	f.new.exit(volumecopy.StateDone, "")
	c = f.closed()
	if c.State != store.RunSucceeded || c.Target != store.VolumeClean || c.Held[0].State != store.HeldLeft || f.old.took() != "remove copy" || f.new.started() != 1 {
		t.Fatalf("%+v", c)
	}
	// The tokens are worth nothing now.
	if status, _ := o.report(volumecopy.Report{State: volumecopy.StateDone, Key: o.key}); status != http.StatusNotFound {
		t.Fatal(status)
	}
	status, env := f.request(f.mcp, http.MethodGet, "", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	got := objectPayload(t, env)["copy"].(map[string]any)
	if got["state"] != "succeeded" || got["new_volume"] != "ready" || got["tidying"] != false || got["written"].(map[string]any)["bytes"] != float64(5000) {
		t.Fatal(got)
	}
	// No answer or audit row has a key, a token or the address.
	audits, _ := json.Marshal(auditRows(t, f.world, f.sc.project.ID))
	raw, _ := json.Marshal(env)
	page, _ := json.Marshal(f.page())
	for _, s := range []string{o.token, n.token, o.key, c.Path, c.Certificate, c.SigningKey} {
		if strings.Contains(string(audits)+string(raw)+string(page), s) {
			t.Fatalf("shown: %s", s)
		}
	}
	for _, action := range []string{"volume.copy_requested", "volume.copy", "volume.copied"} {
		if !strings.Contains(string(audits), `"`+action+`"`) {
			t.Errorf("no %s in %s", action, audits)
		}
	}
}

func TestVolumeCopyRehearsal(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyRehearsal)
	o, n := f.filled()
	// The old volume is not held, the new one is.
	if msg := f.holds("web", f.old); msg != "" {
		t.Fatal(msg)
	}
	if msg := f.holds("web", f.new); !strings.Contains(msg, "being copied into") {
		t.Fatal(msg)
	}
	n.say(volumecopy.StateCopied)
	counts := vcCounts
	counts.Changed, f.old.changed = 3, 3 // the app went on
	if _, a := o.report(volumecopy.Report{State: volumecopy.StateCopied, Key: o.key, Counts: counts}); a.Do != volumecopy.DoStop {
		t.Fatal(a)
	}
	if a := n.say(volumecopy.StateCopied); a.Do != volumecopy.DoEmpty || f.copied().State != store.RunSucceeded {
		t.Fatalf("%+v %+v", a, f.copied())
	}
	// Until the new volume is empty again, nothing may start on it.
	if msg := f.holds("web", f.new); !strings.Contains(msg, "still has to be emptied") {
		t.Fatal(msg)
	}
	f.old.exit(volumecopy.StateDone, "")
	f.new.exit(volumecopy.StateDone, "")
	if c := f.closed(); c.Target != store.VolumeClean || len(c.Held) != 0 || f.holds("web", f.new) != "" {
		t.Fatalf("%+v", c)
	}
	if did := f.old.took(); did != "copy, remove copy" {
		t.Fatal(did) // the app never stopped
	}
	// The next page has its time.
	f.asked(store.VolumeCopyFinal, "")
	if last, _ := f.page()["rehearsal"].(map[string]any); last == nil || last["counts"].(map[string]any)["changed"] != float64(3) {
		t.Fatal(last)
	}
}

// holds is the message with which a deploy of entry on h would be refused.
func (f *vcFixture) holds(entry string, h *vcHost) string {
	f.t.Helper()
	e, err := f.mem.GetCatalogEntry(context.Background(), f.sc.project.ID, entry)
	f.must(err)
	msg, err := f.srv.copyHolds(context.Background(), e, h.host.ID)
	f.must(err)
	return msg
}

// A copy that ends in its checks stopped nothing, whatever the reason.
func TestVolumeCopyChecksFail(t *testing.T) {
	for _, reason := range []volumecopy.Reason{volumecopy.ReasonConnect, volumecopy.ReasonNotEmpty, volumecopy.ReasonSpace, volumecopy.ReasonMarker, volumecopy.ReasonPostgres} {
		t.Run(string(reason), func(t *testing.T) {
			f := newVCFixture(t)
			f.start(store.VolumeCopyFinal)
			o, n := f.old.side(), f.new.side()
			o.say(volumecopy.StateStarted)
			n.told(volumecopy.StateStarted, volumecopy.DoConnect)
			status, a := n.report(volumecopy.Report{State: volumecopy.StateFailed, Key: n.key, Reason: reason})
			if status != http.StatusOK || a.Do != volumecopy.DoStop {
				t.Fatal(status, a)
			}
			f.failed(string(reason))
			f.old.exit(volumecopy.StateFailed, volumecopy.ReasonPeer)
			f.new.exit(volumecopy.StateFailed, reason)
			if c := f.closed(); c.Target != store.VolumeUntouched || f.new.started() != 1 {
				t.Fatalf("%+v", c)
			}
			if did := f.old.took(); did != "copy, remove copy" {
				t.Fatal(did)
			}
		})
	}
}

// After the stop a failure starts the app again and empties the new volume.
func TestVolumeCopyFailsAfterStop(t *testing.T) {
	for name, end := range map[string]struct {
		do     func(f *vcFixture, o, n *vcSide)
		reason string
		again  bool // the new volume needs a container of its own to be emptied
	}{
		"new side fails": {func(f *vcFixture, o, n *vcSide) {
			if _, a := n.report(volumecopy.Report{State: volumecopy.StateFailed, Key: n.key, Reason: volumecopy.ReasonDiffers}); a.Do != volumecopy.DoEmpty {
				t.Fatal(a)
			}
			f.new.exit(volumecopy.StateFailed, volumecopy.ReasonDiffers)
			f.old.exit(volumecopy.StateFailed, volumecopy.ReasonPeer)
		}, "differs", true},
		"old volume changed": {func(f *vcFixture, o, n *vcSide) {
			n.say(volumecopy.StateCopied)
			counts := vcCounts
			counts.Changed = 1
			o.report(volumecopy.Report{State: volumecopy.StateCopied, Key: o.key, Counts: counts})
			if a := n.say(volumecopy.StateCopied); a.Do != volumecopy.DoEmpty {
				t.Fatal(a)
			}
			f.new.exit(volumecopy.StateDone, "")
			f.old.exit(volumecopy.StateDone, "")
		}, "changed", false},
		"no result line": {func(f *vcFixture, _, _ *vcSide) {
			f.new.exitWith(0, "step copy") // a good exit code is not enough
			f.failed("crashed")
			f.old.exit(volumecopy.StateFailed, volumecopy.ReasonLost)
		}, "crashed", true},
		"out of memory": {func(f *vcFixture, _, _ *vcSide) {
			f.new.exitWith(137)
			f.failed("out_of_memory")
			f.old.exit(volumecopy.StateFailed, volumecopy.ReasonLost)
		}, "out_of_memory", true},
		"old side ended without being told": {func(f *vcFixture, _, _ *vcSide) {
			f.old.exit(volumecopy.StateDone, "")
			f.failed("crashed")
			f.new.exit(volumecopy.StateFailed, volumecopy.ReasonLost)
		}, "crashed", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newVCFixture(t)
			f.start(store.VolumeCopyFinal)
			o, n := f.filled()
			end.do(f, o, n)
			f.failed(end.reason)
			if end.again {
				f.until("cleanup", func() bool { return f.new.started() == 2 && f.new.running() != nil })
				// The first container is confirmed gone, and the app runs.
				if did := f.new.took(); did != "copy, remove copy, copy" {
					t.Fatal(did)
				}
				if f.holds("web", f.new) == "" {
					t.Fatal("not held")
				}
				m := f.new.side()
				if m.token == n.token || m.env[volumecopy.EnvID] != n.env[volumecopy.EnvID] {
					t.Fatal("another copy's container")
				}
				if a := m.say(volumecopy.StateStarted); a.Do != volumecopy.DoEmpty || a.Certificate != "" {
					t.Fatalf("%+v", a)
				}
				f.new.exit(volumecopy.StateDone, "")
			}
			c := f.closed()
			if c.State != store.RunFailed || c.Target != store.VolumeClean || c.Held[0].State != store.HeldStarted || f.old.state["web"] != "running" {
				t.Fatalf("%+v", c)
			}
			for _, h := range []*vcHost{f.old, f.new} {
				if msg := f.holds("web", h); msg != "" {
					t.Fatal(msg)
				}
			}
		})
	}
}

// What was stored as failed stays failed, and nothing of a success is said.
func TestVolumeCopyLateSuccess(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o, n := f.filled()
	f.later(2 * time.Hour)
	f.failed("timeout")
	o.say(volumecopy.StateCopied)
	if a := n.say(volumecopy.StateCopied); a.Do != volumecopy.DoEmpty {
		t.Fatal(a)
	}
	f.old.exit(volumecopy.StateDone, "")
	f.new.exit(volumecopy.StateDone, "")
	if c := f.closed(); c.State != store.RunFailed || c.Reason != "timeout" || c.Target != store.VolumeClean || c.Held[0].State != store.HeldStarted {
		t.Fatalf("%+v", c)
	}
}

func TestVolumeCopySecondKey(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o := f.old.side()
	first := o.key
	o.say(volumecopy.StateStarted)
	o.say(volumecopy.StateStarted) // the same one again is fine
	o.key = vcKey()
	if a := o.say(volumecopy.StateStarted); a.Do != volumecopy.DoStop {
		t.Fatal(a)
	}
	f.failed("key_changed")
	if c := f.copied(); c.Old.Key != first || c.Certificate != "" || strings.Contains(f.old.took(), "stop") {
		t.Fatalf("%+v", c)
	}
}

func TestVolumeCopyJobRefuses(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o := f.old.side()
	good := volumecopy.Report{State: volumecopy.StateStarted, Key: o.key}
	for name, tc := range map[string]struct {
		change func(*vcSide, *volumecopy.Report)
		want   int
	}{
		"no token":      {func(s *vcSide, _ *volumecopy.Report) { s.token = "" }, http.StatusBadRequest},
		"unknown token": {func(s *vcSide, _ *volumecopy.Report) { s.token = "x" }, http.StatusNotFound},
		"no key":        {func(_ *vcSide, r *volumecopy.Report) { r.Key = "" }, http.StatusBadRequest},
		"key with more": {func(_ *vcSide, r *volumecopy.Report) { r.Key += " someone" }, http.StatusBadRequest},
		"state":         {func(_ *vcSide, r *volumecopy.Report) { r.State = "ready" }, http.StatusBadRequest},
		"reason":        {func(_ *vcSide, r *volumecopy.Report) { r.State, r.Reason = "failed", "it broke" }, http.StatusBadRequest},
		"count":         {func(_ *vcSide, r *volumecopy.Report) { r.Counts.Bytes = -1 }, http.StatusBadRequest},
	} {
		side, rep := *o, good
		tc.change(&side, &rep)
		if status, a := side.report(rep); status != tc.want || a.Do != "" {
			t.Errorf("%s: %d %+v", name, status, a)
		}
	}
	if c := f.copied(); !c.Active() || c.Old.Key != "" {
		t.Fatalf("%+v", c)
	}
}

// The old host has no web proxy, so the new one listens and the old side gets
// the certificate.
func TestVolumeCopyNewListens(t *testing.T) {
	f := newVCFixture(t)
	createImage(t, f.world, f.tok, f.sc.project.ID, "site", `{"kind":"service","image":"nginx","ports":[{"host":18900,"container":80}]}`)
	f.deployed(f.new, "site")
	f.new.connect(map[string]any{"name": "deploybot-proj-site", "kind": "container", "ports": []int{18900}, "container_name": "deploybot-proj-site",
		"owner": map[string]any{"kind": "image", "project": "proj", "entry": "site"}})
	cast := edgeCast{w: f.world, sc: f.sc, owner: f.owner, tok: f.tok, dns: f.dns, org: "/v1/orgs/" + f.sc.project.OrgID.String()}
	cast.planAndConfirm(t, f.tok, "site", `[{"hostname":"new.example.com","port":80}]`, "r2")
	f.new.edge(true)
	f.old.edge(false)
	f.until("proxy off", func() bool {
		e, _ := f.mem.GetHostEdge(context.Background(), f.old.host.ID)
		return e.Status == store.EdgeOff
	})

	f.start(store.VolumeCopyRehearsal)
	o, n := f.old.side(), f.new.side()
	n.say(volumecopy.StateStarted)
	a := o.told(volumecopy.StateStarted, volumecopy.DoConnect)
	b := n.say(volumecopy.StateStarted)
	if c := f.copied(); c.Listens != volumecopy.SideNew || a.PeerKey != n.key || a.Certificate == "" || !strings.HasPrefix(a.URL, "https://new.example.com/") || b.SigningKey == "" || b.Certificate != "" {
		t.Fatalf("%+v %+v %+v", c, a, b)
	}
}

// The route goes first, and its host has to confirm that. Until then the
// listening container and its port stay.
func TestVolumeCopyEndOrder(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o, n := f.filled()
	c := f.copied()
	f.old.set(func() { f.old.edgeOff = true })
	n.say(volumecopy.StateCopied)
	o.say(volumecopy.StateCopied)
	n.say(volumecopy.StateDone)
	f.old.exit(volumecopy.StateDone, "")
	f.new.exit(volumecopy.StateDone, "")
	f.until("new container gone", func() bool { return f.copied().New.Run == store.VolumeRunGone })
	if c = f.copied(); c.Route != store.VolumeRouteOff || c.Old.Run != store.VolumeRunEnded || !c.Open || strings.Contains(f.old.took(), "remove copy") {
		t.Fatalf("%+v", c)
	}
	if port, err := f.srv.copyPort(context.Background(), f.old.host.ID); err != nil || port == c.Port {
		t.Fatal(port, err)
	}
	f.old.set(func() { f.old.edgeOff = false })
	f.old.connect(ownedWeb(18788)) // the host is back
	f.closed()
}

// A container that can't be removed keeps the new volume from being cleaned by
// a second one.
func TestVolumeCopyOneContainer(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyRehearsal)
	f.filled()
	f.new.set(func() { f.new.keep = true })
	f.new.exitWith(137)
	f.failed("out_of_memory")
	f.old.exit(volumecopy.StateFailed, volumecopy.ReasonLost)
	for range 20 {
		f.srv.SweepDatabases(context.Background())
		f.srv.databaseRuns.background.Wait()
	}
	if c := f.copied(); f.new.started() != 1 || c.New.Run != store.VolumeRunEnded || !c.Open {
		t.Fatalf("%+v", c)
	}
	f.new.set(func() { f.new.keep = false })
	f.until("cleanup", func() bool { return f.new.started() == 2 })
}

// A copy waits until a host has the memory that the limit on items asks for.
func TestVolumeCopyWaitsForMemory(t *testing.T) {
	f := newVCFixture(t)
	free := memSample(165*mib+backupMemoryLeft, 1024*mib)
	if _, err := f.mem.InsertBatch(t.Context(), f.new.host.ID, uuid.New(), free(f.at), f.at); err != nil {
		t.Fatal(err)
	}
	setLimits(t, f.srv, map[string]string{limits.CopyItems: "2100000"})
	f.start(store.VolumeCopyFinal)
	f.srv.SweepDatabases(t.Context())
	f.srv.databaseRuns.background.Wait()
	if c := f.copied(); c.State != store.RunQueued || c.Wait != waitMemory {
		t.Fatalf("%+v", c)
	}
	setLimits(t, f.srv, map[string]string{limits.CopyItems: "2000000"})
	f.until("start", func() bool { return f.copied().State == store.RunRunning })
}

// An approved copy that can't start, or whose approval no longer fits, ends
// with nothing stopped.
func TestVolumeCopyNeverStarts(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(f *vcFixture)
		reason string
	}{
		"waits too long": {func(f *vcFixture) {
			f.advance(runWaitLimit / 2)
			f.srv.SweepDatabases(ctx)
			if c := f.copied(); c.State != store.RunQueued || c.Wait != waitHostOffline {
				f.t.Fatalf("%+v", c)
			}
			f.advance(runWaitLimit)
		}, reasonRunWaited},
		"no longer an admin": {func(f *vcFixture) {
			_, err := f.mem.UpdateVolumeCopy(ctx, f.copied().ID, func(c *store.VolumeCopy) error { c.RequestedBy = &f.viewer.ID; return nil })
			f.must(err)
		}, reasonCopyRole},
		"image not allowed": {func(f *vcFixture) {
			host, err := f.mem.GetHost(ctx, f.new.host.ID)
			f.must(err)
			p := *host.Programs
			p.Images = false
			setPrograms(f.t, f.world, host.ID, &p)
		}, reasonRunHostSetup},
		"another app uses the volume": {func(f *vcFixture) {
			createImage(f.t, f.world, f.tok, f.sc.project.ID, "worker", `{"kind":"service","image":"nginx","volumes":[{"name":"data","target":"/data"}]}`)
			f.deployed(f.old, "worker")
		}, reasonCopyServices},
		"an app runs on the new host": {func(f *vcFixture) { f.deployed(f.new, "web") }, reasonCopyInUse},
		"a restore holds an app on the new host": {func(f *vcFixture) {
			f.deployed(f.new, "web")
			f.new.set(func() { f.new.state["web"] = "exited" })
			f.heldByRestore("web", f.new)
		}, reasonCopyHeld},
		"a host refuses the container": {func(f *vcFixture) {
			f.new.set(func() { f.new.refuse = map[string]any{"type": "task_reject", "error_code": "forbidden"} })
		}, reasonRunHostRefused},
		"a container never starts": {func(f *vcFixture) {
			f.new.set(func() {
				f.new.refuse = map[string]any{"type": "task_result", "state": "failed", "error_code": "error", "payload": map[string]any{"outcome": "failed", "stage": "create"}}
			})
		}, reasonRunNotStarted},
	} {
		t.Run(name, func(t *testing.T) {
			f := newVCFixture(t)
			f.start(store.VolumeCopyFinal)
			tc.change(f)
			f.failed(tc.reason)
			if did := f.old.took(); strings.Contains(did, "stop") || f.old.state["web"] != "running" {
				t.Fatal(did)
			}
		})
	}
}

// The API ends while the containers run: what they say later is taken from the
// row by the next process.
func TestVolumeCopyAfterRestart(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o, n := f.filled()
	n.say(volumecopy.StateCopied)
	o.say(volumecopy.StateCopied)
	// Both connections end, and with them the waits for the results.
	oldTask, newTask := f.old.running(), f.new.running()
	f.hub.CloseAll()
	f.srv.databaseRuns.background.Wait()
	f.old.connect(ownedWeb(18788))
	f.new.connect()
	line, _ := json.Marshal(volumecopy.Report{State: volumecopy.StateDone, Counts: vcCounts})
	writeFrame(t, f.new.conn, bkReply(newTask, 0, "result "+string(line)))
	writeFrame(t, f.old.conn, bkReply(oldTask, 0, "result "+string(line)))
	if c := f.closed(); c.State != store.RunSucceeded || c.Target != store.VolumeClean {
		t.Fatalf("%+v", c)
	}
}

// A container that goes silent ends the copy, and a stopped app starts again
// when its host is back.
func TestVolumeCopySilence(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	f.filled()
	_ = f.old.conn.Close(websocket.StatusNormalClosure, "")
	f.advance(copySilence + time.Second)
	f.failed(reasonRunNoResult)
	f.new.exit(volumecopy.StateFailed, volumecopy.ReasonLost)
	for range 5 {
		f.srv.SweepDatabases(context.Background())
		f.srv.databaseRuns.background.Wait()
	}
	if c := f.copied(); c.Held[0].State != store.HeldStopped || !c.Open {
		t.Fatalf("%+v", c)
	}
	f.old.connect(ownedWeb(18788))
	f.until("started again", func() bool { return f.copied().Held[0].State == store.HeldStarted })
}

func TestVolumeCopyAppDoesNotStop(t *testing.T) {
	f := newVCFixture(t)
	f.old.set(func() { f.old.stuck = true })
	f.start(store.VolumeCopyFinal)
	o, n := f.old.side(), f.new.side()
	o.say(volumecopy.StateStarted)
	n.told(volumecopy.StateStarted, volumecopy.DoConnect)
	o.say(volumecopy.StateChecked)
	n.say(volumecopy.StateChecked)
	f.failed(reasonRunServiceStop)
	if c := f.copied(); c.Target != store.VolumeUntouched {
		t.Fatalf("written: %+v", c)
	}
	f.until("started again", func() bool { return f.copied().Held[0].State == store.HeldStarted })
}

func TestVolumeCopyRequests(t *testing.T) {
	f := newVCFixture(t)
	for name, tc := range map[string]struct{ body, msg string }{
		"mode":      {f.body("move", ""), msgCopyMode},
		"entry":     {strings.Replace(f.body("final", ""), `"web"`, `"api"`, 1), "no entry api"},
		"volume":    {strings.Replace(f.body("final", ""), `"data"`, `"files"`, 1), msgCopyVolume},
		"to volume": {f.body("final", `,"to_volume":"../x"`), msgCopyToVolume},
		"same host": {strings.Replace(f.body("final", ""), f.new.host.ID.String(), f.old.host.ID.String(), 1), msgCopyHosts},
		"no host":   {strings.Replace(f.body("final", ""), f.new.host.ID.String(), uuid.NewString(), 1), msgCopyHosts},
	} {
		status, env := f.ask(f.mcp, tc.body)
		if status != http.StatusBadRequest || !strings.Contains(env.Msg, tc.msg) {
			t.Errorf("%s: %d %q", name, status, env.Msg)
		}
	}
	// Only an owner or admin asks, and only the person who asked opens it.
	if status, _ := f.ask(f.token(f.viewer.ID), f.body("final", "")); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Error(status)
	}
	f.asked(store.VolumeCopyFinal, `,"reason":"moving"`)
	if status, _ := f.request(f.token(f.admin.ID), http.MethodGet, "", ""); status != http.StatusNotFound {
		t.Error(status)
	}
	page := f.page()
	if page["listens"] != "pi4" || page["problem"] != "" || page["reason"] != "moving" || page["needs_passkey"] != true || page["stops"].([]any)[0] != "web" || page["rehearsal"] != nil {
		t.Fatal(page)
	}
	// An agent can't approve, the apps must be the ones on the page, and the
	// passkey check must be fresh.
	if status, _ := f.request(f.mcp, http.MethodPost, "/approve", `{"stops":["web"]}`); status != http.StatusForbidden {
		t.Error(status)
	}
	if status, env := f.approve(""); status != http.StatusConflict || env.Msg != msgCopyShown {
		t.Error(status, env)
	}
	f.later(time.Hour)
	f.tok = f.token(f.owner.ID)
	if status, env := f.approve(`"web"`); env.Code != "step_up_required" {
		t.Error(status, env)
	}
	passkeyCheck(t, f.world, f.tok, f.phone)
	status, env := f.approve(`"web"`)
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if status, _ := f.approve(`"web"`); status != http.StatusConflict {
		t.Error("twice", status)
	}
	// One copy of a volume at a time.
	f.asked(store.VolumeCopyRehearsal, "")
	if status, env := f.approve(""); status != http.StatusConflict {
		t.Error(status, env)
	}
	status, env = f.request(f.tok, http.MethodPost, "/decline", "")
	mustHTTP(t, status, env, http.StatusOK, "ok", "ok")
	if status, _ := f.approve(""); status != http.StatusConflict {
		t.Error("after decline", status)
	}
}

// heldByRestore stores a waiting restore that will start an entry again.
func (f *vcFixture) heldByRestore(entry string, h *vcHost) {
	f.t.Helper()
	ctx := context.Background()
	e, err := f.mem.GetCatalogEntry(ctx, f.sc.project.ID, entry)
	f.must(err)
	db, _, err := f.mem.PutDatabase(ctx, store.Database{ProjectID: f.sc.project.ID, Name: "shop", DatabaseSettings: store.DatabaseSettings{HostID: h.host.ID}})
	f.must(err)
	f.must(f.mem.QueueRun(ctx, store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, HostID: h.host.ID, Kind: store.RunRestore, State: store.RunQueued, CreatedAt: f.at, Holding: true,
		Held: []store.HeldService{{EntryID: e.ID, Name: entry, HostID: h.host.ID, HostName: h.host.Name, State: store.HeldStopped}}}))
}

// heldByCopy stores an ended copy of another volume whose app is still to be
// started again.
func (f *vcFixture) heldByCopy(entry string, h *vcHost) {
	f.t.Helper()
	ctx := context.Background()
	e, err := f.mem.GetCatalogEntry(ctx, f.sc.project.ID, entry)
	f.must(err)
	hash := []byte(uuid.NewString())
	ask := store.VolumeCopyAsk{Entry: entry, Volume: "other", ToVolume: "other", FromHostID: f.old.host.ID, ToHostID: f.new.host.ID, Mode: store.VolumeCopyFinal}
	f.must(f.mem.CreateVolumeCopyRequest(ctx, hash, store.VolumeCopyRequest{VolumeCopyAsk: ask,
		RequestMeta: store.RequestMeta{UserID: f.owner.ID, ProjectID: f.sc.project.ID, CreatedAt: f.at, ExpiresAt: f.at.Add(time.Hour)}}))
	id := uuid.New()
	f.must(f.mem.ApproveVolumeCopyRequest(ctx, hash, f.owner.ID, store.VolumeCopy{ID: id, ProjectID: f.sc.project.ID, Entry: entry, Volume: "other", ToVolume: "other",
		Mode: store.VolumeCopyFinal, CreatedAt: f.at, State: store.RunQueued, Step: store.VolumeCopyCheck, Open: true,
		Old: store.VolumeCopySide{HostID: f.old.host.ID}, New: store.VolumeCopySide{HostID: f.new.host.ID},
		Held: []store.HeldService{{EntryID: e.ID, Name: entry, HostID: h.host.ID, HostName: h.host.Name, State: store.HeldStopped}}}))
	_, err = f.mem.UpdateVolumeCopy(ctx, id, func(c *store.VolumeCopy) error {
		at := f.at
		c.State, c.Reason, c.FinishedAt, c.Held[0].State = store.RunFailed, reasonRunNoResult, &at, store.HeldStopped
		return nil
	})
	f.must(err)
}

// An app that is down now, but that a restore or another copy starts again,
// may have neither volume: it would write into it during the copy.
func TestVolumeCopyHeldApps(t *testing.T) {
	for name, hold := range map[string]func(f *vcFixture, h *vcHost){
		"restore": func(f *vcFixture, h *vcHost) { f.heldByRestore("worker", h) },
		"copy":    func(f *vcFixture, h *vcHost) { f.heldByCopy("worker", h) },
	} {
		for _, side := range []string{volumecopy.SideOld, volumecopy.SideNew} {
			t.Run(name+" "+side, func(t *testing.T) {
				f := newVCFixture(t)
				h := map[string]*vcHost{volumecopy.SideOld: f.old, volumecopy.SideNew: f.new}[side]
				createImage(t, f.world, f.tok, f.sc.project.ID, "worker", `{"kind":"service","image":"nginx","volumes":[{"name":"data","target":"/data"},{"name":"other","target":"/other"}]}`)
				f.deployed(h, "worker")
				h.set(func() { h.state["worker"] = "exited" })
				f.asked(store.VolumeCopyFinal, "")
				if problem := f.page()["problem"]; problem != "" {
					t.Fatalf("an app that stays down: %v", problem)
				}
				hold(f, h)
				if problem := f.page()["problem"].(string); !strings.Contains(problem, "worker: "+copyReason(reasonCopyHeld).Msg) {
					t.Fatal(problem)
				}
				if status, env := f.approve(`"web"`); status != http.StatusConflict {
					t.Fatal(status, env)
				}
			})
		}
	}
}

// Docker makes a volume that is not there, so a wrong host or name would give a
// good copy of nothing.
func TestVolumeCopyNothingThere(t *testing.T) {
	f := newVCFixture(t)
	f.start(store.VolumeCopyFinal)
	o, n := f.old.side(), f.new.side()
	o.told(volumecopy.StateStarted, volumecopy.DoWait)
	n.told(volumecopy.StateStarted, volumecopy.DoConnect)
	if status, _ := o.report(volumecopy.Report{State: volumecopy.StateChecked, Key: o.key, Counts: volumecopy.Counts{Items: 1}}); status != http.StatusOK {
		t.Fatal(status)
	}
	if a := n.say(volumecopy.StateChecked); a.Do != volumecopy.DoStop {
		t.Fatal(a.Do)
	}
	f.failed(reasonCopyNothing)
	if c := f.copied(); c.Target != store.VolumeUntouched || strings.Contains(f.old.took(), "stop") {
		t.Fatalf("%+v", c)
	}
}

// While a web proxy configuration is on its way to the host, the stored one
// says nothing about the temporary route.
func TestVolumeCopyEdgeOnItsWay(t *testing.T) {
	f := newVCFixture(t)
	ctx := context.Background()
	if settled, err := f.srv.edgeSettled(ctx, f.old.host.ID); err != nil || !settled {
		t.Fatal(settled, err)
	}
	f.old.set(func() { f.old.edgeOff = true })
	f.srv.kickEdge(f.old.host.ID, true)
	if settled, err := f.srv.edgeSettled(ctx, f.old.host.ID); err != nil || settled {
		t.Fatal(settled, err)
	}
	f.old.set(func() { f.old.edgeOff = false })
	f.hub.CloseAll() // ends the wait for the host's answer
}

// How long a request can be answered is the owner's setting.
func TestVolumeCopyRequestTime(t *testing.T) {
	f := newVCFixture(t)
	setLimits(t, f.srv, map[string]string{"bot_api_volume_copy_request_hours": "3"})
	_, env := f.ask(f.mcp, f.body("rehearsal", ""))
	if at, _ := time.Parse(time.RFC3339, payloadMap(env)["expires_at"].(string)); !at.Equal(f.at.Add(3 * time.Hour).Truncate(time.Second)) {
		t.Fatal(env)
	}
}

// Neither host can take a connection: the request says what to turn on.
func TestVolumeCopyNoWay(t *testing.T) {
	f := newVCFixture(t)
	f.old.edge(false)
	if status, env := f.ask(f.mcp, f.body("final", "")); status != http.StatusBadRequest || env.Msg != msgCopyNoWay {
		t.Fatal(status, env)
	}
}

func TestVolumeCopyDeploybotItself(t *testing.T) {
	f := newVCFixture(t)
	createImage(t, f.world, f.tok, f.sc.project.ID, "api", `{"kind":"service","image":"ghcr.io/`+serverImage+`"}`)
	if status, env := f.ask(f.mcp, f.body("final", "")); status != http.StatusBadRequest || !strings.Contains(env.Msg, "stop itself") {
		t.Fatal(status, env)
	}
}

// No project gets a route under the path of copies.
func TestVolumeCopyRouteReserved(t *testing.T) {
	for path, ok := range map[string]bool{volumecopy.PathPrefix: false, volumecopy.PathPrefix + "/x": false, volumecopy.PathPrefix + "x": true} {
		if _, got := normalizeRoutes(httptest.NewRecorder(), []routeIn{{Hostname: "app.example.com", PathPrefix: &path, Port: 80}}); got != ok {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestUseOf(t *testing.T) {
	row := func(action, outcome string, volumes ...string) store.DeployedVolumes {
		return store.DeployedVolumes{Action: action, Outcome: outcome, SpecHash: "h", Known: true, Volumes: volumes}
	}
	old := store.DeployedVolumes{Action: "deploy", Outcome: "succeeded", SpecHash: "before"}
	same := store.DeployedVolumes{Action: "deploy", Outcome: "succeeded", SpecHash: "now"}
	for name, tc := range map[string]struct {
		rows              []store.DeployedVolumes
		cut               bool
		current, previous volumeUse
		busy              bool
	}{
		"never deployed":        {nil, false, useMaybe, useNo, false},
		"has it":                {[]store.DeployedVolumes{row("deploy", "succeeded", "data")}, false, useYes, useNo, false},
		"had it before":         {[]store.DeployedVolumes{row("deploy", "succeeded"), row("deploy", "succeeded", "data")}, false, useNo, useYes, false},
		"long ago":              {[]store.DeployedVolumes{row("deploy", "succeeded"), row("deploy", "succeeded"), row("deploy", "succeeded", "data")}, false, useNo, useNo, false},
		"failed deploy with it": {[]store.DeployedVolumes{row("deploy", "failed", "data"), row("deploy", "succeeded")}, false, useYes, useNo, false},
		"refused one":           {[]store.DeployedVolumes{row("deploy", "refused", "data"), row("deploy", "succeeded")}, false, useNo, useNo, false},
		"rolled back":           {[]store.DeployedVolumes{row("rollback", "succeeded"), row("deploy", "succeeded"), row("deploy", "succeeded", "data")}, false, useYes, useNo, false},
		"unknown spec":          {[]store.DeployedVolumes{old}, false, useMaybe, useNo, false},
		"spec as now":           {[]store.DeployedVolumes{same}, false, useYes, useNo, false},
		"cut":                   {[]store.DeployedVolumes{row("deploy", "failed")}, true, useMaybe, useMaybe, false},
		"running":               {[]store.DeployedVolumes{{Action: "deploy", InFlight: true, Known: true, Volumes: []string{"data"}}, row("deploy", "succeeded")}, false, useNo, useNo, true},
		"running, without it":   {[]store.DeployedVolumes{{Action: "deploy", InFlight: true, Known: true}, row("deploy", "succeeded")}, false, useNo, useNo, false},
		"rollback running":      {[]store.DeployedVolumes{{Action: "rollback", InFlight: true}, row("deploy", "succeeded")}, false, useNo, useNo, true},
	} {
		got := useOf(tc.rows, tc.cut, "now", []string{"data"}, "data")
		if got.current != tc.current || got.previous != tc.previous || got.busy != tc.busy {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
