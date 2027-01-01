package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// lateHello says hello only after something else has happened, and is how that ended.
func lateHello(f *relayFixture, between func(), hello *wire.Hello) websocket.StatusCode {
	ws, status := f.dial(f.token(nil))
	if ws == nil {
		f.t.Fatal(status)
	}
	between()
	data, _ := wire.Encode(wire.Message{Type: wire.TypeHello, Hello: hello})
	_ = ws.Write(context.Background(), websocket.MessageText, data)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _, err := ws.Read(ctx)
	return websocket.CloseStatus(err)
}

// The switch and the setup are read again once the relay has said hello.
func TestRelaySwitchBeforeHello(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	setLimits(t, f.srv, nil)
	if why := lateHello(f, func() { f.relaysFor(limits.RelaysNobody) }, f.hello(id, "b")); why != websocket.StatusPolicyViolation {
		t.Fatal(why)
	}
	if f.srv.relays.conn(id) != nil {
		t.Fatal("it got in")
	}
}

func TestRelaySetupBeforeHello(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	relay, _ := f.mem.GetRelay(t.Context(), f.sc.project.OrgID)
	relay.GoogleProject = "another-project"
	if why := lateHello(f, func() { _, _ = f.mem.PutRelay(context.Background(), relay) }, f.hello(id, "b")); why != websocket.StatusPolicyViolation {
		t.Fatal(why)
	}
	if got, _ := f.mem.GetRelay(t.Context(), f.sc.project.OrgID); got.ProvenAt != nil && got.LastSeenAt != nil {
		t.Fatal("proven")
	}
}

// otherRelay connects the relay of the neighbour, which may say it still has a session.
func otherRelay(f *relayFixture, n neighbour, theirs, session uuid.UUID) *fakeRelay {
	ws, status := f.dial(f.token(theirToken))
	if ws == nil {
		f.t.Fatal(status)
	}
	other := &fakeRelay{f: f, ws: ws}
	h := n.hello(theirs)
	h.Session = session
	h.Can = []string{wire.CanTurnOn, wire.CanCommand, wire.CanTerminal}
	other.say(wire.Message{Type: wire.TypeHello, Hello: h})
	eventually(f.t, "other in", func() bool { return f.srv.relays.conn(theirs) != nil })
	go func() {
		for {
			if _, _, err := ws.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	return other
}

// Only the relay that was asked may answer, for a session, a host or a command.
func TestRelayAnswersOnlyItsOwn(t *testing.T) {
	f := newRelayFixture(t)
	n := f.neighbour()
	f.relaysFor(limits.RelaysOrgOwners)
	mine, theirs := f.put(""), n.put(theirServer)
	other := otherRelay(f, n, theirs, uuid.Nil)
	session, req := uuid.New(), uuid.New()
	ask := &askedTerms{relay: mine, at: f.srv.Now(), nonce: make(chan wire.Message, 1)}
	on := &askedTurnOn{host: f.sc.host, sent: true, done: make(chan wire.Message, 1)}
	unlock := f.srv.relays.lock()
	f.srv.relays.asked[session] = ask
	f.srv.relays.asked[req] = &askedTerms{relay: mine, at: f.srv.Now(), on: on}
	unlock()
	other.say(wire.Message{Type: wire.TypeNonce, Session: session, Nonce: "x"})
	other.say(wire.Message{Type: wire.TypeFailed, Session: session, Reason: "x"})
	other.say(wire.Message{Type: wire.TypeFailed, Session: req, Reason: "x"})
	other.say(wire.Message{Type: wire.TypeTurnedOn, Session: req, HostID: f.sc.host.ID})
	time.Sleep(150 * time.Millisecond)
	if len(ask.nonce) != 0 || len(on.done) != 0 {
		t.Fatal("another relay answered", len(ask.nonce), len(on.done))
	}
}

func TestRelayOwnCommandOfAnother(t *testing.T) {
	f := newOwnFixture(t)
	n := f.neighbour()
	f.relaysFor(limits.RelaysOrgOwners)
	theirs := n.put(theirServer)
	r := f.connectRelay(f.hello())
	a := f.ask("df -h")
	id := f.approve(r, a)
	f.relayGone(r)
	other := otherRelay(f.relayFixture, n, theirs, id)
	other.say(wire.Message{Type: wire.TypeResult, Session: id, Result: result(0, "forged")})
	time.Sleep(150 * time.Millisecond)
	if got := f.undecided(id); got != store.OwnCommandRunning {
		t.Fatal(got)
	}
	got := f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok")
	if got["state"] != "running" {
		t.Fatal(got)
	}
}
