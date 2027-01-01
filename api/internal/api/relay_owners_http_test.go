package api

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey/passkeytest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"github.com/more-than-code/product-kit/server/settings"
)

// Relays that the owner of any organization sets up (api-v1 v1.156,
// docs/spec-ssh-relay-setup.md).

// relaysFor moves the switch, as a Save on Server settings does.
func (f *relayFixture) relaysFor(who string) {
	f.t.Helper()
	if f.srv.Limits == nil {
		setLimits(f.t, f.srv, nil)
	}
	change := settings.Change{Key: limits.Relays, Value: &who}
	views, err := f.srv.Limits.Section(f.t.Context(), config.SectionServer)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, v := range views {
		if v.Key == limits.Relays {
			change.Was = v.Saved
		}
	}
	if _, err := f.srv.Limits.Save(f.t.Context(), config.SectionServer, f.owner.ID.String(), []settings.Change{change}); err != nil {
		f.t.Fatal(err)
	}
}

// refusedHello is why a connection that says hello is closed.
func (f *relayFixture) refusedHello(change func(map[string]any), hello *wire.Hello) websocket.StatusCode {
	f.t.Helper()
	ws, status := f.dial(f.token(change))
	if ws == nil {
		f.t.Fatalf("relay refused: %d", status)
	}
	data, _ := wire.Encode(wire.Message{Type: wire.TypeHello, Hello: hello})
	if err := ws.Write(context.Background(), websocket.MessageText, data); err != nil {
		f.t.Fatal(err)
	}
	for {
		if _, _, err := ws.Read(context.Background()); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// neighbour is the owner of another organization, with a host of their own.
type neighbour struct {
	*relayFixture
	person store.User
	sc     scene
	tok    string
	path   string
}

func (f *relayFixture) neighbour() neighbour {
	f.t.Helper()
	w := f.world
	n := neighbour{relayFixture: f, person: w.user("n@ex.com", "Neighbour")}
	n.sc = w.scene(n.person, w.user("na@ex.com", "NA"), w.user("nv@ex.com", "NV"), w.user("ns@ex.com", "NS"), w.user("ne@ex.com", "NE"))
	n.tok = w.token(n.person.ID)
	addPasskey(f.t, w, n.tok, passkeytest.New(testConsoleOrigin), "Phone")
	n.path = "/v1/orgs/" + n.sc.project.OrgID.String() + "/relay"
	return n
}

// body is a setup of the neighbour's host, with the server of f's own setup.
func (n neighbour) body(change func(map[string]any)) string {
	in := n.setup("")
	in["hosts"] = []any{map[string]any{"host_id": n.sc.host.ID, "address": "203.0.113.8", "port": 22, "host_key": newSSHKey(n.t)}}
	if change != nil {
		change(in)
	}
	raw, _ := json.Marshal(in)
	return string(raw)
}

func (n neighbour) put(change func(map[string]any)) uuid.UUID {
	n.t.Helper()
	got := n.want(n.tok, http.MethodPut, n.path, n.body(change), 200, "ok")["relay"].(map[string]any)
	return uuid.MustParse(got["id"].(string))
}

func (n neighbour) hello(relay uuid.UUID) *wire.Hello {
	return &wire.Hello{Relay: relay, Program: "v1", Boot: "theirs", Hosts: []wire.HelloHost{{ID: n.sc.host.ID, Name: n.sc.host.Name, Address: "203.0.113.8:22"}}}
}

func theirServer(in map[string]any) { in["server_id"] = "7777777777777777777" }

func theirToken(claims map[string]any) {
	claims["google"].(map[string]any)["compute_engine"].(map[string]any)["instance_id"] = "7777777777777777777"
}

func TestWhoMaySetUpARelay(t *testing.T) {
	f := newRelayFixture(t)
	n := f.neighbour()
	mayI := func(tok, path string, want bool) map[string]any {
		t.Helper()
		got := f.want(tok, http.MethodGet, path, "", 200, "ok")
		if got["may_set_up"] != want {
			t.Fatalf("%s: may_set_up %v", path, got["may_set_up"])
		}
		return got
	}
	// By default only the server's owner starts one.
	mayI(f.tok, f.relayPath(), true)
	got := mayI(n.tok, n.path, false)
	if _, told := got["server_host_id"]; told || got["scripts"].(map[string]any)["own_server_setup"] != nil || got["scripts"].(map[string]any)["host_setup"] == nil {
		t.Fatalf("another owner hears about Deploybot's server: %v", got)
	}
	f.want(n.tok, http.MethodPut, n.path, n.body(nil), 403, "forbidden")

	f.relaysFor(limits.RelaysOrgOwners)
	mayI(n.tok, n.path, true)
	f.want(n.tok, http.MethodPut, n.path, n.body(func(in map[string]any) {
		in["hosts"] = []any{map[string]any{"host_id": f.srv.ServerHostID, "address": "203.0.113.8", "port": 22, "host_key": newSSHKey(t)}}
	}), 403, "forbidden")
	f.want(n.tok, http.MethodPut, n.path, n.body(func(in map[string]any) {
		in["hosts"] = []any{map[string]any{"host_id": f.sc.host.ID, "address": "203.0.113.8", "port": 22, "host_key": newSSHKey(t)}}
	}), 404, "not_found") // someone else's host
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} { // someone else's relay
		f.want(n.tok, method, f.relayPath(), n.body(nil), 404, "not_found")
		f.want(f.tok, method, n.path, n.body(nil), 404, "not_found")
	}
	n.put(theirServer)
	for role, status := range map[string]int{store.OrgRoleAdmin: 403, "member": 403} {
		person := f.world.user(role+"@ex.com", role)
		if _, err := seedOrgMember(t.Context(), f.mem, n.sc.project.OrgID, person.ID, role, n.person.ID, f.srv.Now()); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			f.want(f.world.token(person.ID), method, n.path, n.body(nil), status, "forbidden")
		}
	}
	agent, _ := f.connect(t, n.person.ID, "Claude", f.srv.Now())
	f.want(agent, http.MethodPut, n.path, n.body(nil), 403, "forbidden")
	f.want(agent, http.MethodDelete, n.path, "", 403, "forbidden")

	// Back at "Only me" theirs goes on and can be changed.
	f.relaysFor(limits.RelaysMe)
	mayI(n.tok, n.path, true)
	n.put(theirServer)
	// With "Nobody" it can only be removed.
	f.relaysFor(limits.RelaysNobody)
	if got := mayI(n.tok, n.path, false); got["off"] != true {
		t.Fatal(got)
	}
	mayI(f.tok, f.relayPath(), false)
	f.want(n.tok, http.MethodPut, n.path, n.body(theirServer), 503, "unavailable")
	f.want(f.tok, http.MethodPut, f.relayPath(), n.body(nil), 503, "unavailable")
	f.want(n.tok, http.MethodDelete, n.path, "", 204, "")

	// The demo's account, also with an organization of its own.
	f.relaysFor(limits.RelaysOrgOwners)
	f.mem.SetOutside(f.sc.project.ID, n.person.ID, "viewer")
	mayI(n.tok, n.path, false)
	f.want(n.tok, http.MethodPut, n.path, n.body(theirServer), 403, "forbidden")
}

// TestRelayDrafts: naming a server keeps nobody else from using it. The first
// relay that connects from it has it.
func TestRelayDrafts(t *testing.T) {
	f := newRelayFixture(t)
	n := f.neighbour()
	f.relaysFor(limits.RelaysOrgOwners)
	draft := n.put(nil)
	mine := f.put("")
	if why := f.refusedHello(nil, f.hello(uuid.New(), "b")); why != websocket.StatusPolicyViolation {
		t.Fatal(why)
	}
	f.connectRelay(f.hello(mine, "b"))
	eventually(t, "the draft goes", func() bool {
		_, err := f.mem.GetRelay(t.Context(), n.sc.project.OrgID)
		return err == store.ErrNotFound
	})
	if why := f.refusedHello(nil, n.hello(draft)); why != websocket.StatusPolicyViolation {
		t.Fatal(why)
	}
	got := f.want(n.tok, http.MethodPut, n.path, n.body(nil), 409, "conflict")
	if got["msg"] != msgRelayTaken {
		t.Fatal(got)
	}
	n.put(theirServer)
	var told bool
	for _, row := range f.mem.AllAudits() {
		told = told || row.Action == audit.ActionRelayDelete && row.OrgID != nil && *row.OrgID == n.sc.project.OrgID && row.Via == audit.ViaSystem
	}
	if !told {
		t.Fatal("no audit row for the draft")
	}
}

// TestRelaysSideBySide: each relay works for its own organization, whatever
// the other one says.
func TestRelaysSideBySide(t *testing.T) {
	f := newRelayFixture(t)
	n := f.neighbour()
	f.relaysFor(limits.RelaysOrgOwners)
	mine, theirs := f.put(""), n.put(theirServer)
	r := f.connectRelay(f.hello(mine, "boot"))
	_, session := f.open(r)

	// Their server can't connect as this relay, and theirs can't speak for it.
	if why := f.refusedHello(theirToken, f.hello(mine, "boot")); why != websocket.StatusPolicyViolation {
		t.Fatal(why)
	}
	ws, status := f.dial(f.token(theirToken))
	if ws == nil {
		t.Fatal(status)
	}
	other := &fakeRelay{f: f, ws: ws}
	hello := n.hello(theirs)
	hello.Hosts = append(hello.Hosts, wire.HelloHost{ID: f.sc.host.ID, Name: "pi4", Address: "203.0.113.9:22", Off: true})
	hello.Session = session
	other.say(wire.Message{Type: wire.TypeHello, Hello: hello})
	eventually(t, "the other relay is in", func() bool { return f.srv.relays.conn(theirs) != nil })
	other.say(wire.Message{Type: wire.TypeEnded, Session: session, Reason: wire.ReasonAsked})
	other.say(wire.Message{Type: wire.TypeHostOff, HostID: f.sc.host.ID})
	go func() { _, _, _ = ws.Read(context.Background()) }()
	time.Sleep(100 * time.Millisecond)
	if sess, err := f.mem.HostSessionByID(t.Context(), session); err != nil || sess.State != store.HostSessionOpen {
		t.Fatalf("%+v %v", sess, err)
	}
	if relay, err := f.mem.GetRelay(t.Context(), f.sc.project.OrgID); err != nil || relay.Hosts[0].OffAt != nil {
		t.Fatalf("%+v %v", relay, err)
	}
	if f.srv.relays.conn(mine) == nil {
		t.Fatal("the first relay lost its connection")
	}
}

// leftHosts reads the hosts that the relay left, as the page shows them.
func (f *relayFixture) leftHosts(tok, path string) []map[string]any {
	f.t.Helper()
	out := []map[string]any{}
	for _, item := range f.want(tok, http.MethodGet, path, "", 200, "ok")["left_hosts"].([]any) {
		out = append(out, item.(map[string]any))
	}
	return out
}

// TestRelayLeftHosts (api-v1 v1.158, docs/spec-relay-left-hosts.md).
func TestRelayLeftHosts(t *testing.T) {
	f := newRelayFixture(t)
	path := f.relayPath()
	done := path + "/left-hosts/done"
	body := func(hosts ...map[string]any) string {
		rows := []map[string]any{}
		for _, h := range hosts {
			row := maps.Clone(h)
			delete(row, "name") // the page sends the id and the time only
			rows = append(rows, row)
		}
		raw, _ := json.Marshal(map[string]any{"hosts": rows})
		return string(raw)
	}
	if got := f.leftHosts(f.tok, path); len(got) != 0 {
		t.Fatal(got)
	}
	f.put("")
	f.later(1500 * time.Microsecond)
	f.want(f.tok, http.MethodDelete, path, "", 204, "")
	shown := f.leftHosts(f.tok, path)
	if len(shown) != 1 || shown[0]["host_id"] != f.sc.host.ID.String() || shown[0]["name"] != f.sc.host.Name || shown[0]["left_at"] == "" {
		t.Fatal(shown)
	}

	// Nobody but the owner, and no agent, reads or clears it.
	n := f.neighbour()
	f.want(n.tok, http.MethodPost, done, body(shown...), 404, "not_found")
	f.want(f.world.token(f.admin.ID), http.MethodPost, done, body(shown...), 403, "forbidden")
	f.want(f.agent, http.MethodPost, done, body(shown...), 403, "forbidden")
	if _, told := f.want(f.agent, http.MethodGet, path, "", 200, "ok")["left_hosts"]; told {
		t.Fatal("the agent hears about the left hosts")
	}
	many := make([]map[string]any, maxRelayHosts+1)
	for i := range many {
		many[i] = shown[0]
	}
	for _, bad := range []string{`{}`, body(), body(many...), body(map[string]any{"host_id": f.sc.host.ID}), body(map[string]any{"left_at": shown[0]["left_at"]}), `{"hosts":[{"host_id":"x","left_at":"y"}]}`} {
		f.want(f.tok, http.MethodPost, done, bad, 400, "bad_request")
	}

	// It is the relay's again, so it is not shown; then it leaves again, and
	// the tab from before clears nothing.
	f.put("")
	if got := f.leftHosts(f.tok, path); len(got) != 0 {
		t.Fatal(got)
	}
	f.later(time.Minute)
	f.want(f.tok, http.MethodDelete, path, "", 204, "")
	rows := f.audited("relay.left_hosts_done") // the refusals
	f.want(f.tok, http.MethodPost, done, body(shown...), 204, "")
	if f.audited("relay.left_hosts_done") != rows {
		t.Fatal("an audit row for nothing")
	}

	// The next owner sees it, also when nobody may have a relay.
	if _, err := seedOrgMember(t.Context(), f.mem, f.sc.project.OrgID, n.person.ID, store.OrgRoleAdmin, f.owner.ID, f.srv.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.mem.TransferOrgOwnership(t.Context(), f.sc.project.OrgID, n.person.ID); err != nil {
		t.Fatal(err)
	}
	f.relaysFor(limits.RelaysNobody)
	again := f.leftHosts(n.tok, path)
	if len(again) != 1 || again[0]["left_at"] == shown[0]["left_at"] {
		t.Fatal(again)
	}
	f.want(f.tok, http.MethodPost, done, body(again...), 403, "forbidden")
	rows = f.audited("relay.left_hosts_done")
	f.want(n.tok, http.MethodPost, done, body(again...), 204, "")
	if got := f.leftHosts(n.tok, path); len(got) != 0 || f.audited("relay.left_hosts_done") != rows+1 {
		t.Fatal(got, f.audited("relay.left_hosts_done"))
	}
}

// startStore calls during once, just before a session is started.
type startStore struct {
	store.Store
	during func()
}

func (s *startStore) StartHostSession(ctx context.Context, id, userID uuid.UUID, at time.Time) error {
	if f := s.during; f != nil {
		s.during = nil
		f()
	}
	return s.Store.StartHostSession(ctx, id, userID, at)
}

func TestNobodyMayHaveARelay(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	r := f.connectRelay(f.hello(id, "boot"))
	a, session := f.open(r)
	f.relaysFor(limits.RelaysNobody)
	if sess, err := f.mem.HostSessionByID(t.Context(), session); err != nil || sess.State != store.HostSessionEnded || sess.EndReason != endRelaysOff {
		t.Fatalf("%+v %v", sess, err)
	}
	eventually(t, "the connection ends", func() bool { return f.srv.relays.conn(id) == nil })
	f.run(a, "id", 409, "conflict")
	if _, status := f.dial(f.token(nil)); status != http.StatusServiceUnavailable {
		t.Fatal(status)
	}
	got := f.want(f.agent, http.MethodPost, f.hostPath("/session-requests"), `{"reason":"look at the disk"}`, 503, "unavailable")
	if got["msg"] != msgRelaysOff {
		t.Fatal(got)
	}
	f.relaysFor(limits.RelaysMe)
	f.connectRelay(f.hello(id, "boot"))
}

// An open terminal ends like a session, and no new one can be asked for.
func TestNobodyMayHaveATerminal(t *testing.T) {
	f := newTerminalFixture(t)
	_, session := f.openTerminal(f.connectRelay(f.can("b1")))
	f.relaysFor(limits.RelaysNobody)
	if sess, err := f.mem.HostSessionByID(t.Context(), session); err != nil || sess.State != store.HostSessionEnded || sess.EndReason != endRelaysOff {
		t.Fatalf("%+v %v", sess, err)
	}
	if got := f.want(f.tok, http.MethodPost, f.hostPath("/terminals"), `{}`, 503, "unavailable"); got["msg"] != msgRelaysOff {
		t.Fatal(got)
	}
}

// A session that is approved while the switch moves does not open.
func TestNobodyWhileASessionOpens(t *testing.T) {
	f := newRelayFixture(t)
	r := f.connectRelay(f.hello(f.put(""), "boot"))
	setLimits(t, f.srv, nil)
	a := f.ask()
	terms := f.terms(a)
	f.srv.Store = &startStore{Store: f.srv.Store, during: func() { f.relaysFor(limits.RelaysNobody) }}
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 202, "ok")
	f.reaches(a, "ended", endRelaysOff)
	for m := range r.got {
		if m.Type == wire.TypeOpen {
			t.Fatal("the relay was asked to open it")
		}
	}
}

// The switch moves while a relay is let in.
func TestNobodyWhileARelayConnects(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	setLimits(t, f.srv, nil)
	hook := &helloStore{Store: f.srv.Store}
	during := func() { f.relaysFor(limits.RelaysNobody) }
	hook.during.Store(&during)
	f.srv.Store = hook
	f.refusedHello(nil, f.hello(id, "boot"))
	eventually(t, "it is gone", func() bool {
		defer f.srv.relays.lock()()
		return len(f.srv.relays.conns) == 0
	})
}

func TestRelayLimits(t *testing.T) {
	f := newRelayFixture(t)
	id := f.put("")
	f.srv.RelayLimits.HourConnections = 3
	for range 3 {
		if ws, status := f.dial(f.token(nil)); ws == nil {
			t.Fatal(status)
		}
	}
	if _, status := f.dial(f.token(nil)); status != http.StatusTooManyRequests {
		t.Fatal(status)
	}
	f.later(time.Hour + time.Minute)
	f.connectRelay(f.hello(id, "boot"))

	pace := RelayLimits{MinuteMessages: 60, MinuteMegabytes: 1}.pace()
	soon, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	for range 60 {
		if err := pace.wait(soon, 10); err != nil {
			t.Fatal(err)
		}
	}
	if pace.wait(soon, 10) == nil {
		t.Fatal("more messages than a minute may have")
	}
	pace = RelayLimits{MinuteMessages: 60, MinuteMegabytes: 1}.pace()
	if err := pace.wait(soon, wire.MaxMessage); err != nil {
		t.Fatal(err)
	}
	if pace.wait(soon, wire.MaxMessage) == nil {
		t.Fatal("more bytes than a minute may have")
	}
	if f.srv.paceOf(id) != f.srv.paceOf(id) {
		t.Fatal("a new connection starts over")
	}
}

func TestCutOutput(t *testing.T) {
	long := strings.Repeat("a", wire.KeepOutput) + "end"
	out := wire.Output{Head: []byte(long), Tail: []byte(long), Cut: -5}
	cutOutput(&out)
	if len(out.Head) != wire.KeepOutput || len(out.Tail) != wire.KeepOutput || !bytes.HasSuffix(out.Tail, []byte("end")) || out.Cut != 0 {
		t.Fatal(len(out.Head), len(out.Tail), out.Cut)
	}
	short := wire.Output{Head: []byte("a"), Tail: []byte("b"), Cut: 3}
	if cutOutput(&short); string(short.Head) != "a" || string(short.Tail) != "b" || short.Cut != 3 {
		t.Fatal(short)
	}
}

// After the organization changes hands its new owner is told that the one who
// made the relay still has it.
func TestRelayMakerLeft(t *testing.T) {
	f := newRelayFixture(t)
	f.put("")
	setBy := func(tok string) map[string]any {
		t.Helper()
		return f.want(tok, http.MethodGet, f.relayPath(), "", 200, "ok")["relay"].(map[string]any)["set_by"].(map[string]any)
	}
	if got := setBy(f.tok); got["email"] != f.owner.Email || got["owner"] != true {
		t.Fatal(got)
	}
	n := f.neighbour()
	notice := func(tok string) string {
		t.Helper()
		got := f.want(tok, http.MethodGet, "/v1/me/notifications", "", 200, "ok")
		raw, _ := json.Marshal(got)
		if !bytes.Contains(raw, []byte(`"relay_left"`)) {
			return ""
		}
		return string(raw)
	}
	if notice(f.tok) != "" || notice(n.tok) != "" {
		t.Fatal("told too early")
	}
	if _, err := seedOrgMember(t.Context(), f.mem, f.sc.project.OrgID, n.person.ID, store.OrgRoleAdmin, f.owner.ID, f.srv.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.mem.TransferOrgOwnership(t.Context(), f.sc.project.OrgID, n.person.ID); err != nil {
		t.Fatal(err)
	}
	if got := setBy(n.tok); got["email"] != f.owner.Email || got["owner"] != false {
		t.Fatal(got)
	}
	if got := notice(n.tok); !strings.Contains(got, f.owner.Email) || !strings.Contains(got, "/orgs/"+f.sc.project.OrgID.String()+"/relay") {
		t.Fatal(got)
	}
	if notice(f.tok) != "" {
		t.Fatal("the person who left is told")
	}
}
