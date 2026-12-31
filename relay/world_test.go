package relay

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

const (
	testOrigin = "https://approve.example.com"
	testKey    = "projects/p-1/locations/us-west1/keyRings/relay/cryptoKeys/ca/cryptoKeyVersions/1"
)

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// phone is a passkey of the approval page.
type phone struct {
	id  []byte
	key *ecdsa.PrivateKey
	// What the browser and the phone say, for the tests that change it.
	origin, rp, kind string
	flags            byte
	cross            bool
}

func newPhone(t *testing.T) *phone {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &phone{id: id, key: key, origin: testOrigin, rp: "approve.example.com", kind: "webauthn.get", flags: 0x05}
}

func (p *phone) passkey(t *testing.T) Passkey {
	t.Helper()
	point, err := p.key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: point[1:33], -3: point[33:]})
	if err != nil {
		t.Fatal(err)
	}
	return Passkey{ID: b64(p.id), Key: b64(cose)}
}

// approve signs the terms as the approval page does.
func (p *phone) approve(t *testing.T, terms string) json.RawMessage {
	t.Helper()
	return p.sign(t, wire.Challenge([]byte(terms)))
}

func (p *phone) sign(t *testing.T, challenge []byte) json.RawMessage {
	t.Helper()
	client, _ := json.Marshal(map[string]any{"type": p.kind, "challenge": b64(challenge), "origin": p.origin, "crossOrigin": p.cross})
	rp := sha256.Sum256([]byte(p.rp))
	auth := append(rp[:], p.flags, 0, 0, 0, 0)
	hash := sha256.Sum256(client)
	digest := sha256.Sum256(append(bytes.Clone(auth), hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, p.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{"id": b64(p.id), "rawId": b64(p.id), "type": "public-key",
		"response": map[string]string{"clientDataJSON": b64(client), "authenticatorData": b64(auth), "signature": b64(sig)}})
	return out
}

// cloud is the parts of Google that the relay calls.
type cloud struct {
	*httptest.Server
	t   *testing.T
	key ed25519.PrivateKey

	mu     sync.Mutex
	signed int
	down   bool // the key service refuses
	wrong  bool // it answers with a signature of something else
	logs   []string
	tokens []string // the audiences asked for
}

func newCloud(t *testing.T) *cloud {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &cloud{t: t, key: key}
	mux := http.NewServeMux()
	meta := func(path, text string) {
		mux.HandleFunc("GET /meta/"+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Metadata-Flavor") != "Google" {
				t.Error("no Metadata-Flavor")
			}
			if path == "instance/service-accounts/default/identity" {
				c.mu.Lock()
				c.tokens = append(c.tokens, r.URL.Query().Get("audience"))
				c.mu.Unlock()
			}
			_, _ = w.Write([]byte(text))
		})
	}
	meta("instance/service-accounts/default/identity", "identity-token\n")
	meta("instance/service-accounts/default/token", `{"access_token":"access-token"}`)
	meta("project/project-id", "p-1")
	meta("instance/id", "42")
	meta("instance/zone", "projects/1/zones/us-west1-a")
	signedIn := func(r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-token" {
			t.Error("not signed in at", r.URL.Path)
		}
	}
	mux.HandleFunc("GET /kms/"+testKey+"/publicKey", func(w http.ResponseWriter, r *http.Request) {
		signedIn(r)
		der, _ := x509.MarshalPKIXPublicKey(key.Public())
		_ = json.NewEncoder(w).Encode(map[string]string{"algorithm": "EC_SIGN_ED25519", "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))})
	})
	mux.HandleFunc("POST /kms/", func(w http.ResponseWriter, r *http.Request) {
		signedIn(r)
		var in struct {
			Data []byte `json:"data"`
			CRC  string `json:"dataCrc32c"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.URL.Path != "/kms/"+testKey+":asymmetricSign" || in.CRC == "" {
			t.Error(err, r.URL.Path)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.down {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		c.signed++
		if c.wrong {
			in.Data = append(in.Data, 0)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"signature": ed25519.Sign(key, in.Data)})
	})
	mux.HandleFunc("POST /log", func(w http.ResponseWriter, r *http.Request) {
		signedIn(r)
		var b bytes.Buffer
		_, _ = b.ReadFrom(r.Body)
		c.mu.Lock()
		c.logs = append(c.logs, b.String())
		c.mu.Unlock()
		_, _ = w.Write([]byte("{}"))
	})
	c.Server = httptest.NewServer(mux)
	t.Cleanup(c.Close)
	return c
}

func (c *cloud) google() *google {
	g := newGoogle(testKey)
	g.metadata, g.kms, g.logging = c.URL+"/meta/", c.URL+"/kms/", c.URL+"/log"
	return g
}

func (c *cloud) set(fn func()) { c.mu.Lock(); fn(); c.mu.Unlock() }

func (c *cloud) signatures() int { c.mu.Lock(); defer c.mu.Unlock(); return c.signed }

// boss is the API's end of the connection.
type boss struct {
	*httptest.Server
	t   *testing.T
	in  chan *websocket.Conn
	got chan wire.Message
	ws  *websocket.Conn
	log *lockedBuffer
}

func newBoss(t *testing.T) *boss {
	b := &boss{t: t, in: make(chan *websocket.Conn, 1), got: make(chan wire.Message, 200)}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != socketPath || r.Header.Get("Authorization") != "Bearer identity-token" {
			t.Errorf("%s %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		ws.SetReadLimit(wire.MaxMessage)
		b.in <- ws
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			m, err := wire.Decode(data)
			if err != nil {
				t.Error(err)
				return
			}
			b.got <- m
		}
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *boss) say(m wire.Message) {
	b.t.Helper()
	data, err := wire.Encode(m)
	if err == nil {
		err = b.ws.Write(context.Background(), websocket.MessageText, data)
	}
	if err != nil {
		b.t.Fatal(err)
	}
}

// next is the next message that is not output.
func (b *boss) next(kind string) wire.Message {
	b.t.Helper()
	late := time.After(20 * time.Second)
	for {
		select {
		case m := <-b.got:
			if m.Type == wire.TypeOutput && kind != wire.TypeOutput {
				continue
			}
			// Of the connection before, still in the queue.
			if kind == wire.TypeHello && (m.Type == wire.TypeScreen || m.Type == wire.TypeTyped) {
				continue
			}
			if m.Type != kind {
				b.t.Fatalf("got %+v, want %s\n%s", m, kind, b.log)
			}
			return m
		case <-late:
			b.t.Fatalf("got nothing, want %s", kind)
		}
	}
}

func (b *boss) hello() wire.Hello {
	b.t.Helper()
	select {
	case b.ws = <-b.in:
	case <-time.After(20 * time.Second):
		b.t.Fatal("the relay does not connect")
	}
	return *b.next(wire.TypeHello).Hello
}

// target is the host the tests log in to.
type target struct {
	id      uuid.UUID
	address string
	key     ssh.PublicKey
}

// world is a relay with everything around it.
type world struct {
	t      *testing.T
	phone  *phone
	cloud  *cloud
	boss   *boss
	target target
	file   *File
	state  string
	log    *lockedBuffer
	relay  *Relay
	stop   context.CancelFunc
	done   chan struct{}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuffer) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

// fileFor writes a relay's file for the host.
func fileFor(t *testing.T, p *phone, host target, change func(map[string]any)) (*File, error) {
	t.Helper()
	key := p.passkey(t)
	in := map[string]any{
		"api": "https://api.example.com", "relay_id": uuid.NewString(), "rp_id": "approve.example.com", "origin": testOrigin, "ca_key": testKey, "address": "127.0.0.1",
		"passkeys": []any{map[string]string{"id": key.ID, "key": key.Key}},
		"hosts":    []any{map[string]string{"id": host.id.String(), "name": "web-1", "address": host.address, "host_key": string(ssh.MarshalAuthorizedKey(host.key))}},
	}
	if change != nil {
		change(in)
	}
	data, _ := json.Marshal(in)
	return ParseFile(data)
}

func newWorld(t *testing.T, host func(ca ssh.PublicKey) target) *world {
	t.Helper()
	w := &world{t: t, phone: newPhone(t), cloud: newCloud(t), boss: newBoss(t), state: t.TempDir(), log: &lockedBuffer{}}
	w.boss.log = w.log
	ca, err := ssh.NewPublicKey(w.cloud.key.Public())
	if err != nil {
		t.Fatal(err)
	}
	w.target = host(ca)
	if w.file, err = fileFor(t, w.phone, w.target, nil); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) start() {
	w.t.Helper()
	w.file.API = w.boss.URL
	r, err := newRelay(w.file, w.state, slog.New(slog.NewJSONHandler(w.log, nil)))
	if err != nil {
		w.t.Fatal(err)
	}
	r.google = w.cloud.google()
	ctx, stop := context.WithCancel(context.Background())
	w.relay, w.stop, w.done = r, stop, make(chan struct{})
	go func() { r.run(ctx); close(w.done) }()
	w.t.Cleanup(func() { stop(); <-w.done })
}

// terms are the ones of a new request, with the relay's nonce.
func (w *world) terms(session uuid.UUID) wire.Terms {
	w.t.Helper()
	w.boss.say(wire.Message{Type: wire.TypeNonce, Session: session})
	m := w.boss.next(wire.TypeNonce)
	if m.Session != session {
		w.t.Fatal(m)
	}
	return wire.Terms{V: 1, Relay: w.file.RelayID, Session: session, HostID: w.target.id, Host: "web-1", Address: w.target.address, Minutes: 15,
		Reason: "look at the disk", GrantID: uuid.New(), Agent: "Claude", Code: "ABCD-EFGH", Nonce: m.Nonce}
}

func text(t *testing.T, terms wire.Terms) string {
	t.Helper()
	out, err := terms.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// ask sends an approved request and returns its id.
func (w *world) ask() uuid.UUID {
	w.t.Helper()
	session := uuid.New()
	terms := text(w.t, w.terms(session))
	w.boss.say(wire.Message{Type: wire.TypeOpen, Session: session, Open: &wire.Open{Terms: terms, Answer: w.phone.approve(w.t, terms)}})
	return session
}

func (w *world) open() uuid.UUID {
	w.t.Helper()
	session := w.ask()
	m := w.boss.next(wire.TypeOpened)
	if m.Session != session || m.Passkey != w.file.Passkeys[0].Fingerprint() || time.Until(m.Until) > 15*time.Minute || time.Until(m.Until) < 14*time.Minute {
		w.t.Fatalf("%+v", m)
	}
	return session
}

func (w *world) begin(session uuid.UUID, number int, command string, seconds int) {
	w.boss.say(wire.Message{Type: wire.TypeRun, Session: session, Run: &wire.Run{Number: number, Command: command, Seconds: seconds}})
}

// result is what one command gave: "<exit or how it was stopped>|stdout|stderr".
func (w *world) result() string {
	w.t.Helper()
	r := w.boss.next(wire.TypeResult).Result
	end := r.Stopped
	if r.Exit != nil {
		end = string(rune('0'+*r.Exit%10)) + end
	}
	return end + "|" + string(r.Stdout.Head) + string(r.Stdout.Tail) + "|" + string(r.Stderr.Head)
}

func (w *world) wantRun(session uuid.UUID, number int, command, want string) {
	w.t.Helper()
	w.begin(session, number, command, 60)
	if got := w.result(); got != want {
		w.t.Fatalf("%q gave %q, want %q", command, got, want)
	}
}

func (w *world) ended(session uuid.UUID, reason string) {
	w.t.Helper()
	if m := w.boss.next(wire.TypeEnded); m.Session != session || m.Reason != reason {
		w.t.Fatalf("%+v, want %s", m, reason)
	}
}

func (w *world) failed(session uuid.UUID, reason string) {
	w.t.Helper()
	if m := w.boss.next(wire.TypeFailed); m.Session != session || m.Reason != reason {
		w.t.Fatalf("%+v, want %s (%s)", m, reason, w.log)
	}
}

// oddCommand holds every character that systemd or a shell could take for its
// own.
const oddCommand = `A=1; echo "$A ${A} $(echo sub) %h %% %n" 'it'"'"'s' '$A' \\ "\$A" '${HOME}'; printf '%s\n' "$HOME"`

const oddOutput = "0|1 1 sub %h %% %n it's $A \\ $A ${HOME}\n/root\n|"
