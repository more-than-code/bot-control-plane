package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// ownFixture is a relayFixture whose host runs Deploybot itself.
type ownFixture struct {
	*relayFixture
	relay uuid.UUID
}

func newOwnFixture(t *testing.T) *ownFixture {
	f := newRelayFixture(t)
	f.srv.ServerHostID = f.sc.host.ID
	return &ownFixture{f, f.put("")}
}

func (f *ownFixture) hello() *wire.Hello {
	h := f.relayFixture.hello(f.relay, "boot")
	h.Can, h.Hosts[0].Only = []string{wire.CanTurnOn, wire.CanCommand}, wire.OnlyCommand
	return h
}

func (f *ownFixture) ask(command string) askedSession {
	f.t.Helper()
	body, _ := json.Marshal(map[string]any{"reason": "look at the disk", "command": command, "network": true, "timeout_seconds": 90})
	got := f.want(f.agent, http.MethodPost, f.hostPath("/command-requests"), string(body), 201, "ok")
	id := got["request_id"].(string)
	if got["url"] != testConsoleOrigin+"/host-command/"+id || got["code"] == "" || got["timeout_seconds"] != 90.0 {
		f.t.Fatal(got)
	}
	return askedSession{"/v1/host-commands/" + id, got["session_key"].(string)}
}

// approve hands the command to the relay and returns its id.
func (f *ownFixture) approve(r *fakeRelay, a askedSession) uuid.UUID {
	f.t.Helper()
	terms := f.terms(a)
	if got := f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 202, "ok"); got["state"] != "running" {
		f.t.Fatal(got)
	}
	m := r.next(wire.TypeCommand)
	if m.Open.Terms != terms || string(m.Open.Answer) != `{"id":"x"}` {
		f.t.Fatalf("%+v", m.Open)
	}
	return m.Session
}

func (f *ownFixture) page(a askedSession) map[string]any {
	f.t.Helper()
	return f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok")
}

func (f *ownFixture) reachesState(a askedSession, state string) map[string]any {
	f.t.Helper()
	var got map[string]any
	eventually(f.t, "state "+state, func() bool { got = f.page(a); return got["state"] == state })
	return got
}

// read is what the agent gets with its key.
func (f *ownFixture) read(a askedSession) map[string]any {
	f.t.Helper()
	return f.want(f.agent, http.MethodGet, a.path, "", 200, "ok", sessionKeyHeader, a.key)
}

func (f *ownFixture) send(a askedSession, id uuid.UUID, hash, forHash string, status int, code string) map[string]any {
	f.t.Helper()
	answer := promptAnswer(f.t, f.world, f.tok, f.phone, "send_host_command", id.String()+"/"+forHash)
	return f.want(f.tok, http.MethodPost, a.path+"/send", `{"output_hash":"`+hash+`","credential":`+answer+`}`, status, code)
}

func result(exit int, stdout string) *wire.Result {
	return &wire.Result{Stdout: wire.Output{Head: []byte(stdout)}, Exit: &exit}
}

func TestOwnCommand(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	const command = "df -h /\necho \"<&>\"\tdone"
	a := f.ask(command)
	if got := f.page(a); got["command"] != command || got["state"] != "pending" || got["blocked"] != "" || got["result"] != nil || got["network"] != true ||
		got["reason"] != "look at the disk" || got["client"].(map[string]any)["name"] != "Claude" {
		t.Fatal(got)
	}
	terms, err := wire.ParseCommand([]byte(f.terms(a)))
	if err != nil {
		t.Fatal(err)
	}
	if terms.Command != command || terms.Seconds != 90 || !terms.Internet || terms.Relay != f.relay || terms.HostID != f.sc.host.ID || terms.GrantID != f.grant || terms.Agent != "Claude" ||
		terms.CanStart(f.srv.Now()) != nil || terms.CanStart(f.srv.Now().Add(-time.Minute)) != nil {
		t.Fatalf("%+v", terms)
	}
	id := f.approve(r, a)
	if id != terms.Request {
		t.Fatal("the message names another request than the terms")
	}
	waits := text(t, f.read(a))
	if !strings.Contains(waits, `"state":"waiting"`) {
		t.Fatal(waits)
	}
	r.say(wire.Message{Type: wire.TypeOpened, Session: id, Until: f.srv.Now().Add(time.Minute), Passkey: "SHA256:abc"})
	eventually(t, "it started", func() bool { return f.page(a)["started_at"] != nil })
	if got := text(t, f.read(a)); got != waits {
		t.Fatalf("the agent sees that it started: %s", got)
	}
	// The result: a saved secret, hidden characters and bytes that are no text.
	r.say(wire.Message{Type: wire.TypeResult, Session: id, Changed: []string{"/etc/passwd", "a\x1bb"}, Result: &wire.Result{
		Stdout: wire.Output{Head: []byte("a " + relaySecret + " \x1b[2J\u202eb\u200bc\r\n\t<d>\x9b\xff é"), Tail: []byte("hunter2 end"), Cut: 7}, Stderr: wire.Output{Head: []byte("no\n")}, Exit: new(3),
	}})
	if m := r.next(wire.TypeEnd); m.Session != id {
		t.Fatal("the relay does not hear that the result is stored")
	}
	held := f.reachesState(a, "held")
	want := `{"ended":"exit","exit_code":3,"stderr":{"cut":0,"head":"no\n","tail":""},"stdout":{"cut":7,` +
		`"head":"a [REDACTED] ⟨U+001B⟩[2J⟨U+202E⟩b⟨U+200B⟩c⟨U+000D⟩\n\t<d>⟨x9B⟩⟨xFF⟩ é","tail":"hunter2 end"}}`
	seen := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(text(t, held["result"]))
	if strings.Replace(seen, "[REDACTED] end", "hunter2 end", 1) != want {
		t.Fatalf("got  %s\nwant %s", seen, want)
	}
	if text(t, held["changed"]) != `["/etc/passwd","a⟨U+001B⟩b"]` || held["delete_at"] == nil {
		t.Fatal(held)
	}
	if got := text(t, f.read(a)); got != waits {
		t.Fatalf("the agent sees that it ended: %s", got)
	}
	f.want(f.agent, http.MethodPost, f.hostPath("/command-requests"), `{"reason":"r","command":"id"}`, 409, "conflict") // not decided yet

	// Sending: only with a passkey for this very output.
	hash := held["output_hash"].(string)
	other := strings.Repeat("0", 64)
	f.want(f.tok, http.MethodPost, a.path+"/send", `{"output_hash":"`+hash+`"}`, 403, "step_up_required")
	f.want(f.tok, http.MethodPost, a.path+"/send", `{"output_hash":"`+other+`"}`, 409, "conflict")
	f.send(a, id, hash, other, 403, "forbidden")
	f.send(a, uuid.New(), hash, hash, 403, "forbidden")
	if f.page(a)["state"] != "held" {
		t.Fatal("sent without its passkey")
	}
	if got := f.send(a, id, hash, hash, 200, "ok"); got["state"] != "sent" {
		t.Fatal(got)
	}
	got := f.read(a)
	if got["state"] != "sent" || text(t, got["result"]) != text(t, held["result"]) {
		t.Fatalf("the agent gets something else than the person saw: %v", got)
	}
	if strings.Contains(text(t, got), "/etc/passwd") {
		t.Fatal("the agent gets the changed files")
	}
	// Only with its key.
	if got := f.want(f.agent, http.MethodGet, a.path, "", 200, "ok"); got["result"] != nil {
		t.Fatal(got)
	}
	f.want(f.agent, http.MethodGet, a.path, "", 403, "forbidden", sessionKeyHeader, "x")
	f.want(f.tok, http.MethodPost, a.path+"/delete", "", 409, "conflict")

	// The host's page lists it, without any text of it.
	access := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")
	if list := access["commands"].([]any); access["one_command"] != true || len(list) != 1 || strings.Contains(text(t, list), "df -h") || access["last_login_at"] == nil ||
		!strings.Contains(access["removal"].(string), "own-server") {
		t.Fatal(access)
	}
	for action, n := range map[string]int{audit.ActionHostCmdAsk: 1, audit.ActionHostCmdYes: 1, audit.ActionHostCmdRun: 2, audit.ActionHostCmdSend: 1, audit.ActionHostCmdDelete: 0} {
		if got := f.audited(action); got != n {
			t.Errorf("%s: %d rows, want %d", action, got, n)
		}
	}
	// It is forgotten like the outputs of sessions.
	f.later(f.srv.HostSessions.CommandsKeep + time.Minute)
	f.srv.SweepHostCommands(context.Background())
	if got := f.read(a); got["state"] != "sent" || got["result"] != nil {
		t.Fatal(got)
	}
	if got := f.page(a); got["command"] != nil || got["result"] != nil {
		t.Fatal(got)
	}
}

func TestOwnCommandDelete(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	for name, forget := range map[string]func(a askedSession){
		"by the person": func(a askedSession) { f.want(f.tok, http.MethodPost, a.path+"/delete", "", 200, "ok") },
		"after its time": func(a askedSession) {
			f.later(f.srv.HostSessions.Held - time.Second)
			f.srv.SweepHostSessions(context.Background())
			if f.page(a)["state"] != "held" {
				t.Fatal("deleted too early")
			}
			f.later(time.Second)
			f.srv.SweepHostSessions(context.Background())
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := f.ask("id")
			id := f.approve(r, a)
			r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "root"), Changed: []string{"/etc/passwd"}})
			r.next(wire.TypeEnd)
			hash := f.reachesState(a, "held")["output_hash"].(string)
			forget(a)
			got := f.read(a)
			if got["state"] != "deleted" || got["result"] != nil {
				t.Fatal(got)
			}
			if got := f.page(a); got["result"] != nil || got["output_hash"] != "" || got["command"] != "id" || text(t, got["changed"]) != `["/etc/passwd"]` {
				t.Fatal(got)
			}
			f.want(f.tok, http.MethodPost, a.path+"/send", `{"output_hash":"`+hash+`"}`, 409, "conflict")
			// A result that the relay says again changes nothing.
			r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "root")})
			if got := f.read(a); got["state"] != "deleted" {
				t.Fatal(got)
			}
		})
	}
	if n := f.audited(audit.ActionHostCmdDelete); n != 2 {
		t.Fatal(n)
	}
}

// Whatever ends a command without its result, it may have run, unless the host
// or the relay says that it never started.
func TestOwnCommandEnds(t *testing.T) {
	for name, c := range map[string]struct {
		end   func(f *ownFixture, r *fakeRelay, id uuid.UUID)
		state string
	}{
		"used before": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			r.say(wire.Message{Type: wire.TypeFailed, Session: id, Reason: wire.ReasonUsed})
		}, "failed"},
		"lost": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			r.say(wire.Message{Type: wire.TypeEnded, Session: id, Reason: wire.ReasonLost})
		}, "unknown"},
		"no answer": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			f.later(90*time.Second + ownCommandAnswerWait)
			f.srv.SweepHostSessions(context.Background())
			if f.undecided(id) != store.OwnCommandRunning {
				f.t.Fatal("given up too early")
			}
			f.later(time.Second)
			f.srv.SweepHostSessions(context.Background())
			r.next(wire.TypeEnd)
		}, "unknown"},
		"the relay is gone": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			_ = r.ws.CloseNow()
			eventually(f.t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
			f.later(relayLostAfter)
			f.srv.SweepHostSessions(context.Background())
			if f.undecided(id) != store.OwnCommandRunning {
				f.t.Fatal("given up too early")
			}
			f.later(time.Second)
			f.srv.SweepHostSessions(context.Background())
		}, "unknown"},
		"turned off": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) { f.turnOff(); r.next(wire.TypeEnd) }, "unknown"},
		"another run of the relay": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			_ = r.ws.CloseNow()
			eventually(f.t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
			f.connectRelay(f.hello())
		}, "unknown"},
		"the agent's connection is removed": {func(f *ownFixture, r *fakeRelay, id uuid.UUID) {
			f.want(f.tok, http.MethodDelete, "/v1/me/grants/"+f.grant.String(), "", 200, "ok")
			r.next(wire.TypeEnd)
		}, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newOwnFixture(t)
			r := f.connectRelay(f.hello())
			a := f.ask("df -h")
			id := f.approve(r, a)
			c.end(f, r, id)
			got := f.reachesState(a, c.state)
			if c.state == "failed" {
				if got["failure"] != wire.ReasonUsed || got["result"] != nil {
					t.Fatal(got)
				}
				if got := f.read(a); got["state"] != "failed" {
					t.Fatal(got)
				}
				f.ask("id") // nothing to decide about
				return
			}
			if got["result"].(map[string]any)["ended"] != "unknown" {
				t.Fatal(got)
			}
			if f.undecided(id) != store.OwnCommandUnknown {
				t.Fatal("decided")
			}
			if name == "lost" {
				if got := f.read(a); got["state"] != "waiting" || got["result"] != nil {
					t.Fatal(got)
				}
				hash := got["output_hash"].(string)
				f.send(a, id, hash, hash, 200, "ok")
				if got := f.read(a); got["result"].(map[string]any)["ended"] != "unknown" {
					t.Fatal(got)
				}
			}
		})
	}
}

func (f *ownFixture) undecided(id uuid.UUID) string {
	c, err := f.mem.OwnCommandByID(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return c.State
}

// The API may restart while a command runs: the relay names it in its hello and
// brings the result.
func TestOwnCommandGoesOn(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	a := f.ask("df -h")
	id := f.approve(r, a)
	_ = r.ws.CloseNow()
	eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	unlock := f.srv.relays.lock()
	clear(f.srv.relays.live)
	unlock()
	f.srv.SweepHostSessions(context.Background())
	hello := f.hello()
	hello.Session = id
	r = f.connectRelay(hello)
	r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "it is "+relaySecret)})
	r.next(wire.TypeEnd)
	got := f.reachesState(a, "held")
	if out := got["result"].(map[string]any)["stdout"].(map[string]any)["head"]; out != "it is [REDACTED]" {
		t.Fatal(out)
	}
	// A command that is decided about is not taken up again.
	f.want(f.tok, http.MethodPost, a.path+"/delete", "", 200, "ok")
	_ = r.ws.CloseNow()
	eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	f.connectRelay(hello).next(wire.TypeEnd)
}

func (f *ownFixture) relayGone(r *fakeRelay) {
	f.t.Helper()
	_ = r.ws.CloseNow()
	eventually(f.t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
}

// A stop on purpose holds when the relay is away, and when only the answer was
// lost before.
func TestOwnCommandStoppedWhileAway(t *testing.T) {
	stops := map[string]func(f *ownFixture){
		"connection removed": func(f *ownFixture) {
			f.want(f.tok, http.MethodDelete, "/v1/me/grants/"+f.grant.String(), "", 200, "ok")
		},
		"turned off":    func(f *ownFixture) { f.turnOff() },
		"changed setup": func(f *ownFixture) { f.put("") },
		"none":          func(*ownFixture) {},
	}
	for name, stop := range stops {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, lost before %v", name, lost), func(t *testing.T) {
				f := newOwnFixture(t)
				r := f.connectRelay(f.hello())
				a := f.ask("sleep 60")
				id := f.approve(r, a)
				f.relayGone(r)
				if lost {
					f.srv.SweepHostSessions(context.Background())
					f.later(relayLostAfter + time.Second)
					f.srv.SweepHostSessions(context.Background())
					if f.undecided(id) != store.OwnCommandUnknown {
						t.Fatal("not lost")
					}
				}
				stop(f)
				hello := f.hello()
				hello.Session = id
				r = f.connectRelay(hello)
				if name == "none" {
					r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "done")})
					r.next(wire.TypeEnd)
					f.reachesState(a, "held")
					return
				}
				if m := r.next(wire.TypeEnd); m.Session != id {
					t.Fatalf("%+v", m)
				}
				if got := f.reachesState(a, "unknown"); got["result"].(map[string]any)["ended"] != "unknown" {
					t.Fatal(got)
				}
				if name == "turned off" {
					r.next(wire.TypeHostOff)
				}
				// It had ended before the stop reached it.
				r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "done")})
				r.next(wire.TypeEnd)
				f.reachesState(a, "held")
			})
		}
	}
}

// The role or the connection may go without a call that stops the command, also
// when the relay is back and the command had been given up.
func TestOwnCommandStoppedAfterLoss(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	a := f.ask("sleep 60")
	id := f.approve(r, a)
	if err := f.mem.LoseOwnCommand(context.Background(), id, f.srv.now()); err != nil {
		t.Fatal(err)
	}
	f.srv.SweepHostSessions(context.Background())
	if c, _ := f.mem.OwnCommandByID(context.Background(), id); c.Stopped {
		t.Fatal("stopped without a reason")
	}
	f.want(f.tok, http.MethodDelete, "/v1/me/grants/"+f.grant.String(), "", 200, "ok")
	if m := r.next(wire.TypeEnd); m.Session != id {
		t.Fatalf("%+v", m)
	}
}

// An agent that takes its link back too late learns no more than get does.
func TestOwnCommandWithdrawnTooLate(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	a := f.ask("id")
	late := func(state string) {
		t.Helper()
		got := f.want(f.agent, http.MethodPost, withdrawPath(strings.TrimPrefix(a.path, "/v1/host-commands/")), "", 409, "conflict")
		if len(got) != 3 || got["type"] != "host_command" || got["state"] != state {
			t.Fatal(got)
		}
	}
	id := f.approve(r, a)
	late("waiting")
	if err := f.mem.LoseOwnCommand(context.Background(), id, f.srv.now()); err != nil {
		t.Fatal(err)
	}
	late("waiting")
	r.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "root")})
	f.reachesState(a, "held")
	late("waiting")
	f.want(f.tok, http.MethodPost, a.path+"/delete", "", 200, "ok")
	late("deleted")
}

func TestOwnCommandRequests(t *testing.T) {
	f := newOwnFixture(t)
	path := f.hostPath("/command-requests")
	const good = `{"reason":"r","command":"id"}`
	for name, body := range map[string]string{
		"no reason": `{"command":"id"}`, "no command": `{"reason":"r","command":" \n"}`, "a letter that is not ASCII": `{"reason":"r","command":"ls é"}`, "control": `{"reason":"r","command":"a\rb"}`,
		"long": `{"reason":"r","command":"` + strings.Repeat("a", wire.MaxOwnCommand+1) + `"}`, "no time": `{"reason":"r","command":"id","timeout_seconds":0}`,
		"too much time": `{"reason":"r","command":"id","timeout_seconds":901}`,
	} {
		if got := f.want(f.agent, http.MethodPost, path, body, 400, "bad_request"); got["msg"] == "" {
			t.Error(name)
		}
	}
	f.want(f.tok, http.MethodPost, path, good, 403, "forbidden")                                                 // a person has Lightsail's terminal
	f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"r"}`, 409, "deploybot_host")   // no sessions here
	if got := f.want(f.agent, http.MethodGet, f.relayPath(), "", 200, "ok"); len(got["host_ids"].([]any)) != 0 { // nor in the list of hosts with them
		t.Fatal(got)
	}
	adminAgent, _ := f.world.connect(t, f.admin.ID, "Claude", f.at)
	f.want(adminAgent, http.MethodPost, path, good, 403, "forbidden")
	mine := f.srv.ServerHostID
	f.srv.ServerHostID = uuid.New()
	f.want(f.agent, http.MethodPost, path, good, 409, "conflict") // another host has sessions
	f.srv.ServerHostID = uuid.Nil
	f.want(f.agent, http.MethodPost, path, good, 503, "unavailable")
	f.srv.ServerHostID = mine

	a := f.ask("df -h") // the relay sleeps
	f.want(f.tok, http.MethodPost, a.path+"/terms", "", 409, "relay_asleep")
	// A relay that is too old, or whose own file does not say so.
	for name, change := range map[string]func(*wire.Hello){
		"old": func(h *wire.Hello) { h.Can = []string{wire.CanTurnOn} }, "file": func(h *wire.Hello) { h.Hosts[0].Only = "" },
	} {
		h := f.hello()
		change(h)
		r := f.connectRelay(h)
		f.want(f.tok, http.MethodPost, a.path+"/terms", "", 409, "host_not_on_relay")
		f.want(f.agent, http.MethodPost, path, good, 409, "host_not_on_relay")
		if f.page(a)["blocked"] == "" {
			t.Error(name)
		}
		_ = r.ws.CloseNow()
		eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	}
	r := f.connectRelay(f.hello())

	// Only the last terms count, once, and only the person approves.
	old := f.terms(a)
	f.later(time.Second)
	terms := f.terms(a)
	for _, action := range []string{"/terms", "/approve", "/decline", "/send", "/delete"} {
		f.want(f.agent, http.MethodPost, a.path+action, hostApproval(terms), 403, "forbidden")
		f.want(f.world.token(f.admin.ID), http.MethodPost, a.path+action, hostApproval(terms), 404, "not_found")
	}
	f.want(f.agent, http.MethodGet, a.path+"/page", "", 403, "forbidden")
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(old), 409, "conflict")
	f.want(f.tok, http.MethodPost, a.path+"/approve", `{"terms":"x"}`, 400, "bad_request")
	f.want(f.tok, http.MethodPost, a.path+"/send", `{"output_hash":""}`, 409, "conflict")
	id := f.approveWith(r, a, terms)
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 409, "conflict")
	if got := f.want(f.tok, http.MethodGet, "/v1/host-commands/"+id.String()+"/page", "", 200, "ok"); got["state"] != "running" {
		t.Fatal(got) // the way back from the approval page
	}
	f.want(f.agent, http.MethodGet, "/v1/host-commands/"+id.String(), "", 404, "not_found")
	second, _ := f.world.connect(t, f.owner.ID, "Other", f.at)
	f.want(second, http.MethodGet, a.path, "", 404, "not_found", sessionKeyHeader, a.key)
	r.say(wire.Message{Type: wire.TypeFailed, Session: id, Reason: "something else"})
	if got := f.reachesState(a, "failed"); got["failure"] != wire.ReasonRefused {
		t.Fatal(got)
	}

	// Declined, taken back, replaced and expired.
	a = f.ask("df -h")
	f.want(f.tok, http.MethodPost, a.path+"/decline", "", 200, "ok")
	f.want(f.tok, http.MethodPost, a.path+"/terms", "", 409, "conflict")
	a = f.ask("df -h")
	f.want(f.agent, http.MethodPost, withdrawPath(strings.TrimPrefix(a.path, "/v1/host-commands/")), "", 200, "ok")
	if got := f.read(a); got["state"] != "withdrawn" {
		t.Fatal(got)
	}
	a = f.ask("df -h")
	b := f.ask("df -h")
	f.later(f.srv.HostSessions.RequestTTL)
	for _, a := range []askedSession{a, b} {
		if got := f.read(a); got["state"] != "expired" {
			t.Fatal(got)
		}
	}
}

func (f *ownFixture) approveWith(r *fakeRelay, a askedSession, terms string) uuid.UUID {
	f.t.Helper()
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 202, "ok")
	return r.next(wire.TypeCommand).Session
}

// The relay does one thing at a time, and a setup keeps this host.
func TestOwnCommandBesideSessions(t *testing.T) {
	f := newOwnFixture(t)
	r := f.connectRelay(f.hello())
	a := f.ask("df -h")
	terms := f.terms(a)
	now := f.srv.Now()
	sess := store.HostSession{ID: uuid.New(), Hash: []byte(strings.Repeat("h", 32)), OrgID: f.sc.host.OrgID, HostID: f.sc.host.ID, UserID: &f.owner.ID, Via: audit.ViaMCP, GrantID: &f.grant,
		KeyHash: []byte(strings.Repeat("k", 32)), Reason: "r", Minutes: 30, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := f.mem.CreateHostSession(context.Background(), sess); err != nil {
		t.Fatal(err)
	}
	if err := f.mem.StartHostSession(context.Background(), sess.ID, f.owner.ID, now); err != nil {
		t.Fatal(err)
	}
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 409, "conflict")
	if err := f.mem.FailHostSession(context.Background(), sess.ID, wire.ReasonBusy); err != nil {
		t.Fatal(err)
	}
	f.approveWith(r, a, terms)
	// A new setup of the relay stops it.
	f.put("")
	r.next(wire.TypeEnd)
	f.reachesState(a, "unknown")
}

// Without the saved secrets nothing could be hidden, so nothing runs.
func TestOwnCommandSecretsClosed(t *testing.T) {
	f := newOwnFixture(t)
	f.connectRelay(f.hello())
	a := f.ask("df -h")
	terms := f.terms(a)
	f.srv.Secrets = testBoxByte(t, 9)
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 503, "unavailable")
	f.srv.Secrets = testBox(t)
	if got := f.page(a); got["state"] != "pending" {
		t.Fatal(got)
	}
}

func TestOwnCommandPrompt(t *testing.T) {
	f := newOwnFixture(t)
	for _, target := range []string{"", uuid.NewString(), uuid.NewString() + "/abc", "x/" + strings.Repeat("0", 64), uuid.NewString() + "/" + strings.Repeat("A", 64)} {
		f.want(f.tok, http.MethodPost, "/v1/me/passkey-prompt", `{"action":"send_host_command","target":"`+target+`"}`, 400, "bad_request")
	}
}

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"plain\n\ttext é 中 🙂": "plain\n\ttext é 中 🙂", "\x00\x07\x7f\u0085": "⟨U+0000⟩⟨U+0007⟩⟨U+007F⟩⟨U+0085⟩", "\u2028\u2066\ufeff\ufe0f\u00ad": "⟨U+2028⟩⟨U+2066⟩⟨U+FEFF⟩⟨U+FE0F⟩⟨U+00AD⟩",
		"\xe2\x82": "⟨xE2⟩⟨x82⟩", "\ufffd": "\ufffd", "\U000e0041\u3164": "⟨U+E0041⟩⟨U+3164⟩", "": "",
	} {
		if got := visible(in); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}
