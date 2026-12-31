package relay

import (
	"context"
	"encoding/json"
	"io"
	"os"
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

// newCommandWorld is a relay whose one host is Deploybot's own server: its
// login starts the real program, with a stand-in for systemd.
func newCommandWorld(t *testing.T) (*world, *sshHost, *ownWorld) {
	t.Helper()
	w, host := newSSHWorld(t)
	own := newOwnWorld(t)
	own.phone, own.host, own.o.now = w.phone, host.id, time.Now
	own.settings(nil)
	host.forced = own.o.serve
	w.file.Hosts[0].Only = wire.OnlyCommand
	return w, host, own
}

func (w *world) command(change func(*wire.Command)) (uuid.UUID, wire.Open) {
	w.t.Helper()
	id := uuid.New()
	base := w.terms(id)
	terms := ownTerms(w.target.id, time.Now())
	terms.Relay, terms.Request, terms.Host, terms.Address, terms.Nonce = base.Relay, id, base.Host, base.Address, base.Nonce
	if change != nil {
		change(&terms)
	}
	return id, approval(w.t, w.phone, terms)
}

func (w *world) handOver(change func(*wire.Command)) uuid.UUID {
	w.t.Helper()
	id, open := w.command(change)
	w.boss.say(wire.Message{Type: wire.TypeCommand, Session: id, Open: &open})
	return id
}

// free waits until the relay takes something new.
func (w *world) free() {
	w.t.Helper()
	w.relay.settle(5 * time.Second)
	w.relay.mu.Lock()
	defer w.relay.mu.Unlock()
	if w.relay.cur != nil {
		w.t.Fatal("the relay is still busy")
	}
}

// idle waits until the host's program of the refusal before has ended: it says
// no before it lets go of its lock.
func (w *ownWorld) idle(t *testing.T) {
	t.Helper()
	lock, err := os.OpenFile(filepath.Join(w.o.state, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	for late := time.Now().Add(5 * time.Second); syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil; time.Sleep(time.Millisecond) {
		if time.Now().After(late) {
			t.Fatal("the host's program goes on")
		}
	}
}

func TestCommandOnce(t *testing.T) {
	w, _, own := newCommandWorld(t)
	two := 2
	own.does = func(_ context.Context, stdout, stderr io.Writer) (wire.Result, error) {
		_, _ = io.WriteString(stdout, "it is very-secret-password\n")
		_, _ = io.WriteString(stderr, "oh\n")
		own.write("guard", "changed")
		return wire.Result{Exit: &two}, nil
	}
	w.start()
	hello := w.boss.hello()
	if strings.Join(hello.Can, " ") != "turn_on command terminal" || hello.Hosts[0].Only != wire.OnlyCommand {
		t.Fatalf("%+v", hello)
	}
	id, open := w.command(nil)
	w.boss.say(wire.Message{Type: wire.TypeCommand, Session: id, Open: &open})
	if m := w.boss.next(wire.TypeOpened); m.Session != id || m.Passkey != w.file.Passkeys[0].Fingerprint() {
		t.Fatalf("%+v", m)
	}
	check := func(m wire.Message) {
		t.Helper()
		if m.Session != id || *m.Result.Exit != 2 || string(m.Result.Stdout.Head) != "it is [HIDDEN]\n" || string(m.Result.Stderr.Head) != "oh\n" || len(m.Changed) != 1 || m.Changed[0] != own.path("guard") {
			t.Fatalf("%+v", m)
		}
	}
	check(w.boss.next(wire.TypeResult))
	// Until the API says that it has the result, nothing new starts, and the
	// result comes again after a loss of the connection.
	w.failed(w.handOver(nil), wire.ReasonBusy)
	_ = w.boss.ws.CloseNow()
	if hello := w.boss.hello(); hello.Session != id {
		t.Fatalf("%+v", hello)
	}
	w.boss.next(wire.TypeOpened)
	check(w.boss.next(wire.TypeResult))
	// It takes no second command.
	w.begin(id, 5, "echo more", 60)
	w.ended(id, wire.ReasonLost)
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: id})
	w.free()
	// The same approval again: the nonce is spent.
	w.boss.say(wire.Message{Type: wire.TypeCommand, Session: id, Open: &open})
	w.failed(id, wire.ReasonRefused)
	if len(own.runs) != 1 {
		t.Errorf("%d runs", len(own.runs))
	}
	w.cloud.set(func() {
		all := strings.Join(w.cloud.logs, "\n")
		if !strings.Contains(all, "command handed over") || !strings.Contains(all, id.String()) || strings.Contains(all+w.log.String(), "df -h") || strings.Contains(all+w.log.String(), "HIDDEN") {
			t.Error(all)
		}
	})
}

func TestCommandRefused(t *testing.T) {
	w, host, own := newCommandWorld(t)
	w.start()
	w.boss.hello()
	for name, change := range map[string]func(*wire.Command){
		"another relay":  func(c *wire.Command) { c.Relay = uuid.New() },
		"another host":   func(c *wire.Command) { c.HostID = uuid.New() },
		"another name":   func(c *wire.Command) { c.Host = "web-2" },
		"another place":  func(c *wire.Command) { c.Address = "192.0.2.1:22" },
		"another nonce":  func(c *wire.Command) { c.Nonce = strings.Repeat("b", wire.NonceLen) },
		"ended":          func(c *wire.Command) { c.Ends = wire.CommandTime(time.Now().Add(-time.Second)) },
		"ends too late":  func(c *wire.Command) { c.Ends = wire.CommandTime(time.Now().Add(wire.MaxCommandAhead + time.Minute)) },
		"another ticket": func(c *wire.Command) { c.Request = uuid.New() },
	} {
		t.Run(name, func(t *testing.T) { w.failed(w.handOver(change), wire.ReasonRefused) })
	}
	// A changed letter, and approvals of the other kind, either way round.
	id, open := w.command(nil)
	open.Terms = strings.Replace(open.Terms, "df -h", "df -H", 1)
	w.boss.say(wire.Message{Type: wire.TypeCommand, Session: id, Open: &open})
	w.failed(id, wire.ReasonRefused)
	id, open = w.command(nil)
	w.boss.say(wire.Message{Type: wire.TypeOpen, Session: id, Open: &open})
	w.failed(id, wire.ReasonRefused)
	w.failed(w.ask(), wire.ReasonRefused) // a session on this host
	// Nothing of it reached the host.
	host.mu.Lock()
	if len(host.lines) != 0 || w.cloud.signatures() != 0 {
		t.Error(host.lines, w.cloud.signatures())
	}
	host.mu.Unlock()
	// What the host itself refuses.
	own.o.now = func() time.Time { return time.Now().Add(time.Hour) }
	w.failed(w.handOver(nil), wire.ReasonRefused)
	own.o.now = time.Now
	own.does = func(context.Context, io.Writer, io.Writer) (wire.Result, error) {
		return wire.Result{}, io.ErrUnexpectedEOF
	}
	own.idle(t)
	id = w.handOver(nil)
	w.boss.next(wire.TypeOpened)
	w.failed(id, wire.ReasonNoStart)
	own.idle(t)
	own.write("own.json", "{}")
	w.failed(w.handOver(nil), wire.ReasonHostFile)
	// A host that is turned off, and one that takes sessions.
	w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: host.id})
	w.failed(w.handOver(nil), wire.ReasonHostOff)
}

func TestCommandNeedsItsHost(t *testing.T) {
	w, _ := newSSHWorld(t)
	w.start()
	w.boss.hello()
	w.failed(w.handOver(nil), wire.ReasonRefused)
}

// An end that is not the command's own: the host stops it, and the API hears
// that it may have run.
func TestCommandLost(t *testing.T) {
	for name, c := range map[string]struct {
		cut  func(w *world, host *sshHost, id uuid.UUID)
		want string
	}{
		"the API ends it": {func(w *world, _ *sshHost, id uuid.UUID) { w.boss.say(wire.Message{Type: wire.TypeEnd, Session: id}) }, wire.ReasonAsked},
		"the host is turned off": {func(w *world, h *sshHost, _ uuid.UUID) {
			w.boss.say(wire.Message{Type: wire.TypeHostOff, HostID: h.id})
		}, wire.ReasonHostOff},
		"the connection goes": {func(_ *world, h *sshHost, _ uuid.UUID) { h.cut() }, wire.ReasonLost},
	} {
		t.Run(name, func(t *testing.T) {
			w, host, own := newCommandWorld(t)
			// An answer that still comes in time is passed on as a result, so this
			// host answers too late.
			stopped, late := make(chan struct{}), make(chan struct{})
			answer := sync.OnceFunc(func() { close(late) })
			defer answer()
			own.does = func(ctx context.Context, _, _ io.Writer) (wire.Result, error) {
				<-ctx.Done()
				close(stopped)
				<-late
				return wire.Result{Stopped: wire.StoppedSession}, nil
			}
			w.start()
			w.boss.hello()
			id := w.handOver(nil)
			w.boss.next(wire.TypeOpened)
			c.cut(w, host, id)
			w.ended(id, c.want)
			answer()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Error("the command goes on")
			}
			w.free()
		})
	}
}

// TestCommandNotIdle: the server does not restart under a command, however
// long it takes, and may an hour after its end.
func TestCommandNotIdle(t *testing.T) {
	w, _, own := newCommandWorld(t)
	started, finish := make(chan struct{}), make(chan struct{})
	own.does = func(context.Context, io.Writer, io.Writer) (wire.Result, error) {
		close(started)
		<-finish
		return wire.Result{Exit: new(int)}, nil
	}
	w.start()
	w.boss.hello()
	r := w.relay
	r.mu.Lock()
	r.powerOff = func() error { return nil }
	r.mu.Unlock()
	id := w.handOver(nil)
	<-started
	later := time.Now().Add(24 * time.Hour)
	if r.step(later) {
		t.Error("the server may restart under a command")
	}
	close(finish)
	w.boss.next(wire.TypeOpened)
	w.boss.next(wire.TypeResult)
	w.boss.say(wire.Message{Type: wire.TypeEnd, Session: id}) // the API has it
	w.free()
	now := time.Now()
	if r.step(now.Add(idleOff - time.Minute)) {
		t.Error("idle too soon after a command")
	}
	if !r.step(now.Add(idleOff + time.Minute)) {
		t.Error("never idle after a command")
	}
}

// A host that takes the approval and says nothing: nobody knows.
func TestCommandSilentHost(t *testing.T) {
	w, host, _ := newCommandWorld(t)
	host.forced = func(_ context.Context, stdin io.Reader, _, _ io.Writer) int { return 0 }
	w.start()
	w.boss.hello()
	w.ended(w.handOver(nil), wire.ReasonLost)
	host.mu.Lock()
	host.forced = func(_ context.Context, _ io.Reader, stdout, _ io.Writer) int {
		_ = json.NewEncoder(stdout).Encode(wire.HostAnswer{Refused: "words of its own"})
		return 1
	}
	host.mu.Unlock()
	w.failed(w.handOver(nil), wire.ReasonRefused)
}

func TestFileOnly(t *testing.T) {
	host := target{uuid.New(), "192.0.2.1:22", testHostKey(t)}
	for only, ok := range map[string]bool{"": true, "command": true, "session": false} {
		f, err := fileFor(t, newPhone(t), host, func(in map[string]any) { in["hosts"].([]any)[0].(map[string]string)["only"] = only })
		if (err == nil) != ok || ok && f.Hosts[0].Only != only {
			t.Errorf("%q: %v", only, err)
		}
	}
}

func testHostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	key, err := ssh.NewPublicKey(newCloud(t).key.Public())
	if err != nil {
		t.Fatal(err)
	}
	return key
}
