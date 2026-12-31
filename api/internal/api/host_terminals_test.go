package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

const typedMarker = "marker-typed-4711"

// terminalFixture is a relay that can open terminals, and the console's host.
type terminalFixture struct {
	*relayFixture
	relay uuid.UUID
	url   string
	host  string
	logs  syncBuffer
}

func newTerminalFixture(t *testing.T) *terminalFixture {
	t.Helper()
	f := &terminalFixture{relayFixture: newRelayFixture(t)}
	f.srv.ConsoleEmbed, f.srv.ConsoleOrigin = true, testConsoleOrigin
	f.relay = f.put("")
	web := httptest.NewServer(f.srv.Handler())
	t.Cleanup(web.Close)
	at, err := url.Parse(testConsoleOrigin)
	if err != nil {
		t.Fatal(err)
	}
	f.url, f.host = web.URL, at.Host
	return f
}

func (f *terminalFixture) can(boot string) *wire.Hello {
	h := f.hello(f.relay, boot)
	h.Can = []string{wire.CanTerminal}
	return h
}

func (f *terminalFixture) askTerminal() askedSession {
	f.t.Helper()
	got := f.want(f.tok, http.MethodPost, f.hostPath("/terminals"), `{}`, 201, "ok")
	if got["minutes"] != float64(f.srv.HostSessions.Minutes) || got["url"] != nil {
		f.t.Fatal(got)
	}
	return askedSession{"/v1/host-sessions/" + got["request_id"].(string), got["session_key"].(string)}
}

func (f *terminalFixture) openTerminal(r *fakeRelay) (askedSession, uuid.UUID) {
	f.t.Helper()
	a := f.askTerminal()
	terms := f.want(f.tok, http.MethodPost, a.path+"/terms", "", 200, "ok", sessionKeyHeader, a.key)["terms"].(string)
	if got, err := wire.ParseTerminal([]byte(terms)); err != nil || got.HostID != f.sc.host.ID || got.Minutes != f.srv.HostSessions.Minutes || got.Relay != f.relay {
		f.t.Fatal(got, err)
	}
	f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval(terms), 202, "ok", sessionKeyHeader, a.key)
	m := r.next(wire.TypeTerminal)
	if m.Open.Terms != terms {
		f.t.Fatalf("%+v", m.Open)
	}
	r.say(wire.Message{Type: wire.TypeOpened, Session: m.Session, Until: f.srv.Now().Add(30 * time.Minute), Passkey: "SHA256:abc"})
	f.reaches(a, "open", "")
	return a, m.Session
}

// browser is a page's connection.
type browser struct {
	t  *testing.T
	ws *websocket.Conn
}

func (f *terminalFixture) dialPage(a askedSession, tok string, change func(*websocket.DialOptions)) (*browser, int) {
	f.t.Helper()
	opts := &websocket.DialOptions{Host: f.host, HTTPHeader: http.Header{"Origin": {testConsoleOrigin}, "Cookie": {sessionCookie + "=" + tok}}}
	if change != nil {
		change(opts)
	}
	ws, res, err := websocket.Dial(context.Background(), f.url+a.path+"/terminal", opts)
	if err != nil {
		if res == nil {
			f.t.Fatal(err)
		}
		return nil, res.StatusCode
	}
	f.t.Cleanup(func() { _ = ws.CloseNow() })
	ws.SetReadLimit(1 << 20)
	return &browser{f.t, ws}, res.StatusCode
}

func (f *terminalFixture) page(a askedSession) *browser {
	f.t.Helper()
	b, status := f.dialPage(a, f.tok, nil)
	if b == nil {
		f.t.Fatalf("the page was refused: %d", status)
	}
	b.say(map[string]any{"type": "key", "key": a.key})
	return b
}

func (b *browser) say(v any) {
	b.t.Helper()
	data, _ := json.Marshal(v)
	if err := b.ws.Write(context.Background(), websocket.MessageText, data); err != nil {
		b.t.Fatal(err)
	}
}

func (b *browser) typed(text string) {
	b.t.Helper()
	if err := b.ws.Write(context.Background(), websocket.MessageBinary, []byte(text)); err != nil {
		b.t.Fatal(err)
	}
}

func (b *browser) read() (websocket.MessageType, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return b.ws.Read(ctx)
}

func (b *browser) state(want string) {
	b.t.Helper()
	kind, data, err := b.read()
	if err != nil || kind != websocket.MessageText || string(data) != want {
		b.t.Fatalf("page got %v %.200q %v, want %s", kind, data, err, want)
	}
}

// screen reads n bytes of screen, whatever pieces they come in.
func (b *browser) screen(n int) string {
	b.t.Helper()
	var out []byte
	for len(out) < n {
		kind, data, err := b.read()
		if err != nil || kind != websocket.MessageBinary || len(data) > wire.MaxPiece {
			b.t.Fatalf("page got %v, %d bytes, %v", kind, len(data), err)
		}
		out = append(out, data...)
	}
	return string(out)
}

func (b *browser) closes(want websocket.StatusCode) {
	b.t.Helper()
	for {
		if _, _, err := b.read(); err != nil {
			if got := websocket.CloseStatus(err); got != want {
				b.t.Fatalf("closed with %v (%v), want %v", got, err, want)
			}
			return
		}
	}
}

func (r *fakeRelay) quiet() {
	r.f.t.Helper()
	select {
	case m := <-r.got:
		r.f.t.Fatalf("relay got %s", m.Type)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestTerminal(t *testing.T) {
	f := newTerminalFixture(t)
	f.srv.Log = slog.New(slog.NewTextHandler(&f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := f.connectRelay(f.can("b1"))
	a, session := f.openTerminal(r)
	typed := func(at, taken int64) {
		r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: at, Taken: taken})
	}
	screen := func(at int, text string) {
		r.say(wire.Message{Type: wire.TypeScreen, Session: session, At: int64(at), Bytes: []byte(text)})
	}
	// Nobody is there yet: the API holds the screen and says that it was seen.
	screen(0, "hello ")
	if m := r.next(wire.TypeSeen); m.At != 6 {
		t.Fatal(m.At)
	}
	page := f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok")
	if page["kind"] != "terminal" || page["reason"] != terminalReason || page["client"] != nil || page["away_until"] != f.srv.Now().Add(7*time.Minute).UTC().Format(time.RFC3339Nano) {
		t.Fatal(page)
	}
	b := f.page(a)
	b.state(`{"type":"state","screen":0,"replay":6,"input":0,"reached":0,"typed":0}`)
	if got := b.screen(6); got != "hello " {
		t.Fatal(got)
	}
	if page := f.want(f.tok, http.MethodGet, a.path+"/page", "", 200, "ok"); page["away_until"] != nil {
		t.Fatal(page)
	}
	// With a page, only the page says what was seen.
	screen(6, typedMarker)
	if got := b.screen(len(typedMarker)); got != typedMarker {
		t.Fatal(got)
	}
	r.quiet()
	b.say(map[string]any{"type": "seen", "at": 10})
	if m := r.next(wire.TypeSeen); m.At != 10 {
		t.Fatal(m.At)
	}
	b.say(map[string]any{"type": "seen", "at": 9})    // no news
	b.say(map[string]any{"type": "seen", "at": 1000}) // never shown
	b.say(map[string]any{"type": "size", "columns": 100, "rows": 40})
	if m := r.next(wire.TypeSize); *m.Size != (wire.Size{Columns: 100, Rows: 40}) {
		t.Fatal(m.Size)
	}
	b.typed(typedMarker)
	b.typed("\n")
	for _, want := range []string{typedMarker, "\n"} {
		if m := r.next(wire.TypeInput); string(m.Bytes) != want || want == "\n" && m.At != int64(len(typedMarker)) {
			t.Fatal(m.At, string(m.Bytes))
		}
	}
	n := int64(len(typedMarker))
	typed(n, n+1)
	b.state(`{"type":"state","typed":17}`)
	typed(n+1, n+1)
	b.state(`{"type":"state","typed":18}`)
	// The shell ends: the page still gets its last words.
	screen(6+len(typedMarker), "logout")
	r.say(wire.Message{Type: wire.TypeEnded, Session: session, Reason: wire.ReasonExit})
	if got := b.screen(6); got != "logout" {
		t.Fatal(got)
	}
	b.closes(closeEnded)
	f.reaches(a, "ended", wire.ReasonExit)
	r.next(wire.TypeEnd)
	// Nothing of it is kept but that it was.
	f.audited("")
	for _, row := range f.mem.AllAudits() {
		if row.Action == audit.ActionHostSessEnd && text(t, row.Detail) != `{"kind":"terminal","pages":1,"reason":"exit","session":"`+session.String()+`","shown_bytes":29,"typed_bytes":18}` {
			t.Fatal(text(t, row.Detail))
		}
	}
	if strings.Contains(f.logs.String(), "marker") || strings.Contains(f.logs.String(), a.key) {
		t.Fatal(f.logs.String())
	}
	list := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")
	if entry := list["sessions"].([]any)[0].(map[string]any); entry["kind"] != "terminal" || entry["via"] != "console" {
		t.Fatal(entry)
	}
	if got := list["terminal"].(map[string]any); got["allowed"] != true || got["blocked"] != "" || got["minutes"] != float64(25) {
		t.Fatal(got)
	}
}

// Who may use a terminal: the person in the console, in the tab with the key.
func TestTerminalIsOneTabs(t *testing.T) {
	f := newTerminalFixture(t)
	r := f.connectRelay(f.can("b1"))
	a := f.askTerminal()
	for _, key := range [][]string{nil, {sessionKeyHeader, "wrong"}} {
		f.want(f.tok, http.MethodPost, a.path+"/terms", "", 403, "forbidden", key...)
		f.want(f.tok, http.MethodPost, a.path+"/approve", hostApproval("{}"), 403, "forbidden", key...)
	}
	f.want(f.agent, http.MethodPost, f.hostPath("/terminals"), `{}`, 403, "forbidden")
	f.want(f.agent, http.MethodGet, a.path, "", 404, "not_found")
	f.want(f.agent, http.MethodPost, a.path+"/end", "", 404, "not_found")
	f.want(f.agent, http.MethodPost, a.path+"/commands", `{"session_key":"`+a.key+`","command":"id"}`, 404, "not_found")
	if _, status := f.dialPage(a, f.tok, nil); status != 409 {
		t.Fatal("a page before the approval:", status)
	}
	f.want(f.tok, http.MethodPost, a.path+"/decline", "", 200, "ok") // needs no key

	a, session := f.openTerminal(r)
	if _, err := seedOrgMember(context.Background(), f.mem, f.sc.project.OrgID, f.sc.spare.ID, "admin", f.owner.ID, f.srv.Now()); err != nil {
		t.Fatal(err)
	}
	admin, member := f.world.token(f.sc.spare.ID), f.world.token(f.admin.ID)
	for name, c := range map[string]struct {
		status int
		tok    string
		change func(*websocket.DialOptions)
	}{
		"no cookie": {401, f.tok, func(o *websocket.DialOptions) { o.HTTPHeader.Del("Cookie") }},
		"a token instead": {403, f.tok, func(o *websocket.DialOptions) {
			o.HTTPHeader = http.Header{"Origin": {testConsoleOrigin}, "Authorization": {"Bearer " + f.tok}}
		}},
		"an agent": {403, f.tok, func(o *websocket.DialOptions) {
			o.HTTPHeader = http.Header{"Origin": {testConsoleOrigin}, "Authorization": {"Bearer " + f.agent}}
		}},
		"an agent's token":  {401, f.agent, nil},
		"no origin":         {403, f.tok, func(o *websocket.DialOptions) { o.HTTPHeader.Del("Origin") }},
		"another origin":    {403, f.tok, func(o *websocket.DialOptions) { o.HTTPHeader.Set("Origin", "https://evil.example") }},
		"the approval page": {403, f.tok, func(o *websocket.DialOptions) { o.HTTPHeader.Set("Origin", approveOrigin) }},
		"two origins":       {403, f.tok, func(o *websocket.DialOptions) { o.HTTPHeader.Add("Origin", testConsoleOrigin) }},
		"another admin":     {404, admin, nil},
		"a member":          {404, member, nil},
	} {
		if b, status := f.dialPage(a, c.tok, c.change); b != nil || status != c.status {
			t.Errorf("%s: %d, want %d", name, status, c.status)
		}
	}
	for _, first := range []any{map[string]any{"type": "key", "key": "wrong"}, map[string]any{"type": "key"}, map[string]any{"type": "size", "columns": 80, "rows": 24}, "x"} {
		b, _ := f.dialPage(a, f.tok, nil)
		b.say(first)
		b.closes(closeNoKey)
	}
	b, _ := f.dialPage(a, f.tok, nil)
	b.typed("id\n") // input before the key
	b.closes(closeNoKey)
	r.quiet()

	// The same tab again: the first page loses the terminal.
	one := f.page(a)
	one.state(`{"type":"state","screen":0,"replay":0,"input":0,"reached":0,"typed":0}`)
	two := f.page(a)
	two.state(`{"type":"state","screen":0,"replay":0,"input":0,"reached":0,"typed":0}`)
	one.closes(closeReplaced)
	two.typed("x")
	r.next(wire.TypeInput)

	// Too many at once.
	var more []*browser
	eventually(t, "only so many pages at once", func() bool {
		b, status := f.dialPage(a, f.tok, nil)
		if b != nil {
			more = append(more, b)
		}
		return status == 429
	})
	if len(more) > terminalSockets {
		t.Fatal(len(more))
	}

	// Another owner or admin may end it.
	f.want(admin, http.MethodPost, "/v1/host-sessions/"+session.String()+"/end", "", 204, "")
	two.closes(closeEnded)
	r.next(wire.TypeEnd)
	f.reaches(a, "ended", wire.ReasonAsked)
}

// A lost connection on either half of the way: no byte is typed twice, and the
// page hears what was lost.
func TestTerminalConnectionLost(t *testing.T) {
	f := newTerminalFixture(t)
	r := f.connectRelay(f.can("b1"))
	a, session := f.openTerminal(r)
	b := f.page(a)
	b.state(`{"type":"state","screen":0,"replay":0,"input":0,"reached":0,"typed":0}`)
	b.typed("abc")
	r.next(wire.TypeInput)
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 3, Taken: 3})
	b.state(`{"type":"state","typed":3}`)

	// The browser's half.
	_ = b.ws.CloseNow()
	r.next(wire.TypeSeen)
	r.say(wire.Message{Type: wire.TypeScreen, Session: session, Bytes: []byte("while away")})
	if m := r.next(wire.TypeSeen); m.At != 10 {
		t.Fatal(m.At)
	}
	b = f.page(a)
	b.state(`{"type":"state","screen":0,"replay":10,"input":3,"reached":3,"typed":3}`)
	b.screen(10)
	b.typed("defgh")
	if m := r.next(wire.TypeInput); m.At != 3 || m.Skip {
		t.Fatal(m.At)
	}

	// The relay's half: it got only "de" of it.
	_ = r.ws.CloseNow()
	b.closes(closeWaiting)
	eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	if _, status := f.dialPage(a, f.tok, nil); status != 101 {
		t.Fatal(status)
	}
	again := f.page(a)
	again.closes(closeWaiting)
	h := f.can("b1")
	h.Session = session
	r = f.connectRelay(h)
	r.say(wire.Message{Type: wire.TypeOpened, Session: session, Until: f.srv.Now().Add(30 * time.Minute)})
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 4, Taken: 5})
	if m := r.next(wire.TypeSeen); m.At != 10 {
		t.Fatal(m.At)
	}
	r.say(wire.Message{Type: wire.TypeScreen, Session: session, Bytes: []byte("while away")}) // again, the loss took the seen
	r.next(wire.TypeSeen)
	r.say(wire.Message{Type: wire.TypeScreen, Session: session, At: 6, Bytes: []byte("away and more")})
	r.next(wire.TypeSeen)
	b = f.page(a)
	b.state(`{"type":"state","screen":0,"replay":19,"input":8,"reached":5,"typed":7}`)
	if got := b.screen(19); got != "while away and more" {
		t.Fatalf("%q", got)
	}
	b.typed("ij")
	if m := r.next(wire.TypeInput); m.At != 8 || !m.Skip || m.Taken != 5 { // never at a place that was used
		t.Fatalf("%+v", m)
	}
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 10, Taken: 10})
	b.state(`{"type":"state","typed":10}`)
	b.typed("k")
	if m := r.next(wire.TypeInput); m.At != 10 || m.Skip {
		t.Fatalf("%+v", m)
	}
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 11, Taken: 11})
	b.state(`{"type":"state","typed":11}`)

	// The relay takes a piece no more: the page hears it and goes on behind it.
	// The refusal may come after what the relay wrote meanwhile.
	b.typed("lmn")
	r.next(wire.TypeInput)
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 9, Taken: 11, Refused: true})
	b.closes(closeWaiting)
	if m := r.next(wire.TypeSeen); m.At != 19 {
		t.Fatal(m.At)
	}
	b = f.page(a)
	b.state(`{"type":"state","screen":0,"replay":19,"input":14,"reached":11,"typed":14}`)
	b.screen(19)
	b.typed("o")
	if m := r.next(wire.TypeInput); m.At != 14 || !m.Skip || m.Taken != 11 {
		t.Fatalf("%+v", m)
	}
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 15, Taken: 15})
	b.state(`{"type":"state","typed":15}`)

	// Another run of the relay does not have the shell.
	_ = r.ws.CloseNow()
	b.closes(closeWaiting)
	eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	f.connectRelay(f.can("b2"))
	f.reaches(a, "ended", wire.ReasonLost)
}

// Neither side fills the API's memory.
func TestTerminalBounds(t *testing.T) {
	f := newTerminalFixture(t)
	r := f.connectRelay(f.can("b1"))
	a, session := f.openTerminal(r)
	piece := strings.Repeat("x", wire.MaxPiece)
	at := int64(0)
	show := func() {
		r.say(wire.Message{Type: wire.TypeScreen, Session: session, At: at, Bytes: []byte(piece)})
		at += wire.MaxPiece
	}
	for range 40 { // nobody looks: more than is kept
		show()
		r.next(wire.TypeSeen)
	}
	term := f.srv.terminalOf(session)
	if n := len(term.screen); n > 2*wire.MaxWaiting+wire.MaxPiece {
		t.Fatal(n)
	}
	b := f.page(a)
	b.state(`{"type":"state","screen":1048576,"replay":1310720,"input":0,"reached":0,"typed":0}`)
	// A page that reads nothing: what comes in the bound waits for it whole.
	for range wire.MaxWaiting / wire.MaxPiece {
		show()
	}
	b.screen(2 * wire.MaxWaiting)

	// Input that the host does not take is held within the bound, and more ends
	// the page's connection: a piece left out would type what nobody wrote.
	for range wire.MaxWaiting / wire.MaxPiece {
		b.typed(piece)
		r.next(wire.TypeInput)
	}
	b.typed("y")
	b.closes(websocket.StatusPolicyViolation)
	r.next(wire.TypeSeen)
	b = f.page(a)
	b.state(`{"type":"state","screen":1310720,"replay":1572864,"input":262144,"reached":262144,"typed":0}`)
	b.screen(wire.MaxWaiting)
	r.say(wire.Message{Type: wire.TypeTyped, Session: session, At: 1, Taken: wire.MaxWaiting})
	b.state(`{"type":"state","typed":1}`)
	b.typed("y")
	r.next(wire.TypeInput)
	for _, bad := range []any{map[string]any{"type": "size", "columns": 1, "rows": 24}, map[string]any{"type": "size", "columns": 80, "rows": 501}, map[string]any{"type": "run"}, strings.Repeat("z", maxTerminalText)} {
		b.say(bad)
		b.closes(websocket.StatusPolicyViolation)
		r.next(wire.TypeSeen)
		b = f.page(a)
	}
	b.typed(piece + "z")
	b.closes(websocket.StatusMessageTooBig)
	r.next(wire.TypeSeen)

	// A relay that sends more than it may, or counts wrong, is cut off.
	b = f.page(a)
	b.read()
	for range wire.MaxWaiting/wire.MaxPiece + 1 {
		show()
	}
	eventually(t, "the relay is cut off", func() bool { return f.srv.relays.conn(f.relay) == nil })
}

func TestTerminalEnds(t *testing.T) {
	for name, c := range map[string]struct {
		why  string
		then func(f *terminalFixture, b *browser)
	}{
		"away": {endAway, func(f *terminalFixture, b *browser) {
			f.later(8 * time.Minute)
			f.srv.SweepHostSessions(context.Background())
			if f.srv.relays.live == nil || len(f.srv.relays.live) != 1 {
				f.t.Fatal("it ended while the page was there")
			}
			_ = b.ws.CloseNow()
			eventually(f.t, "the page is gone", func() bool {
				for _, l := range f.srv.relays.live {
					return l.term.awayUntil(0) != nil
				}
				return false
			})
			f.later(6 * time.Minute)
			f.srv.SweepHostSessions(context.Background())
			if len(f.srv.relays.live) != 1 {
				f.t.Fatal("it ended too early")
			}
			f.later(2 * time.Minute)
			f.srv.SweepHostSessions(context.Background())
		}},
		"sign out": {endConsole, func(f *terminalFixture, _ *browser) {
			f.want(f.tok, http.MethodPost, "/v1/auth/signout", "", 200, "ok")
		}},
		"the console session ran out": {endConsole, func(f *terminalFixture, _ *browser) {
			sess, _, err := f.srv.Auth.Authenticate(context.Background(), "Bearer "+f.tok)
			if err != nil {
				f.t.Fatal(err)
			}
			if err := f.mem.DeleteSession(context.Background(), sess.ID); err != nil {
				f.t.Fatal(err)
			}
			f.srv.SweepHostSessions(context.Background())
		}},
		"sign out everywhere": {endSignOut, func(f *terminalFixture, _ *browser) {
			f.srv.endUserHostSessions(context.Background(), f.owner.ID, endSignOut)
		}},
		"turn off": {wire.ReasonHostOff, func(f *terminalFixture, _ *browser) {
			f.want(f.world.token(f.owner.ID), http.MethodPost, f.hostPath("/ssh-access/off"), "", 204, "")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTerminalFixture(t)
			r := f.connectRelay(f.can("b1"))
			a, session := f.openTerminal(r)
			b := f.page(a)
			b.read()
			c.then(f, b)
			got, err := f.mem.HostSessionByID(context.Background(), session)
			if err != nil || got.State != store.HostSessionEnded || got.EndReason != c.why {
				t.Fatal(got.State, got.EndReason, err)
			}
		})
	}
}

// What the relay or the server cannot do is refused before anything is asked.
func TestTerminalRefused(t *testing.T) {
	f := newTerminalFixture(t)
	path := f.hostPath("/terminals")
	blocked := func(want string) {
		t.Helper()
		if got := f.want(f.tok, http.MethodGet, f.hostPath("/ssh-access"), "", 200, "ok")["terminal"].(map[string]any)["blocked"]; got != want {
			t.Fatal(got)
		}
	}
	f.want(f.tok, http.MethodPost, path, `{}`, 409, "relay_asleep")
	blocked(msgRelayAsleep)
	old := f.connectRelay(f.hello(f.relay, "b1"))
	f.want(f.tok, http.MethodPost, path, `{}`, 409, "relay_old")
	blocked(msgTerminalOld)
	_ = old.ws.CloseNow()
	eventually(t, "the relay is gone", func() bool { return f.srv.relays.conn(f.relay) == nil })
	r := f.connectRelay(f.can("b1"))
	for _, body := range []string{`{"minutes":14}`, `{"minutes":121}`, `{"minutes":"x"}`} {
		f.want(f.tok, http.MethodPost, path, body, 400, "bad_request")
	}
	f.want(f.world.token(f.sc.extra.ID), http.MethodPost, path, `{}`, 404, "not_found")
	// One session at a time, of either kind.
	mine := f.askTerminal()
	terms := f.want(f.tok, http.MethodPost, mine.path+"/terms", "", 200, "ok", sessionKeyHeader, mine.key)["terms"].(string)
	agents, session := f.relayFixture.open(r)
	f.want(f.tok, http.MethodPost, mine.path+"/approve", hostApproval(terms), 409, "conflict", sessionKeyHeader, mine.key)
	// The terminal's messages mean nothing in an agent's session.
	r.say(wire.Message{Type: wire.TypeScreen, Session: session, Bytes: []byte("x")})
	r.say(wire.Message{Type: wire.TypeTyped, Session: session})
	f.want(f.tok, http.MethodPost, agents.path+"/end", "", 204, "")
	r.next(wire.TypeEnd)
	if b, status := f.dialPage(agents, f.tok, nil); b != nil || status != 409 {
		t.Fatal(status)
	}
	// The host has no script.
	terms = f.want(f.tok, http.MethodPost, mine.path+"/terms", "", 200, "ok", sessionKeyHeader, mine.key)["terms"].(string)
	f.want(f.tok, http.MethodPost, mine.path+"/approve", hostApproval(terms), 202, "ok", sessionKeyHeader, mine.key)
	m := r.next(wire.TypeTerminal)
	r.say(wire.Message{Type: wire.TypeFailed, Session: m.Session, Reason: wire.ReasonNoTerminal})
	f.reaches(mine, "failed", wire.ReasonNoTerminal)
	// Deploybot's own server.
	f.srv.ServerHostID = f.sc.host.ID
	f.want(f.tok, http.MethodPost, path, `{}`, 409, "deploybot_host")
}
