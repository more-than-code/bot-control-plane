package api

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

const (
	relayAudience = "https://api.example.com" + RelaySocketPath
	relaySecret   = "marker-relay-hunter2"
	relayAddress  = "34.82.1.2"
)

var googleKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

// relayFixture is an organization whose owner also owns the server, with a
// host that is set up for a relay.
type relayFixture struct {
	*pkWorld
	t      *testing.T
	sc     scene
	owner  store.User
	admin  store.User
	tok    string // the owner's console, with a passkey check
	agent  string
	grant  uuid.UUID
	socket string
	phone  *passkeytest.Authenticator
	key    *rsa.PrivateKey
	mu     sync.Mutex
}

func newRelayFixture(t *testing.T) *relayFixture {
	t.Helper()
	pw := newPKWorld(t)
	w := pw.world
	f := &relayFixture{pkWorld: pw, t: t, owner: w.user("owner@ex.com", "Owner"), admin: w.user("a@ex.com", "A")}
	// The relay's connection reads the clock too.
	w.srv.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.at }
	f.sc = w.scene(f.owner, f.admin, w.user("v@ex.com", "V"), w.user("s@ex.com", "S"), w.user("e@ex.com", "E"))
	if err := w.mem.SetServerOwner(f.owner.ID); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.key, err = googleKey(); err != nil {
		t.Fatal(err)
	}
	w.srv.ServerHostID, w.srv.RelayAudience = uuid.New(), relayAudience
	// Other values than the settings' defaults.
	w.srv.HostSessions = HostSessionLimits{Minutes: 25, RequestTTL: 40 * time.Minute, PersonHour: 12, Commands: 6, CommandsKeep: 48 * time.Hour, Away: 7 * time.Minute, Held: 5 * time.Hour}
	w.srv.RelayLimits = RelayLimits{HourConnections: 30, MinuteMessages: 6000, MinuteMegabytes: 60}
	w.srv.RelayKeys = &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{f.key.Public()}}
	srv := httptest.NewServer(w.srv.RelaySocket())
	t.Cleanup(srv.Close)
	f.socket = srv.URL
	f.tok = w.token(f.owner.ID)
	f.phone = passkeytest.New(testConsoleOrigin)
	addPasskey(t, w, f.tok, f.phone, "Phone")
	yes := true
	if status, env, _ := putKey(t, w, f.tok, f.sc.project.ID.String(), "app", "PASSWORD", relaySecret, &yes); env.Code != "ok" {
		t.Fatal(status, env)
	}
	f.agent, f.grant = w.connect(t, f.owner.ID, "Claude", f.at)
	return f
}

func (f *relayFixture) later(d time.Duration) { f.mu.Lock(); f.at = f.at.Add(d); f.mu.Unlock() }

func (f *relayFixture) want(tok, method, path, body string, status int, code string, header ...string) map[string]any {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	for i := 0; i < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "marker") {
		f.t.Fatalf("%s %s holds a secret: %s", method, path, rec.Body)
	}
	var env struct {
		Code    string         `json:"code"`
		Msg     string         `json:"msg"`
		Payload map[string]any `json:"payload"`
	}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			f.t.Fatal(err, rec.Body)
		}
	}
	if rec.Code != status || status != http.StatusNoContent && env.Code != code {
		f.t.Fatalf("%s %s: %d %s, want %d %s", method, path, rec.Code, rec.Body, status, code)
	}
	if env.Payload == nil {
		env.Payload = map[string]any{}
	}
	env.Payload["msg"] = env.Msg
	return env.Payload
}

func newSSHKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func (f *relayFixture) relayPath() string {
	return "/v1/orgs/" + f.sc.project.OrgID.String() + "/relay"
}
func (f *relayFixture) hostPath(rest string) string {
	return "/v1/hosts/" + f.sc.host.ID.String() + rest
}

func (f *relayFixture) setup(more string) map[string]any {
	return map[string]any{
		"google_project": "deploybot-relay", "server_id": "1234567890123456789", "service_account": "relay@deploybot-relay.iam.gserviceaccount.com",
		"key_version": "projects/deploybot-relay/locations/us-west1/keyRings/relay/cryptoKeys/ca/cryptoKeyVersions/1",
		"ca_key":      newSSHKey(f.t) + " a comment", "address": relayAddress,
		"hosts": []any{json.RawMessage(`{"host_id":"` + f.sc.host.ID.String() + `","address":"203.0.113.7","port":22,"host_key":"` + newSSHKey(f.t) + `"` + more + `}`)},
	}
}

func (f *relayFixture) put(more string) uuid.UUID {
	f.t.Helper()
	body, _ := json.Marshal(f.setup(more))
	got := f.want(f.tok, http.MethodPut, f.relayPath(), string(body), 200, "ok")["relay"].(map[string]any)
	return uuid.MustParse(got["id"].(string))
}

// token is what Google's metadata server gives the relay's server.
func (f *relayFixture) token(change func(claims map[string]any)) string {
	f.t.Helper()
	now := f.srv.Now()
	claims := map[string]any{
		"iss": googleIssuer, "aud": relayAudience + "?n=" + strings.ReplaceAll(uuid.NewString(), "-", ""), "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"sub": "1", "email": "relay@deploybot-relay.iam.gserviceaccount.com", "email_verified": true,
		"google": map[string]any{"compute_engine": map[string]any{"project_id": "deploybot-relay", "instance_id": "1234567890123456789"}},
	}
	if change != nil {
		change(claims)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	data, _ := json.Marshal(claims)
	signed, err := signer.Sign(data)
	if err != nil {
		f.t.Fatal(err)
	}
	out, err := signed.CompactSerialize()
	if err != nil {
		f.t.Fatal(err)
	}
	return out
}

// fakeRelay is the relay's end of the connection. It answers nonce by itself.
type fakeRelay struct {
	f   *relayFixture
	ws  *websocket.Conn
	got chan wire.Message
}

func (f *relayFixture) dial(token string) (*websocket.Conn, int) {
	f.t.Helper()
	ws, res, err := websocket.Dial(context.Background(), f.socket, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		if res == nil {
			f.t.Fatal(err)
		}
		return nil, res.StatusCode
	}
	f.t.Cleanup(func() { _ = ws.CloseNow() })
	ws.SetReadLimit(wire.MaxMessage)
	return ws, res.StatusCode
}

func (f *relayFixture) hello(relay uuid.UUID, boot string) *wire.Hello {
	return &wire.Hello{Relay: relay, Program: "v1", Boot: boot, Hosts: []wire.HelloHost{{ID: f.sc.host.ID, Name: f.sc.host.Name, Address: "203.0.113.7:22"}}}
}

func (f *relayFixture) connectRelay(hello *wire.Hello) *fakeRelay {
	f.t.Helper()
	// The last connection may still be on its way out.
	eventually(f.t, "the last connection ends", func() bool {
		defer f.srv.relays.lock()()
		return f.srv.relays.conns[hello.Relay] == nil
	})
	ws, status := f.dial(f.token(nil))
	if ws == nil {
		f.t.Fatalf("relay refused: %d", status)
	}
	r := &fakeRelay{f: f, ws: ws, got: make(chan wire.Message, 20)}
	r.say(wire.Message{Type: wire.TypeHello, Hello: hello})
	go func() {
		defer close(r.got)
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			m, err := wire.Decode(data)
			if err != nil {
				f.t.Error(err)
				return
			}
			if m.Type == wire.TypeNonce {
				data, _ := wire.Encode(wire.Message{Type: wire.TypeNonce, Session: m.Session, Nonce: strings.Repeat("n", wire.NonceLen)})
				_ = ws.Write(context.Background(), websocket.MessageText, data)
				continue
			}
			r.got <- m
		}
	}()
	eventually(f.t, "hello is taken", func() bool { return f.srv.relays.conn(hello.Relay) != nil })
	return r
}

func (r *fakeRelay) say(m wire.Message) {
	r.f.t.Helper()
	data, err := wire.Encode(m)
	if err == nil {
		err = r.ws.Write(context.Background(), websocket.MessageText, data)
	}
	if err != nil {
		r.f.t.Fatal(err)
	}
}

func (r *fakeRelay) next(kind string) wire.Message {
	r.f.t.Helper()
	select {
	case m, ok := <-r.got:
		if !ok || m.Type != kind {
			r.f.t.Fatalf("relay got %q (%v), want %q", m.Type, ok, kind)
		}
		return m
	case <-time.After(5 * time.Second):
		r.f.t.Fatalf("relay got nothing, want %q", kind)
		panic("unreachable")
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

type askedSession struct{ path, key string }

func (f *relayFixture) ask() askedSession {
	f.t.Helper()
	got := f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"look at the disk"}`, 201, "ok")
	id := got["request_id"].(string)
	if got["url"] != testConsoleOrigin+"/host-session/"+id || got["code"] == "" || strings.Contains(got["url"].(string), got["session_key"].(string)) {
		f.t.Fatal(got)
	}
	if got["minutes"] != float64(f.srv.HostSessions.Minutes) {
		f.t.Fatal(got)
	}
	return askedSession{"/v1/host-sessions/" + id, got["session_key"].(string)}
}

func (f *relayFixture) terms(a askedSession) string {
	f.t.Helper()
	got := f.want(f.tok, http.MethodPost, a.path+"/terms", "", 200, "ok")
	text := got["terms"].(string)
	if got["url"] != approveOrigin+"/#"+base64.RawURLEncoding.EncodeToString([]byte(text)) {
		f.t.Fatal(got["url"])
	}
	return text
}

func hostApproval(terms string) string {
	body, _ := json.Marshal(map[string]any{"terms": terms, "answer": map[string]string{"id": "x"}})
	return string(body)
}

// open is an approved session that the relay has opened.
func (f *relayFixture) open(r *fakeRelay) (askedSession, uuid.UUID) {
	f.t.Helper()
	a := f.ask()
	terms := f.terms(a)
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 202, "ok")
	m := r.next(wire.TypeOpen)
	if m.Open.Terms != terms || string(m.Open.Answer) != `{"id":"x"}` {
		f.t.Fatalf("%+v", m.Open)
	}
	r.say(wire.Message{Type: wire.TypeOpened, Session: m.Session, Until: f.srv.Now().Add(30 * time.Minute), Passkey: "SHA256:abc"})
	f.reaches(a, "open", "")
	return a, m.Session
}

func (f *relayFixture) state(a askedSession) map[string]any {
	f.t.Helper()
	return f.want(f.tok, http.MethodGet, a.path, "", 200, "ok")
}

func (f *relayFixture) reaches(a askedSession, state, why string) {
	f.t.Helper()
	var got map[string]any
	eventually(f.t, "state "+state+" "+why, func() bool {
		got = f.state(a)
		return got["state"] == state && (got["end_reason"] == why || got["failure"] == why)
	})
}

func (f *relayFixture) run(a askedSession, command string, status int, code string) map[string]any {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"session_key": a.key, "command": command})
	return f.want(f.agent, http.MethodPost, a.path+"/commands", string(body), status, code)
}

func (f *relayFixture) audited(action string) int {
	n := 0
	for _, row := range f.mem.AllAudits() {
		detail, _ := json.Marshal(row.Detail)
		if strings.Contains(string(detail), "marker") || strings.Contains(string(detail), "df -h") {
			f.t.Fatalf("audit row holds text: %s", detail)
		}
		if row.Action == action {
			n++
		}
	}
	return n
}

func TestRelaySetup(t *testing.T) {
	f := newRelayFixture(t)
	if got := f.want(f.tok, http.MethodGet, f.relayPath(), "", 200, "ok"); got["relay"] != nil {
		t.Fatal(got)
	}
	send := func(tok string, change func(map[string]any), status int, code string) map[string]any {
		t.Helper()
		in := f.setup("")
		if change != nil {
			change(in)
		}
		body, _ := json.Marshal(in)
		return f.want(tok, http.MethodPut, f.relayPath(), string(body), status, code)
	}
	for name, v := range map[string]any{
		"google_project": "Bad Project", "server_id": "abc", "service_account": "me@example.com", "key_version": "projects/x", "ca_key": "ssh-rsa AAAA",
		"address": "10.0.0.1", "hosts": []any{},
	} {
		send(f.tok, func(in map[string]any) { in[name] = v }, 400, "bad_request")
	}
	send(f.tok, func(in map[string]any) { h := in["hosts"].([]any); in["hosts"] = append(h, h[0]) }, 400, "bad_request")
	send(f.tok, func(in map[string]any) {
		in["hosts"] = []any{map[string]any{"host_id": uuid.New(), "address": "203.0.113.7", "port": 22, "host_key": newSSHKey(t)}}
	}, 404, "not_found")
	// Only the organization's owner.
	send(f.world.token(f.admin.ID), nil, 403, "forbidden")
	f.want(f.world.token(f.admin.ID), http.MethodGet, f.relayPath(), "", 403, "forbidden")
	other := f.world.token(f.owner.ID) // no passkey check
	send(other, nil, 403, "step_up_required")
	f.want(other, http.MethodDelete, f.relayPath(), "", 403, "step_up_required")
	// A server that does not know which host is its own.
	mine := f.srv.ServerHostID
	f.srv.ServerHostID = uuid.Nil
	send(f.tok, nil, 503, "unavailable")
	f.srv.ServerHostID = mine

	id := f.put("")
	answer := f.want(f.tok, http.MethodGet, f.relayPath(), "", 200, "ok")
	for name, holds := range map[string]string{"server_start": "@RELAY_FILE@", "host_setup": "@HOST_ID@", "host_remove": "deploybot-relay", "own_server_setup": "@OWN_FILE@", "own_server_remove": "deploybot-own-server"} {
		if !strings.Contains(answer["scripts"].(map[string]any)[name].(string), holds) {
			t.Errorf("the script %s is not there", name)
		}
	}
	// Where the relay connects: the origin its token is checked against.
	if answer["api"] != "https://api.example.com" {
		t.Errorf("the API's own address is %v", answer["api"])
	}
	got := answer["relay"].(map[string]any)
	if got["state"] != "asleep" || !strings.HasPrefix(got["fingerprint"].(string), "SHA256:") || strings.Contains(got["ca_key"].(string), "comment") || len(got["hosts"].([]any)) != 1 {
		t.Fatal(got)
	}
	if again := f.put(""); again != id {
		t.Fatal("a new setup changed the relay's id")
	}
	seen := f.want(f.agent, http.MethodGet, f.relayPath(), "", 200, "ok")
	delete(seen, "msg")
	if text(t, seen) != fmt.Sprintf(`{"host_ids":["%s"],"state":"asleep"}`, f.sc.host.ID) {
		t.Fatal(seen)
	}
	f.want(f.tok, http.MethodDelete, f.relayPath(), "", 204, "")
	f.want(f.tok, http.MethodDelete, f.relayPath(), "", 404, "not_found")
	if f.audited("relay.set") != 4 || f.audited("relay.delete") != 2 {
		t.Fatal(f.audited("relay.set"), f.audited("relay.delete"))
	}
}

func TestRelayToken(t *testing.T) {
	f := newRelayFixture(t)
	refuse := func(name, token string) {
		t.Helper()
		if _, status := f.dial(token); status != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, status)
		}
	}
	refuse("no relay set up", f.token(nil))
	id := f.put("")
	engine := func(field, v string) func(map[string]any) {
		return func(c map[string]any) { c["google"].(map[string]any)["compute_engine"].(map[string]any)[field] = v }
	}
	for name, change := range map[string]func(map[string]any){
		"another audience":  func(c map[string]any) { c["aud"] = "https://evil.example.com?n=" + strings.Repeat("a", 32) },
		"no nonce":          func(c map[string]any) { c["aud"] = relayAudience },
		"two audiences":     func(c map[string]any) { c["aud"] = []string{c["aud"].(string), "b"} },
		"another issuer":    func(c map[string]any) { c["iss"] = "https://issuer.example.com" },
		"old":               func(c map[string]any) { c["iat"] = f.at.Add(-6 * time.Minute).Unix() },
		"from the future":   func(c map[string]any) { c["iat"] = f.at.Add(6 * time.Minute).Unix() },
		"expired":           func(c map[string]any) { c["exp"] = f.at.Add(-time.Second).Unix() },
		"another project":   engine("project_id", "other-project"),
		"another server":    engine("instance_id", "42424242"),
		"another account":   func(c map[string]any) { c["email"] = "x@deploybot-relay.iam.gserviceaccount.com" },
		"unverified":        func(c map[string]any) { c["email_verified"] = false },
		"not from a server": func(c map[string]any) { delete(c, "google") },
	} {
		refuse(name, f.token(change))
	}
	good := f.token(nil)
	refuse("a changed signature", good[:len(good)-6]+"AAAAAA")
	f.later(time.Minute)
	ws, status := f.dial(f.token(nil))
	if ws == nil {
		t.Fatal(status)
	}
	used := f.token(nil)
	_, _ = f.dial(used)
	refuse("a token used before", used)
	// Only a relay that is set up fills the list of used tokens.
	unlock := f.srv.relays.lock()
	if n := len(f.srv.relays.used); n != 2 {
		t.Errorf("%d used tokens are kept, want 2", n)
	}
	unlock()
	// Nothing is taken from a connection that does not say hello as this relay.
	data, _ := wire.Encode(wire.Message{Type: wire.TypeHello, Hello: f.hello(uuid.New(), "b")})
	if err := ws.Write(context.Background(), websocket.MessageText, data); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.Read(context.Background()); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatal(err)
	}
	if f.srv.relays.conn(id) != nil {
		t.Fatal("connected")
	}
	// A second connection of the same relay is closed, and the first one stays.
	f.connectRelay(f.hello(id, "b"))
	first := f.srv.relays.conn(id)
	if why := f.refusedHello(nil, f.hello(id, "b")); why != websocket.StatusTryAgainLater || f.srv.relays.conn(id) != first {
		t.Fatal("a second connection:", why)
	}
	f.later(time.Minute)
	for range relayConnectRule.Limit {
		f.dial("x")
	}
	if _, status := f.dial(f.token(nil)); status != http.StatusTooManyRequests {
		t.Fatal("no limit:", status)
	}
}

// reach is what the list of the organization's hosts tells an agent.
func (f *relayFixture) reach(want string) {
	f.t.Helper()
	got := f.want(f.agent, http.MethodGet, "/v1/orgs/"+f.sc.host.OrgID.String()+"/hosts", "", 200, "ok")
	if got["items"].([]any)[0].(map[string]any)["ssh_access"] != want {
		f.t.Fatalf("ssh_access is not %s: %v", want, got)
	}
}

func TestHostSessionRequest(t *testing.T) {
	f := newRelayFixture(t)
	path := f.hostPath("/session-requests")
	f.want(f.agent, http.MethodPost, path, `{"reason":"r"}`, 409, "host_not_on_relay")
	f.reach("none")
	if code, msg := relayProblem(store.Relay{}, f.sc.host, nil); code != "host_not_on_relay" || msg != msgNoRelay {
		t.Fatal(code, msg)
	}
	f.put("")
	f.reach("asleep")
	for _, body := range []string{`{}`, `{"reason":"a\nb"}`, `{"reason":"r","minutes":14}`, `{"reason":"r","minutes":121}`, `{"reason":"` + strings.Repeat("x", 201) + `"}`} {
		f.want(f.agent, http.MethodPost, path, body, 400, "bad_request")
	}
	f.want(f.tok, http.MethodPost, path, `{"reason":"r"}`, 403, "forbidden")
	member, _ := f.connect(t, f.admin.ID, "Claude", f.at)
	f.want(member, http.MethodPost, path, `{"reason":"r"}`, 403, "forbidden")

	a := f.ask()
	page := f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok")
	if page["state"] != "pending" || page["address"] != "203.0.113.7:22" || page["relay"].(map[string]any)["state"] != "asleep" || page["client"].(map[string]any)["new"] != true || page["now"] == nil {
		t.Fatal(page)
	}
	if projects := page["projects"].([]any); len(projects) != 1 {
		t.Fatal(projects)
	}
	// Only the person who asked and the connection that asked.
	second, _ := f.connect(t, f.owner.ID, "Other", f.at)
	f.want(second, http.MethodGet, a.path, "", 404, "not_found")
	f.want(f.world.token(f.admin.ID), http.MethodGet, a.path, "", 404, "not_found")
	f.want(f.agent, http.MethodGet, a.path, "", 200, "ok")
	f.want(f.agent, http.MethodGet, a.path, "", 403, "forbidden", sessionKeyHeader, "wrong")
	f.want(f.tok, http.MethodPost, a.path+"/terms", "", 409, "relay_asleep")
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval("x"), 409, "relay_asleep")

	f.want(f.tok, http.MethodPost, a.path+"/decline", "", 200, "ok")
	f.want(f.tok, http.MethodPost, a.path+"/decline", "", 409, "conflict")
	b := f.ask()
	f.later(f.srv.HostSessions.RequestTTL)
	if f.state(b)["state"] != "expired" {
		t.Fatal("not expired")
	}
	f.want(f.tok, http.MethodPost, b.path+"/terms", "", 409, "conflict")
	f.later(-f.srv.HostSessions.RequestTTL)
	for range f.srv.HostSessions.PersonHour - 2 {
		f.ask()
	}
	f.want(f.agent, http.MethodPost, path, `{"reason":"r"}`, 429, "rate_limited")
}

// TestHostSessionSettings: the most commands of a session and how long they are
// kept come from the settings.
func TestHostSessionSettings(t *testing.T) {
	f := newRelayFixture(t)
	f.srv.HostSessions.Commands = 1
	r := f.connectRelay(f.hello(f.put(""), "boot"))
	a, session := f.open(r)
	f.run(a, "id", 202, "ok")
	r.next(wire.TypeRun)
	zero := 0
	r.say(wire.Message{Type: wire.TypeResult, Session: session, Result: &wire.Result{Number: 1, Exit: &zero, Stdout: wire.Output{Head: []byte("root")}}})
	command := func() map[string]any {
		return f.want(f.agent, http.MethodGet, a.path, "", 200, "ok", sessionKeyHeader, a.key)["command"].(map[string]any)
	}
	eventually(t, "the command ends", func() bool { return command()["state"] == "done" })
	f.run(a, "ls", 409, "conflict")
	sweep := func(d time.Duration, want string) {
		t.Helper()
		f.later(d)
		f.srv.SweepHostCommands(context.Background())
		if got := command(); got["command"] != want {
			t.Fatal(got)
		}
	}
	keep := f.srv.HostSessions.CommandsKeep
	sweep(keep-time.Minute, "id")
	f.srv.HostSessions.CommandsKeep = 0 // not set
	sweep(2*time.Minute, "id")
	f.srv.HostSessions.CommandsKeep = keep
	sweep(0, "")
}

// TestHostSessionTakenBack: the end of a request that nobody answered closes
// it, so an approval that comes later opens nothing.
func TestHostSessionTakenBack(t *testing.T) {
	f := newRelayFixture(t)
	r := f.connectRelay(f.hello(f.put(""), "boot"))
	a := f.ask()
	terms := f.terms(a)
	f.want(f.agent, http.MethodPost, a.path+"/end", "", 204, "")
	if got := f.state(a); got["state"] != "withdrawn" {
		t.Fatal(got)
	}
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 409, "conflict")
	f.want(f.tok, http.MethodPost, a.path+"/terms", "", 409, "conflict")
	f.want(f.agent, http.MethodPost, a.path+"/end", "", 204, "") // again changes nothing
	if f.audited(audit.ActionRequestWithdraw) != 1 || f.audited(audit.ActionHostSessNo) != 0 || f.audited(audit.ActionHostSessEnd) != 0 {
		t.Fatal("the audit does not say once that it was taken back")
	}
	// The relay hears of the next session only.
	if _, session := f.open(r); session == uuid.Nil {
		t.Fatal("no session")
	}
}

func TestHostSession(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	r := f.connectRelay(f.hello(id, "boot"))
	f.reach("ready")
	if got := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok"); got["state"] != "on" || got["relay"].(map[string]any)["state"] != "awake" || got["last_login_at"] != nil {
		t.Fatal(got)
	}
	// Terms that are not the last ones made are refused.
	first := f.ask()
	old := f.terms(first)
	f.want(f.tok, http.MethodPost, first.path+"/approve", hostApproval(old+" "), 409, "conflict")
	parsed, err := wire.ParseTerms([]byte(old))
	if err != nil || parsed.HostID != f.sc.host.ID || parsed.Address != "203.0.113.7:22" || parsed.Minutes != 25 || parsed.GrantID != f.grant || parsed.Agent != "Claude" || parsed.Relay != id {
		t.Fatalf("%+v %v", parsed, err)
	}
	f.run(first, "id", 409, "conflict")

	a, session := f.open(r)
	other := f.ask()
	f.want(f.tok, http.MethodPost, other.path+"/approve", hostApproval(f.terms(other)), 409, "conflict")

	f.run(askedSession{a.path, "wrong"}, "id", 403, "forbidden")
	for _, command := range []string{"", " ", "a\x00b", strings.Repeat("x", wire.MaxCommand+1)} {
		f.run(a, command, 400, "bad_request")
	}
	started := f.run(a, "df -h "+relaySecret, 202, "ok")
	if started["command_id"] != 1.0 || started["timeout_seconds"] != 60.0 {
		t.Fatal(started)
	}
	run := r.next(wire.TypeRun)
	if run.Run.Command != "df -h "+relaySecret || run.Run.Seconds != 60 || run.Session != session {
		t.Fatalf("%+v", run.Run)
	}
	f.run(a, "id", 409, "conflict")
	command := func() map[string]any {
		t.Helper()
		return f.want(f.agent, http.MethodGet, a.path, "", 200, "ok", sessionKeyHeader, a.key)["command"].(map[string]any)
	}
	if got := command(); got["command"] != "df -h [REDACTED]" || got["state"] != "running" {
		t.Fatal(got)
	}
	// A secret that is only half printed so far is hidden as well.
	r.say(wire.Message{Type: wire.TypeOutput, Session: session, Result: &wire.Result{Number: 1, Stdout: wire.Output{Head: []byte("a " + relaySecret[:12])}}})
	eventually(t, "the output shows", func() bool { return command()["stdout"].(map[string]any)["head"] == "a [REDACTED]" })
	page := f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok")
	f.later(time.Minute)
	since := page["since"].(string)
	page = f.want(f.tok, http.MethodGet, a.path+"/page?since="+since, "", 200, "ok")
	if len(page["commands"].([]any)) != 1 || page["more"] != false {
		t.Fatal(page)
	}
	page = f.want(f.tok, http.MethodGet, a.path+"/page?since="+page["since"].(string), "", 200, "ok")
	if len(page["commands"].([]any)) != 0 || page["state"] != "open" || page["seconds_left"] != 24*60.0 {
		t.Fatal(page)
	}
	f.want(f.tok, http.MethodGet, a.path+"/page?since=x", "", 400, "bad_request")
	// The approval page comes back with the session's own id. It is no way in
	// for an agent or for another owner.
	own := "/v1/host-sessions/" + session.String() + "/page"
	if page = f.want(f.tok, http.MethodGet, own, "", 200, "ok"); page["session_id"] != session.String() || page["state"] != "open" {
		t.Fatal(page)
	}
	f.want(f.agent, http.MethodGet, strings.TrimSuffix(own, "/page"), "", 404, "not_found")
	f.want(f.world.token(f.admin.ID), http.MethodGet, own, "", 404, "not_found")
	hosts := func(tok string) map[string]any {
		t.Helper()
		return f.want(tok, http.MethodGet, "/v1/orgs/"+f.sc.host.OrgID.String()+"/hosts", "", 200, "ok")["items"].([]any)[0].(map[string]any)
	}
	if hosts(f.tok)["ssh_session"] != session.String() || hosts(f.agent)["ssh_session"] != nil {
		t.Fatal("the list does not show the open session to the person only")
	}
	zero := 0
	r.say(wire.Message{Type: wire.TypeResult, Session: session, Result: &wire.Result{Number: 1, Exit: &zero, Stdout: wire.Output{Head: []byte("start " + relaySecret[:9]), Tail: []byte(relaySecret[9:] + " end\xff"), Cut: 5}}})
	eventually(t, "the command ends", func() bool { return command()["state"] == "done" })
	if got := command(); text(t, got["stdout"]) != `{"cut":5,"head":"start [REDACTED]","tail":"[REDACTED] end"}` || got["exit_code"] != 0.0 {
		t.Fatal(got)
	}
	f.want(f.agent, http.MethodGet, a.path+"?command=2", "", 404, "not_found", sessionKeyHeader, a.key)
	page = f.want(f.tok, http.MethodGet, a.path+"/page?since="+page["since"].(string), "", 200, "ok")
	if len(page["commands"].([]any)) != 1 {
		t.Fatal(page)
	}

	// The end cuts what still runs.
	f.run(a, "sleep 100", 202, "ok")
	r.next(wire.TypeRun)
	f.want(f.agent, http.MethodPost, a.path+"/end", "", 204, "")
	if m := r.next(wire.TypeEnd); m.Session != session {
		t.Fatal(m)
	}
	f.reaches(a, "ended", "asked")
	f.run(a, "id", 409, "conflict")
	access := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")
	if access["last_login_at"] == nil || len(access["sessions"].([]any)) != 1 {
		t.Fatal(access)
	}
	log := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access?session="+session.String()), "", 200, "ok")
	if last := log["commands"].([]any)[1].(map[string]any); last["state"] != "unknown" || log["user_email"] != "owner@ex.com" {
		t.Fatal(log)
	}
	f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access?session="+uuid.NewString()), "", 404, "not_found")
	for _, action := range []string{"relay.connect", "host_session.approve", "host_session.open", "host_session.end"} {
		if f.audited(action) != 1 {
			t.Errorf("%s: %d", action, f.audited(action))
		}
	}
	if f.audited("host_session.command") != 2 {
		t.Error("commands not audited")
	}
}

func TestHostSessionFails(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	r := f.connectRelay(f.hello(id, "boot"))
	for said, want := range map[string]string{wire.ReasonHostKey: "host_key_mismatch", wire.ReasonBusy: "approval_refused", "anything": "approval_refused"} {
		a := f.ask()
		f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(f.terms(a)), 202, "ok")
		r.say(wire.Message{Type: wire.TypeFailed, Session: r.next(wire.TypeOpen).Session, Reason: said})
		f.reaches(a, "failed", want)
	}
	// A relay that never answers.
	a := f.ask()
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(f.terms(a)), 202, "ok")
	r.next(wire.TypeOpen)
	f.srv.SweepHostSessions(context.Background())
	if f.state(a)["state"] != "opening" {
		t.Fatal(f.state(a))
	}
	f.later(hostOpeningWait + time.Second)
	f.srv.SweepHostSessions(context.Background())
	f.reaches(a, "failed", "unreachable")
	r.next(wire.TypeEnd)
	// A session that is over does not open, and the relay hears that.
	r.say(wire.Message{Type: wire.TypeOpened, Session: uuid.MustParse(f.state(a)["session_id"].(string)), Until: f.srv.Now().Add(time.Hour)})
	r.next(wire.TypeEnd)
	f.reaches(a, "failed", "unreachable")
	// One that ended while its approval was being passed on.
	a = f.ask()
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(f.terms(a)), 202, "ok")
	session := r.next(wire.TypeOpen).Session
	if err := f.mem.EndHostSession(context.Background(), session, nil, wire.ReasonAsked, f.srv.Now()); err != nil {
		t.Fatal(err)
	}
	r.say(wire.Message{Type: wire.TypeOpened, Session: session, Until: f.srv.Now().Add(time.Hour)})
	if m := r.next(wire.TypeEnd); m.Session != session {
		t.Fatal(m)
	}
	f.reaches(a, "ended", "asked")
}

func TestHostSessionEnds(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		end func(f *relayFixture, a askedSession, session uuid.UUID)
		why string
	}{
		"signing out everywhere": {func(f *relayFixture, _ askedSession, _ uuid.UUID) {
			f.want(f.world.token(f.owner.ID), http.MethodPost, "/v1/me/sessions/signout-all", "", 204, "")
		}, "signout_all"},
		"the connection's removal": {func(f *relayFixture, _ askedSession, _ uuid.UUID) {
			f.want(f.tok, http.MethodDelete, "/v1/me/grants/"+f.grant.String(), "", 200, "ok")
		}, "connection_removed"},
		"turned off": {func(f *relayFixture, _ askedSession, _ uuid.UUID) {
			f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/off"), "", 204, "")
		}, "host_off"},
		"a new setup": {func(f *relayFixture, _ askedSession, _ uuid.UUID) { f.put("") }, "relay_changed"},
		"the relay's removal": {func(f *relayFixture, _ askedSession, _ uuid.UUID) {
			f.want(f.tok, http.MethodDelete, f.relayPath(), "", 204, "")
		}, "relay_changed"},
		"its time": {func(f *relayFixture, _ askedSession, _ uuid.UUID) {
			f.later(30*time.Minute + hostEndGrace + time.Second)
			f.srv.SweepHostSessions(ctx)
		}, "time"},
		"a command past its time": {func(f *relayFixture, a askedSession, _ uuid.UUID) {
			f.later(30 * time.Minute)
			f.run(a, "id", 409, "conflict")
		}, "time"},
		"another console page by the session's id": {func(f *relayFixture, _ askedSession, session uuid.UUID) {
			f.want(f.world.token(f.admin.ID), http.MethodPost, "/v1/host-sessions/"+session.String()+"/end", "", 404, "not_found")
			f.want(f.agent, http.MethodPost, "/v1/host-sessions/"+session.String()+"/end", "", 403, "forbidden")
			f.want(f.world.token(f.owner.ID), http.MethodPost, "/v1/host-sessions/"+session.String()+"/end", "", 204, "")
		}, "asked"},
		"a restart of the API": {func(f *relayFixture, _ askedSession, session uuid.UUID) {
			f.srv.forgetLive(session)
			f.srv.SweepHostSessions(ctx)
		}, "lost"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRelayFixture(t)
			r := f.connectRelay(f.hello(f.put(""), "boot"))
			a, session := f.open(r)
			c.end(f, a, session)
			sess, err := f.mem.HostSessionByID(ctx, session)
			if err != nil || sess.State != store.HostSessionEnded || sess.EndReason != c.why {
				t.Fatalf("%+v %v", sess, err)
			}
			if name == "a restart of the API" {
				return
			}
			if m := r.next(wire.TypeEnd); m.Session != session {
				t.Fatal(m)
			}
			if name == "turned off" {
				if m := r.next(wire.TypeHostOff); m.HostID != f.sc.host.ID {
					t.Fatal(m)
				}
			}
		})
	}
	t.Run("a lost role", func(t *testing.T) {
		f := newRelayFixture(t)
		r := f.connectRelay(f.hello(f.put(""), "boot"))
		admin := f.user("second@ex.com", "Second")
		if _, err := seedOrgMember(ctx, f.mem, f.sc.project.OrgID, admin.ID, store.OrgRoleAdmin, f.owner.ID, f.at); err != nil {
			t.Fatal(err)
		}
		f.agent, f.grant = f.connect(t, admin.ID, "Claude", f.at)
		owner := f.tok
		f.tok = f.world.token(admin.ID)
		_, session := f.open(r)
		f.want(owner, http.MethodPatch, "/v1/orgs/"+f.sc.project.OrgID.String()+"/members/"+admin.ID.String(), `{"role":"member"}`, 200, "ok")
		f.srv.SweepHostSessions(ctx)
		if sess, err := f.mem.HostSessionByID(ctx, session); err != nil || sess.EndReason != "role" {
			t.Fatalf("%+v %v", sess, err)
		}
		r.next(wire.TypeEnd)
	})
}

// TestRelayReconnects: the same run of the relay goes on with its session
// after a short loss; another run, or a late one, does not.
func TestRelayReconnects(t *testing.T) {
	for name, c := range map[string]struct {
		boot string
		away time.Duration
		kept bool
	}{
		"soon":                {"boot", 20 * time.Second, true},
		"after a restart":     {"other", time.Second, false},
		"later than it waits": {"boot", relayLostAfter + time.Second, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRelayFixture(t)
			id := f.put("")
			r := f.connectRelay(f.hello(id, "boot"))
			a, session := f.open(r)
			_ = r.ws.CloseNow()
			eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })
			f.run(a, "id", 409, "relay_asleep")
			f.srv.SweepHostSessions(context.Background())
			f.reaches(a, "open", "")
			f.later(c.away)
			hello := f.hello(id, c.boot)
			hello.Session = session
			r = f.connectRelay(hello)
			if c.kept {
				r.say(wire.Message{Type: wire.TypeOpened, Session: session, Until: f.srv.Now().Add(29 * time.Minute), Passkey: "SHA256:abc"})
				f.terms(f.ask()) // the relay's messages are handled in order
				f.srv.SweepHostSessions(context.Background())
				f.run(a, "id", 202, "ok")
				r.next(wire.TypeRun)
				return
			}
			f.reaches(a, "ended", "lost")
			if m := r.next(wire.TypeEnd); m.Session != session {
				t.Fatal(m)
			}
		})
	}
	t.Run("never", func(t *testing.T) {
		f := newRelayFixture(t)
		id := f.put("")
		r := f.connectRelay(f.hello(id, "boot"))
		a, _ := f.open(r)
		_ = r.ws.CloseNow()
		eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })
		f.later(relayLostAfter + time.Second)
		f.srv.SweepHostSessions(context.Background())
		f.reaches(a, "ended", "lost")
	})
}

// TestSSHAccessOff: a host that is off stays off until a new setup says
// otherwise, and a relay that slept hears it when it connects.
func TestSSHAccessOff(t *testing.T) {
	f := newRelayFixture(t)
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/off"), "", 404, "not_found")
	id := f.put("")
	f.want(f.world.token(f.admin.ID), http.MethodPost, f.hostPath("/ssh-access/off"), "", 403, "forbidden")
	f.want(f.world.token(f.admin.ID), http.MethodGet, f.hostPath("/ssh-access"), "", 403, "forbidden")
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/off"), "", 204, "")
	if got := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok"); got["state"] != "off" {
		t.Fatal(got)
	}
	r := f.connectRelay(f.hello(id, "boot"))
	if m := r.next(wire.TypeHostOff); m.HostID != f.sc.host.ID {
		t.Fatal(m)
	}
	f.reach("off")
	f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"r"}`, 409, "host_not_on_relay")
	f.put("")
	f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"r"}`, 409, "host_not_on_relay")
	f.put(`,"turn_on":true`)
	eventually(t, "the last connection is gone", func() bool { return f.srv.relays.conn(id) == nil })
	f.ask()
	// A relay whose own file says otherwise refuses it before the approval.
	for _, change := range []func(*wire.HelloHost){
		func(h *wire.HelloHost) { h.Off = true },
		func(h *wire.HelloHost) { h.Name = "other" },
		func(h *wire.HelloHost) { h.Address = "203.0.113.8:22" },
		func(h *wire.HelloHost) { h.ID = uuid.New() },
	} {
		hello := f.hello(id, "boot")
		change(&hello.Hosts[0])
		r := f.connectRelay(hello)
		f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"r"}`, 409, "host_not_on_relay")
		_ = r.ws.CloseNow()
		eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })
	}
}

func TestHostOutput(t *testing.T) {
	forms := secretForms([]string{relaySecret})
	n := len(relaySecret)
	for name, c := range map[string]struct {
		in    wire.Output
		going bool
		want  store.HostOutput
	}{
		"whole":              {wire.Output{Head: []byte("a "), Tail: []byte("b")}, false, store.HostOutput{Head: "a b"}},
		"across the halves":  {wire.Output{Head: []byte("a " + relaySecret[:9]), Tail: []byte(relaySecret[9:])}, false, store.HostOutput{Head: "a [REDACTED]"}},
		"half of it, ended":  {wire.Output{Head: []byte("a " + relaySecret[:9])}, false, store.HostOutput{Head: "a " + relaySecret[:9]}},
		"half of it, going":  {wire.Output{Head: []byte("a " + relaySecret[:9])}, true, store.HostOutput{Head: "a [REDACTED]"}},
		"cut inside it":      {wire.Output{Head: []byte("a " + relaySecret[:9]), Tail: []byte(relaySecret[n-8:] + " b"), Cut: 3}, false, store.HostOutput{Head: "a [REDACTED]", Tail: "[REDACTED] b", Cut: 3}},
		"cut, the end going": {wire.Output{Head: []byte("a"), Tail: []byte("b " + relaySecret[:9]), Cut: 3}, true, store.HostOutput{Head: "a", Tail: "b [REDACTED]", Cut: 3}},
		"not text":           {wire.Output{Head: []byte("a\x00b\xff\xfec")}, false, store.HostOutput{Head: "ab\uFFFDc"}},
	} {
		if got := hostOutput(c.in, forms, c.going); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
	if got := hostOutput(wire.Output{Head: []byte("a"), Tail: []byte("b"), Cut: 1}, []secretForm{hideAll}, false); got.Head != redactedMarker || got.Tail != redactedMarker {
		t.Error(got)
	}
}
