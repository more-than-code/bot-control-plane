package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// onStore fails or delays the write that turns a host on.
type onStore struct {
	store.Store
	before atomic.Pointer[func() error]
}

func (s *onStore) TurnOnRelayHost(ctx context.Context, relayID, hostID uuid.UUID, offAt *time.Time) error {
	if f := s.before.Load(); f != nil {
		if err := (*f)(); err != nil {
			return err
		}
	}
	return s.Store.TurnOnRelayHost(ctx, relayID, hostID, offAt)
}

// helloStore calls during once while a relay is being taken in.
type helloStore struct {
	store.Store
	during atomic.Pointer[func()]
}

func (s *helloStore) ListActiveHostSessions(ctx context.Context) ([]store.HostSession, error) {
	if f := s.during.Swap(nil); f != nil {
		(*f)()
	}
	return s.Store.ListActiveHostSessions(ctx)
}

func (f *relayFixture) ableHello(relay uuid.UUID) *wire.Hello {
	h := f.hello(relay, "boot")
	h.Can = []string{wire.CanTurnOn}
	return h
}

func (f *relayFixture) turnOff() {
	f.t.Helper()
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/off"), "", 204, "")
}

func (f *relayFixture) access() map[string]any {
	f.t.Helper()
	return f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")
}

func (f *relayFixture) onTerms() string {
	f.t.Helper()
	got := f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 200, "ok")
	text := got["terms"].(string)
	if got["url"] != approveOrigin+"/#"+base64.RawURLEncoding.EncodeToString([]byte(text)) {
		f.t.Fatal(got["url"])
	}
	return text
}

// offRelay is a relay that can turn hosts on, with the host off on both sides.
func (f *relayFixture) offRelay() (uuid.UUID, *fakeRelay) {
	f.t.Helper()
	id := f.put("")
	r := f.connectRelay(f.ableHello(id))
	f.turnOff()
	r.next(wire.TypeHostOff)
	return id, r
}

// sendOn posts the approval and gives the answer when it is there.
func (f *relayFixture) sendOn(terms string, status int, code string) <-chan map[string]any {
	out := make(chan map[string]any, 1)
	go func() {
		defer close(out)
		out <- f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on"), hostApproval(terms), status, code)
	}()
	return out
}

func (f *relayFixture) lastTurnOn() store.AuditEntry {
	f.t.Helper()
	rows := slices.DeleteFunc(f.mem.AllAudits(), func(r store.AuditEntry) bool { return r.Action != audit.ActionRelayHostOn })
	if len(rows) == 0 {
		f.t.Fatal("no audit row")
	}
	return rows[len(rows)-1]
}

// TestSSHAccessOn: the relay turns a host on, and everything follows at once.
func TestSSHAccessOn(t *testing.T) {
	f := newRelayFixture(t)
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 404, "not_found")
	id, r := f.offRelay()
	f.reach("off")
	if got := f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"r"}`, 409, "host_not_on_relay"); got["msg"] != msgHostOff ||
		got["url"] != testConsoleOrigin+"/hosts/"+f.sc.host.ID.String()+"?tab=ssh" {
		t.Fatal(got)
	}
	got := f.access()
	if on := got["turn_on"].(map[string]any); got["state"] != "off" || on["allowed"] != true || on["blocked"] != "" {
		t.Fatal(got)
	}
	terms := f.onTerms()
	parsed, err := wire.ParseTurnOn([]byte(terms))
	if err != nil || parsed.Relay != id || parsed.HostID != f.sc.host.ID || parsed.Host != f.sc.host.Name || parsed.Address != "203.0.113.7:22" {
		t.Fatal(parsed, err)
	}
	answer := f.sendOn(terms, 200, "ok")
	m := r.next(wire.TypeTurnOn)
	if m.Session != parsed.Request || m.Open.Terms != terms || string(m.Open.Answer) != `{"id":"x"}` {
		t.Fatalf("%+v", m)
	}
	r.say(wire.Message{Type: wire.TypeTurnedOn, Session: m.Session, HostID: f.sc.host.ID, Passkey: "SHA256:abc"})
	if got := <-answer; got["state"] != "on" || got["turn_on"] != nil || got["problem"] != "" {
		t.Fatal(got)
	}
	f.reach("ready")
	row := f.lastTurnOn()
	if row.Decision != audit.DecisionAllowed || row.ActorUserID == nil || *row.ActorUserID != f.owner.ID || *row.HostID != f.sc.host.ID || !strings.Contains(string(row.Detail), `"passkey":"SHA256:abc"`) {
		t.Fatalf("%+v", row)
	}
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 409, "conflict") // it is on
	f.open(r)
	f.turnOff() // without a new connection
	f.reach("off")
}

// TestSSHAccessOffOnRelayOnly: what the relay alone has off shows as off.
func TestSSHAccessOffOnRelayOnly(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	hello := f.ableHello(id)
	hello.Hosts[0].Off = true
	r := f.connectRelay(hello)
	f.reach("off")
	if got := f.access(); got["state"] != "off" || got["since"] != nil {
		t.Fatal(got)
	}
	answer := f.sendOn(f.onTerms(), 200, "ok")
	m := r.next(wire.TypeTurnOn)
	r.say(wire.Message{Type: wire.TypeTurnedOn, Session: m.Session, HostID: f.sc.host.ID, Passkey: "SHA256:abc"})
	if got := <-answer; got["state"] != "on" {
		t.Fatal(got)
	}
}

func TestSSHAccessOnRefused(t *testing.T) {
	f := newRelayFixture(t)
	_, r := f.offRelay()
	for reason, msg := range map[string]string{wire.ReasonRefused: msgTurnOnRefused, wire.ReasonNotSaved: msgTurnOnUnsaved, "words of its own": msgTurnOnRefused} {
		terms := f.onTerms()
		answer := f.sendOn(terms, 409, "conflict")
		m := r.next(wire.TypeTurnOn)
		r.say(wire.Message{Type: wire.TypeFailed, Session: m.Session, Reason: reason})
		if got := <-answer; got["msg"] != msg {
			t.Error(reason, got)
		}
		row := f.lastTurnOn()
		if row.Decision != audit.DecisionDenied || row.ErrorCode == nil || *row.ErrorCode != wire.ReasonRefused && *row.ErrorCode != wire.ReasonNotSaved {
			t.Errorf("%s: %+v", reason, row)
		}
		// Its terms are spent.
		if got := <-f.sendOn(terms, 409, "conflict"); got["msg"] != msgTurnOnTerms {
			t.Error(got)
		}
	}
	first := f.onTerms()
	f.onTerms()
	for name, terms := range map[string]string{"not the last ones": first, "changed": strings.Replace(first, `"host":"`, `"host":"x`, 1), "none": ""} {
		if got := <-f.sendOn(terms, 409, "conflict"); got["msg"] != msgTurnOnTerms {
			t.Error(name, got)
		}
	}
	old := f.onTerms()
	f.later(wire.NonceTTL)
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on"), hostApproval(old), 409, "conflict")
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on"), `{"terms":"x"}`, 400, "bad_request")
	if got := f.access(); got["state"] != "off" {
		t.Fatal(got)
	}
}

// TestSSHAccessOnWho: only the server's owner on an organization they own.
func TestSSHAccessOnWho(t *testing.T) {
	f := newRelayFixture(t)
	id, r := f.offRelay()
	terms := f.onTerms()
	other := f.world.user("o2@ex.com", "Other")
	if _, err := seedOrgMember(context.Background(), f.mem, f.sc.project.OrgID, other.ID, store.OrgRoleAdmin, f.owner.ID, f.srv.Now()); err != nil {
		t.Fatal(err)
	}
	for _, person := range []uuid.UUID{other.ID, f.admin.ID} { // an admin of the organization, a project's admin
		tok := f.world.token(person)
		f.want(tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 403, "forbidden")
		f.want(tok, http.MethodPost, f.hostPath("/ssh-access/on"), hostApproval(terms), 403, "forbidden")
	}
	if on := f.want(f.world.token(other.ID), http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")["turn_on"].(map[string]any); on["allowed"] != false {
		t.Fatal(on)
	}
	f.want(f.agent, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 403, "forbidden")
	f.want(f.agent, http.MethodPost, f.hostPath("/ssh-access/on"), hostApproval(terms), 403, "forbidden")

	// Another owner's terms do not count, and the server's owner needs the
	// organization too.
	if _, done := f.srv.takeTurnOn(principal{User: other}, id, f.sc.host.ID, terms); done != nil {
		t.Fatal("the first one's terms count for another person")
	}
	if err := f.mem.TransferOrgOwnership(context.Background(), f.sc.project.OrgID, other.ID); err != nil {
		t.Fatal(err)
	}
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on"), hostApproval(terms), 403, "forbidden")
	theirs := f.world.token(other.ID)
	if on := f.want(theirs, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")["turn_on"].(map[string]any); on["allowed"] != true {
		t.Fatal(on)
	}
	f.want(theirs, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 200, "ok")
	// On the server that runs Deploybot it takes its owner.
	f.srv.ServerHostID = f.sc.host.ID
	f.want(theirs, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 403, "forbidden")
	select {
	case m := <-r.got:
		t.Fatalf("the relay got %+v", m)
	default:
	}
}

// TestSSHAccessOnOldRelay: with a relay that cannot do it, the way is the one
// before; with one that can, that way is closed.
func TestSSHAccessOnOldRelay(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	f.turnOff()
	if on := f.access()["turn_on"].(map[string]any); on["blocked"] != msgRelayAsleep {
		t.Fatal(on)
	}
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 409, "relay_asleep")
	r := f.connectRelay(f.hello(id, "boot"))
	r.next(wire.TypeHostOff)
	if got := f.access(); got["state"] != "off" || got["turn_on"] != nil {
		t.Fatal(got)
	}
	f.want(f.tok, http.MethodPost, f.hostPath("/ssh-access/on/terms"), `{}`, 409, "conflict")
	f.put(`,"turn_on":true`)
	eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })

	f.turnOff()
	r = f.connectRelay(f.ableHello(id))
	r.next(wire.TypeHostOff)
	if relay := f.want(f.tok, http.MethodGet, f.relayPath(), "", 200, "ok")["relay"].(map[string]any); relay["can_turn_on"] != true {
		t.Fatal(relay)
	}
	f.putRefused(`,"turn_on":true`, msgTurnOnThere)
	if got := f.access(); got["state"] != "off" {
		t.Fatal(got)
	}
}

// TestSSHAccessOffWhileRelayConnects: the relay hears a Turn off pressed while
// it is being taken in.
func TestSSHAccessOffWhileRelayConnects(t *testing.T) {
	f := newRelayFixture(t)
	st := &helloStore{Store: f.srv.Store}
	f.srv.Store = st
	id := f.put("")
	off := f.turnOff
	st.during.Store(&off)
	f.connectRelay(f.ableHello(id)).next(wire.TypeHostOff)
	f.reach("off")
}

// TestSSHAccessOnDiffers: whenever the two sides could differ, both are off.
func TestSSHAccessOnDiffers(t *testing.T) {
	set := func(t *testing.T) (*relayFixture, *onStore, uuid.UUID, *fakeRelay, wire.Message, <-chan map[string]any) {
		f := newRelayFixture(t)
		st := &onStore{Store: f.srv.Store}
		f.srv.Store = st
		id, r := f.offRelay()
		answer := f.sendOn(f.onTerms(), 409, "conflict")
		return f, st, id, r, r.next(wire.TypeTurnOn), answer
	}
	on := func(f *relayFixture, m wire.Message) wire.Message {
		return wire.Message{Type: wire.TypeTurnedOn, Session: m.Session, HostID: f.sc.host.ID, Passkey: "SHA256:abc"}
	}
	t.Run("turned off before the answer", func(t *testing.T) {
		f, _, _, r, m, answer := set(t)
		f.turnOff()
		r.next(wire.TypeHostOff)
		r.say(on(f, m))
		r.next(wire.TypeHostOff)
		if got := <-answer; got["msg"] != msgTurnOnOffNow {
			t.Fatal(got)
		}
		f.reach("off")
		if row := f.lastTurnOn(); row.Decision != audit.DecisionDenied || !strings.Contains(string(row.Detail), `"passkey":"SHA256:abc"`) {
			t.Fatalf("%+v", row)
		}
	})
	t.Run("the database fails", func(t *testing.T) {
		f, st, _, r, m, answer := set(t)
		fail := func() error { return errors.New("down") }
		st.before.Store(&fail)
		r.say(on(f, m))
		r.next(wire.TypeHostOff)
		<-answer
		f.reach("off")
	})
	t.Run("turned off, and the connection drops before the relay hears it", func(t *testing.T) {
		f, st, id, r, m, answer := set(t)
		drop := func() error {
			// The relay's answer is being handled while somebody presses Turn
			// off, and nothing gets to the relay any more.
			_ = r.ws.CloseNow()
			return f.mem.TurnOffRelayHost(context.Background(), f.sc.host.ID, f.owner.ID, f.srv.Now())
		}
		st.before.Store(&drop)
		r.say(on(f, m))
		<-answer
		eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })
		if got := f.access(); got["state"] != "off" {
			t.Fatal(got)
		}
		again := f.connectRelay(f.ableHello(id)) // the relay has it on
		again.next(wire.TypeHostOff)
		f.reach("off")
	})
	t.Run("the answer is lost", func(t *testing.T) {
		f := newRelayFixture(t)
		id, r := f.offRelay()
		terms := f.onTerms()
		_, done := f.srv.takeTurnOn(principal{User: f.owner}, id, f.sc.host.ID, terms)
		if done == nil {
			t.Fatal("not taken")
		}
		_ = r.ws.CloseNow()
		eventually(t, "the API sees it", func() bool { return f.srv.relays.conn(id) == nil })
		f.connectRelay(f.ableHello(id)).next(wire.TypeHostOff)
		f.reach("off")
	})
	t.Run("an answer nobody asked for", func(t *testing.T) {
		f := newRelayFixture(t)
		_, r := f.offRelay()
		r.say(wire.Message{Type: wire.TypeTurnedOn, Session: uuid.New(), HostID: f.sc.host.ID, Passkey: "SHA256:abc"})
		r.next(wire.TypeHostOff)
		terms := f.onTerms() // approved by nobody yet
		parsed, _ := wire.ParseTurnOn([]byte(terms))
		r.say(on(f, wire.Message{Session: parsed.Request}))
		r.next(wire.TypeHostOff)
		if got := f.access(); got["state"] != "off" {
			t.Fatal(got)
		}
	})
}

func (f *relayFixture) putRefused(more, msg string) {
	f.t.Helper()
	body, _ := json.Marshal(f.setup(more))
	if got := f.want(f.tok, http.MethodPut, f.relayPath(), string(body), 409, "conflict"); got["msg"] != msg {
		f.t.Fatal(got)
	}
}
