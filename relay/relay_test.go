package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// sudo stands in for sudo and systemd-run: it reads the command line that the
// relay sends as systemd-run does, with $$ for $, and runs the command.
const sudo = `#!/bin/bash
[ "$1 $2" = "-n /usr/bin/systemd-run" ] || exit 97
shift 2
while [ "$1" != "--" ]; do
	case "$1" in RuntimeMaxSec=*) limit=${1#*=} ;; --setenv=*) export "${1#--setenv=}" ;; esac
	shift
done
shift
exec timeout "$limit" "${@//\$\$/\$}"
`

// sshHost is an SSH server that trusts the CA for one host id, as the host
// block sets it up.
type sshHost struct {
	target
	mu    sync.Mutex
	conns []net.Conn
	lines []string
}

func newSSHHost(t *testing.T, ca ssh.PublicKey, principal func(target) string) *sshHost {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte(sudo), 0o755); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	h := &sshHost{target: target{uuid.New(), listener.Addr().String(), hostKey.PublicKey()}}
	checker := ssh.CertChecker{SupportedCriticalOptions: []string{"source-address"}, IsUserAuthority: func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), ca.Marshal()) }}
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		cert, ok := k.(*ssh.Certificate)
		if !ok || cert.CertType != ssh.UserCert || meta.User() != loginUser {
			return nil, errors.New("not a certificate")
		}
		if life := cert.ValidBefore - cert.ValidAfter; life != uint64((certBack+certAhead)/time.Second) || len(cert.Extensions) != 0 || cert.CriticalOptions["source-address"] != "127.0.0.1" {
			t.Errorf("certificate %+v", cert)
		}
		if err := checker.CheckCert(principal(h.target), cert); err != nil {
			return nil, err
		}
		if !checker.IsUserAuthority(cert.SignatureKey) {
			return nil, errors.New("another authority")
		}
		return &ssh.Permissions{CriticalOptions: cert.CriticalOptions}, nil
	}}
	config.AddHostKey(hostKey)
	t.Cleanup(func() { _ = listener.Close(); h.cut() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			h.mu.Lock()
			h.conns = append(h.conns, conn)
			h.mu.Unlock()
			go h.serve(conn, config, bin)
		}
	}()
	return h
}

// cut drops every connection.
func (h *sshHost) cut() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		_ = c.Close()
	}
	h.conns = nil
}

func (h *sshHost) serve(conn net.Conn, config *ssh.ServerConfig, bin string) {
	_, chans, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for in := range chans {
		ch, reqs, err := in.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range reqs {
				if req.Type != "exec" {
					_ = req.Reply(false, nil)
					continue
				}
				_ = req.Reply(true, nil)
				var line struct{ Command string }
				_ = ssh.Unmarshal(req.Payload, &line)
				h.mu.Lock()
				h.lines = append(h.lines, line.Command)
				h.mu.Unlock()
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", line.Command)
				cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
				cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
				cmd.WaitDelay = time.Second
				_ = cmd.Run()
				code := cmd.ProcessState.ExitCode()
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
				_ = ch.Close()
			}
		}()
	}
}

func principalOf(h target) string { return "deploybot-relay-" + h.id.String() }

func newSSHWorld(t *testing.T) (*world, *sshHost) {
	t.Helper()
	var host *sshHost
	w := newWorld(t, func(ca ssh.PublicKey) target { host = newSSHHost(t, ca, principalOf); return host.target })
	return w, host
}

func TestSession(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	hello := w.boss.hello()
	if hello.Relay != w.file.RelayID || hello.Boot == "" || hello.Session != uuid.Nil || len(hello.Hosts) != 1 || hello.Hosts[0].Address != host.address || hello.Hosts[0].Off {
		t.Fatalf("%+v", hello)
	}
	session := w.open()
	w.wantRun(session, 1, "echo out; echo err >&2; exit 3", "3|out\n|err\n")
	w.wantRun(session, 2, oddCommand, oddOutput)
	w.begin(session, 2, "echo again", 60) // a number runs once
	w.begin(session, 3, "sleep 30", 1)
	if got := w.result(); got != "time||" {
		t.Fatal(got)
	}
	// Output comes while the command runs, and its start and end are kept.
	w.begin(session, 4, "echo first; sleep 1.5; head -c 100000 /dev/zero | tr '\\0' x; echo last", 60)
	if out := w.boss.next(wire.TypeOutput).Result; out.Number != 4 || string(out.Stdout.Head) != "first\n" {
		t.Fatalf("%+v", out)
	}
	if out := w.boss.next(wire.TypeResult).Result; len(out.Stdout.Head) != wire.KeepOutput || !strings.HasSuffix(string(out.Stdout.Tail), "xlast\n") || out.Stdout.Cut != 100011-2*wire.KeepOutput {
		t.Fatalf("%d %d", len(out.Stdout.Head), out.Stdout.Cut)
	}
	// One session at a time.
	w.failed(w.ask(), wire.ReasonBusy)
	// The end cuts what runs.
	w.begin(session, 5, "sleep 30", 60)
	time.Sleep(200 * time.Millisecond)
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: uuid.New()}) // another one's
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: session})
	if got := w.result(); got != "session||" {
		t.Fatal(got)
	}
	w.ended(session, wire.ReasonAsked)
	w.begin(session, 6, "echo late", 60)
	w.ended(session, wire.ReasonLost)

	host.mu.Lock()
	lines := strings.Join(host.lines, "\n")
	host.mu.Unlock()
	if !strings.HasPrefix(lines, "sudo -n /usr/bin/systemd-run --quiet --pipe --wait --collect --unit=deploybot-relay-"+session.String()+" -p TimeoutStopSec=2 -p RuntimeMaxSec=") ||
		!strings.Contains(lines, "-p BindsTo=deploybot-relay-"+session.String()+".service -p After=deploybot-relay-"+session.String()+".service -p TimeoutStopSec=2") {
		t.Fatal(lines)
	}
	time.Sleep(100 * time.Millisecond)
	w.cloud.set(func() {
		all := strings.Join(w.cloud.logs, "\n")
		if len(w.cloud.logs) < 3 || strings.Contains(all+w.log.String(), "echo") || !strings.Contains(all, session.String()) || !strings.Contains(all, `"logName":"projects/p-1/logs/deploybot-relay"`) {
			t.Errorf("logs %s", all)
		}
		for i, a := range w.cloud.tokens {
			if !strings.HasPrefix(a, w.boss.URL+socketPath+"?n=") || i > 0 && a == w.cloud.tokens[i-1] {
				t.Errorf("audience %q", a)
			}
		}
	})
}

func TestHostEndsSession(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	session := w.open()
	w.begin(session, 1, "sleep 30", 60)
	time.Sleep(200 * time.Millisecond)
	host.cut()
	if got := w.result(); got != "session||" {
		t.Fatal(got)
	}
	w.ended(session, wire.ReasonLost)
	w.open() // the relay is free again
}

func TestSessionDoesNotOpen(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.cloud.set(func() { w.cloud.down = true })
	w.failed(w.ask(), wire.ReasonKeyService)
	w.cloud.set(func() { w.cloud.down, w.cloud.wrong = false, true })
	w.failed(w.ask(), wire.ReasonKeyService)
	w.cloud.set(func() { w.cloud.wrong = false })
	signed := w.cloud.signatures()

	// Another host key: nothing is signed.
	right := w.file.Hosts[0].key
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	w.relay.mu.Lock()
	w.file.Hosts[0].key, _ = ssh.NewPublicKey(other.Public())
	w.relay.mu.Unlock()
	w.failed(w.ask(), wire.ReasonHostKey)
	if w.cloud.signatures() != signed {
		t.Fatal("signed for a host with another key")
	}
	w.relay.mu.Lock()
	w.file.Hosts[0].key = right
	w.relay.mu.Unlock()
	w.open()

	t.Run("another host's certificate", func(t *testing.T) {
		w := newWorld(t, func(ca ssh.PublicKey) target {
			return newSSHHost(t, ca, func(target) string { return "deploybot-relay-" + uuid.NewString() }).target
		})
		w.start()
		w.boss.hello()
		w.failed(w.ask(), wire.ReasonLogin)
	})
	t.Run("nobody there", func(t *testing.T) {
		w := newWorld(t, func(ca ssh.PublicKey) target {
			l, _ := net.Listen("tcp", "127.0.0.1:0")
			_ = l.Close()
			return target{uuid.New(), l.Addr().String(), host.key}
		})
		w.start()
		w.boss.hello()
		w.failed(w.ask(), wire.ReasonUnreachable)
	})
	t.Run("ended while it opens", func(t *testing.T) {
		reached := make(chan struct{}, 2)
		w := newWorld(t, func(ca ssh.PublicKey) target {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			go func() { // a host that takes the connection and says nothing
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					defer c.Close()
					reached <- struct{}{}
				}
			}()
			return target{uuid.New(), l.Addr().String(), host.key}
		})
		w.start()
		w.boss.hello()
		session := w.ask()
		<-reached
		w.begin(session, 1, "echo early", 60)
		w.ended(session, wire.ReasonLost)
		at := time.Now()
		w.boss.say(wire.Message{Type: wire.TypeEnd, Session: session})
		w.failed(session, wire.ReasonUnreachable)
		if took := time.Since(at); took > 2*time.Second {
			t.Fatal("it went on opening for", took)
		}
	})
}

// TestApproval: every way in which an approval does not hold (acceptance 2).
func TestApproval(t *testing.T) {
	w := newWorld(t, func(ca ssh.PublicKey) target { return target{uuid.New(), "203.0.113.7:22", ca} })
	now := time.Now()
	session := uuid.New()
	for name, c := range map[string]struct {
		terms func(*wire.Terms)        // changed before the person signs
		text  func(string) string      // changed after it
		phone func(*phone)             // what the browser or the phone says
		at    time.Duration            // when the answer comes
		other func(*wire.Open, *phone) // anything else
		want  string
	}{
		"good":                      {},
		"another host":              {terms: func(t *wire.Terms) { t.HostID = uuid.New() }, want: "not in the relay's file"},
		"another relay":             {terms: func(t *wire.Terms) { t.Relay = uuid.New() }, want: "another relay"},
		"another request":           {terms: func(t *wire.Terms) { t.Session = uuid.New() }, want: "nonce"},
		"another name":              {terms: func(t *wire.Terms) { t.Host = "web-2" }, want: "differs"},
		"another address":           {terms: func(t *wire.Terms) { t.Address = "203.0.113.8:22" }, want: "differs"},
		"a nonce of its own":        {terms: func(t *wire.Terms) { t.Nonce = strings.Repeat("a", 43) }, want: "nonce"},
		"an old nonce":              {at: nonceTTL, want: "nonce"},
		"another length afterwards": {text: func(s string) string { return strings.Replace(s, `"minutes":15`, `"minutes":120`, 1) }, want: "does not hold"},
		"another reason afterwards": {text: func(s string) string { return strings.Replace(s, "look", "peek", 1) }, want: "does not hold"},
		"too long":                  {text: func(s string) string { return strings.Replace(s, `"minutes":15`, `"minutes":121`, 1) }, want: "minutes"},
		"a space":                   {text: func(s string) string { return s + " " }, want: "one form"},
		"a field twice":             {text: func(s string) string { return strings.Replace(s, `{"v":1,`, `{"v":1,"v":1,`, 1) }, want: "one form"},
		"a field more":              {text: func(s string) string { return strings.Replace(s, `{"v":1,`, `{"v":1,"x":1,`, 1) }, want: "one form"},
		"from the console":          {phone: func(p *phone) { p.origin = "https://console.example.com" }, want: "does not hold"},
		"for another address":       {phone: func(p *phone) { p.rp = "example.com" }, want: "does not hold"},
		"in a frame":                {phone: func(p *phone) { p.cross = true }, want: "does not hold"},
		"another type":              {phone: func(p *phone) { p.kind = "webauthn.create" }, want: "does not hold"},
		"nobody present":            {phone: func(p *phone) { p.flags = 0x04 }, want: "does not hold"},
		"nobody verified":           {phone: func(p *phone) { p.flags = 0x01 }, want: "does not hold"},
		"another phone":             {phone: func(p *phone) { *p = *newPhone(t) }, want: "not in the relay's file"},
		"another phone, same id":    {phone: func(p *phone) { p.key = newPhone(t).key }, want: "does not hold"},
		"without the label": {other: func(o *wire.Open, p *phone) {
			o.Answer = p.sign(t, []byte(o.Terms))
		}, want: "does not hold"},
		"no answer": {other: func(o *wire.Open, _ *phone) { o.Answer = json.RawMessage(`{}`) }, want: "cannot be read"},
	} {
		n := nonces{}
		terms := wire.Terms{V: 1, Relay: w.file.RelayID, Session: session, HostID: w.target.id, Host: "web-1", Address: w.target.address, Minutes: 15,
			Reason: "look at the disk", GrantID: uuid.New(), Agent: "Claude", Code: "ABCD", Nonce: n.make(session, now)}
		if c.terms != nil {
			c.terms(&terms)
		}
		p := *w.phone
		if c.phone != nil {
			c.phone(&p)
		}
		signed := text(t, terms)
		in := wire.Open{Terms: signed, Answer: p.approve(t, signed)}
		if c.text != nil {
			in.Terms = c.text(in.Terms)
		}
		if c.other != nil {
			c.other(&in, &p)
		}
		got, err := w.file.approve(n, session, in, now.Add(c.at))
		if c.want == "" {
			if err != nil || got.host.Name != "web-1" || got.passkey != w.file.Passkeys[0].Fingerprint() {
				t.Errorf("%s: %+v %v", name, got, err)
			}
			if _, err := w.file.approve(n, session, in, now); err == nil {
				t.Error("the same approval opened twice")
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestNonces(t *testing.T) {
	n, now, id := nonces{}, time.Now(), uuid.New()
	first := n.make(id, now)
	second := n.make(id, now)
	if first == second || len(second) != wire.NonceLen || n.take(id, first, now) {
		t.Fatal("an earlier nonce of the request still counts")
	}
	if n.take(id, second, now) {
		t.Fatal("a nonce outlived a wrong try")
	}
	for i := range 3 * maxNonces {
		n.make(uuid.New(), now.Add(time.Duration(i)*time.Second))
	}
	if len(n) != maxNonces {
		t.Fatal(len(n))
	}
}

func TestTurnOff(t *testing.T) {
	w, host := newSSHWorld(t)
	w.start()
	w.boss.hello()
	session := w.open()
	w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: uuid.New()}) // not in the file: nothing to remember
	w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: host.id})
	w.ended(session, wire.ReasonHostOff)
	if off := w.relay.off; len(off) != 1 || off[0] != host.id {
		t.Fatal(off)
	}
	w.failed(w.ask(), wire.ReasonHostOff)
	w.stop()
	<-w.done
	// It stays off after a restart, until the file is another one.
	w.start()
	if hello := w.boss.hello(); !hello.Hosts[0].Off {
		t.Fatal("on again after a restart")
	}
	w.failed(w.ask(), wire.ReasonHostOff)
	w.stop()
	<-w.done
	w.file.sum = "another file"
	w.start()
	if hello := w.boss.hello(); hello.Hosts[0].Off {
		t.Fatal("off with a new file")
	}
	w.stop()
	<-w.done
	if err := os.WriteFile(filepath.Join(w.state, "off.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newRelay(w.file, w.state, w.relay.log); err == nil {
		t.Fatal("started without knowing which hosts are off")
	}
}

func TestReconnect(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	boot := w.boss.hello().Boot
	session := w.open()
	w.begin(session, 1, "sleep 0.5; echo done", 60)
	time.Sleep(100 * time.Millisecond)
	_ = w.boss.ws.CloseNow()
	time.Sleep(600 * time.Millisecond) // the command ends while nobody listens
	hello := w.boss.hello()
	if hello.Session != session || hello.Boot != boot {
		t.Fatalf("%+v", hello)
	}
	w.boss.next(wire.TypeOpened)
	if got := w.result(); got != "0|done\n|" {
		t.Fatal(got)
	}
	w.wantRun(session, 2, "echo on", "0|on\n|")
}

// TestStep: a session ends 30 seconds after the API is gone, and an idle
// server goes off after an hour.
func TestStep(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.open()
	r := w.relay
	off := 0
	r.mu.Lock()
	r.powerOff = func() error { off++; return nil }
	r.mu.Unlock()
	now := time.Now()
	if r.step(now.Add(2 * time.Hour)) {
		t.Fatal("the server goes off under a session")
	}
	r.mu.Lock()
	conn := r.conn
	r.conn, r.lost = nil, now
	r.mu.Unlock()
	r.step(now.Add(lostAfter - time.Second))
	r.mu.Lock()
	if r.cur == nil || r.cur.why != "" {
		t.Error("ended too soon")
	}
	r.mu.Unlock()
	r.step(now.Add(lostAfter))
	r.settle(5 * time.Second)
	r.mu.Lock()
	if r.cur != nil {
		t.Error("the session outlives the API")
	}
	r.conn = conn
	r.used, r.started = now, now
	r.mu.Unlock()
	if r.step(now.Add(idleOff - time.Minute)) {
		t.Error("off too soon")
	}
	if !r.step(now.Add(idleOff)) {
		t.Error("stays on")
	}
	r.mu.Lock()
	r.started = now.Add(idleOff)
	r.mu.Unlock()
	if r.step(now.Add(idleOff + wakeFor - time.Second)) {
		t.Error("off right after the start")
	}

	// An approval that begins keeps the server on for a while, not for an hour.
	for _, c := range []struct{ idle, more time.Duration }{
		{idleOff - time.Minute, nonceStay},
		{time.Minute, idleOff - time.Minute},
	} {
		now := time.Now()
		r.mu.Lock()
		r.used, r.started = now.Add(-c.idle), now.Add(-idleOff)
		r.mu.Unlock()
		r.handle(wire.Message{Type: wire.TypeNonce, Session: uuid.New()})
		if r.step(now.Add(c.more - time.Second)) {
			t.Errorf("idle for %s: off too soon", c.idle)
		}
		if !r.step(now.Add(c.more + time.Second)) {
			t.Errorf("idle for %s: stays on", c.idle)
		}
	}
}

func TestFile(t *testing.T) {
	p := newPhone(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	pub, _ := ssh.NewPublicKey(key.Public())
	host := target{uuid.New(), "203.0.113.7:22", pub}
	f, err := fileFor(t, p, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	f.describe(&out)
	for _, want := range []string{f.Passkeys[0].Fingerprint(), ssh.FingerprintSHA256(pub), testKey, "web-1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("check does not show %q:\n%s", want, out.String())
		}
	}
	first := func(in map[string]any, list string) map[string]string { return in[list].([]any)[0].(map[string]string) }
	for name, change := range map[string]func(map[string]any){
		"api":                 func(in map[string]any) { in["api"] = "http://api.example.com" },
		"api with a path":     func(in map[string]any) { in["api"] = "https://api.example.com/" },
		"another rp_id":       func(in map[string]any) { in["rp_id"] = "example.com" },
		"no passkey":          func(in map[string]any) { in["passkeys"] = []any{} },
		"a bad passkey":       func(in map[string]any) { first(in, "passkeys")["key"] = "AAAA" },
		"no host":             func(in map[string]any) { in["hosts"] = []any{} },
		"a host twice":        func(in map[string]any) { h := in["hosts"].([]any); in["hosts"] = append(h, h[0]) },
		"a name for address":  func(in map[string]any) { first(in, "hosts")["address"] = "web-1.example.com:22" },
		"no host key":         func(in map[string]any) { first(in, "hosts")["host_key"] = "" },
		"another key service": func(in map[string]any) { in["ca_key"] = "https://example.com" },
		"an unknown field":    func(in map[string]any) { in["passkey"] = "x" },
		"no relay id":         func(in map[string]any) { delete(in, "relay_id") },
	} {
		if _, err := fileFor(t, p, host, change); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	path := filepath.Join(t.TempDir(), "relay.json")
	var stdout, stderr bytes.Buffer
	if code := Main(context.Background(), []string{"check", "-file", path}, &stdout, &stderr); code != 1 || stderr.Len() == 0 {
		t.Fatal(code, stderr.String())
	}
	if code := Main(context.Background(), []string{"version"}, &stdout, &stderr); code != 0 || stdout.String() != "dev\n" {
		t.Fatal(code, stdout.String())
	}
}
