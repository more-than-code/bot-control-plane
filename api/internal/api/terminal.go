package api

import (
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// terminal is an approved terminal while it is opening or open, in memory
// only: what is typed and shown is stored nowhere (docs/spec-ssh-terminal.md).
// Input and screen are counted in bytes from the start of the terminal.
type terminal struct {
	console uuid.UUID // the console session it belongs to

	// send keeps the pieces of input in order on their way to the relay.
	send sync.Mutex

	mu   sync.Mutex
	over bool
	// relay is nil while it is gone, and until it said after its return how far
	// the input got.
	relay *relayConn
	page  *terminalPage
	pages int       // how many have connected so far
	away  time.Time // since when there is no page

	// screen is the last of what was shown. It ends at shown.
	screen []byte
	shown  int64
	seen   int64 // what the relay was told

	input int64 // the end of what was taken from the page
	// taken and typed are what the relay said: how far the input reached it and
	// how far the host got.
	taken, typed int64
	// The input from lostFrom to lostTo went down with the relay's connection, or
	// the relay refused it.
	lostFrom, lostTo int64
}

// terminalPage is one connection of a browser.
type terminalPage struct {
	sent int64 // the screen up to here is on its way
	done int64 // what the page was last told of its input
	said bool  // the first state was sent
	wake chan struct{}
	over chan websocket.StatusCode // why it closes, once
}

// Why the API closes a page's connection, besides the protocol's own codes.
const (
	closeNoKey    websocket.StatusCode = 4001 // no key came, or a wrong one
	closeReplaced websocket.StatusCode = 4002 // the same terminal goes on in another page
	closeEnded    websocket.StatusCode = 4003 // the terminal ended
	closeWaiting  websocket.StatusCode = 4004 // the relay is gone for now: connect again
)

func newTerminal(console uuid.UUID, relay *relayConn, now time.Time) *terminal {
	return &terminal{console: console, relay: relay, away: now}
}

func newTerminalPage() *terminalPage {
	return &terminalPage{done: -1, wake: make(chan struct{}, 1), over: make(chan websocket.StatusCode, 1)}
}

func (p *terminalPage) tell() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// connect gives the terminal to p. Whoever had it loses it. It reports whether
// p can go on.
func (t *terminal) connect(p *terminalPage) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over || t.relay == nil {
		return false
	}
	if t.page != nil {
		t.page.over <- closeReplaced
	}
	t.page = p
	t.pages++
	// The page starts with an empty screen.
	p.sent = t.shown - int64(min(len(t.screen), wire.MaxWaiting))
	return true
}

// drop takes the terminal from its page, if it has one. The caller holds t.mu.
func (t *terminal) drop(why websocket.StatusCode, now time.Time) {
	if t.page != nil {
		t.page.over <- why
		t.page, t.away = nil, now
		t.seen = t.shown
	}
}

// disconnect is the end of p's connection. The relay it returns, if any, is
// to hear that the screen was seen up to at: nobody else says so now.
func (t *terminal) disconnect(p *terminalPage, now time.Time) (relay *relayConn, at int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page != p {
		return nil, 0
	}
	t.page, t.away, t.seen = nil, now, t.shown
	return t.relay, t.seen
}

// opened starts the time that the terminal waits for its page.
func (t *terminal) opened(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.away = now
}

// relayGone is a loss of the relay's connection. The page connects again, so
// that it never types on over a hole.
func (t *terminal) relayGone(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.relay = nil
	t.drop(closeWaiting, now)
}

// end is the end of the terminal.
func (t *terminal) end(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.over = true
	t.drop(closeEnded, now)
}

// awayUntil is when it ends if nobody comes back, or nil while there is a page.
func (t *terminal) awayUntil(wait time.Duration) *time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page != nil {
		return nil
	}
	until := t.away.Add(wait)
	return &until
}

// counts is what the audit row of the end says.
func (t *terminal) counts() (pages int, typed, shown int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pages, t.input, t.shown
}

// show takes a piece of the screen from the relay. It returns what the relay
// is to hear as seen, or -1, and false when the relay sent more than it may.
func (t *terminal) show(at int64, b []byte) (seen int64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if at > t.shown { // never from our relay
		return -1, false
	}
	if at+int64(len(b)) <= t.shown {
		return t.seen, true // it did not hear it the first time
	}
	b = b[t.shown-at:]
	if t.page != nil && t.shown+int64(len(b))-t.seen > wire.MaxWaiting {
		return -1, false
	}
	// Old screen goes in large steps, but none that the page still waits for.
	if len(t.screen) >= 2*wire.MaxWaiting {
		keep := t.shown - wire.MaxWaiting
		if t.page != nil {
			keep = min(keep, t.page.sent)
		}
		t.screen = append(t.screen[:0], t.screen[len(t.screen)-int(t.shown-keep):]...)
	}
	t.screen = append(t.screen, b...)
	t.shown += int64(len(b))
	if t.page != nil {
		t.page.tell()
		return -1, true
	}
	t.seen = t.shown
	return t.seen, true
}

// progress is what the relay says about the input. After a loss of the
// connection it is the first thing c says, and then the relay is to hear again
// how much of the screen was seen: seen is that, or -1. When it refused a piece
// the page connects again and hears what is lost, as after such a loss.
func (t *terminal) progress(c *relayConn, typed, taken int64, refused bool, now time.Time) (seen int64, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case typed > taken || taken > t.input:
		return -1, false
	case taken < t.taken || typed < t.typed && !refused:
		return -1, true // written before a loss of the connection, sent after it
	}
	t.taken, t.typed, seen = taken, max(t.typed, typed), -1
	if (t.relay == nil || refused) && !t.over {
		t.drop(closeWaiting, now)
		t.relay, t.lostFrom, t.lostTo, seen = c, taken, t.input, t.seen
	}
	if t.page != nil {
		t.page.tell()
	}
	return seen, true
}

// waiting is how much input is still on its way to the host. The caller holds
// t.mu.
func (t *terminal) waiting() int64 {
	from := t.taken
	if from <= t.lostFrom {
		from = t.lostTo
	}
	return t.taken - t.typed + t.input - from
}

// typeIn takes the bytes b of input from p. m brings them to relay. why is not
// 0 when p's connection has to end instead.
func (t *terminal) typeIn(p *terminalPage, b []byte) (relay *relayConn, m wire.Message, why websocket.StatusCode) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.page != p:
		return nil, m, websocket.StatusNormalClosure // p was told why
	case t.waiting()+int64(len(b)) > wire.MaxWaiting:
		// The page keeps to the bound. Leaving out one piece and taking the next
		// would type something that nobody wrote.
		return nil, m, websocket.StatusPolicyViolation
	}
	m = wire.Message{Type: wire.TypeInput, At: t.input, Bytes: b}
	if t.input == t.lostTo && t.lostFrom < t.lostTo {
		// The person was told of the hole: this goes on behind it.
		m.Skip, m.Taken = true, t.lostFrom
	}
	t.input += int64(len(b))
	return t.relay, m, 0
}

// sawUpTo is what p has drawn. relay is nil when there is nothing new.
func (t *terminal) sawUpTo(p *terminalPage, at int64) (relay *relayConn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page != p || at <= t.seen || at > p.sent {
		return nil
	}
	t.seen = at
	return t.relay
}

// relayOf is the relay while p has the terminal.
func (t *terminal) relayOf(p *terminalPage) *relayConn {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.page != p {
		return nil
	}
	return t.relay
}

// terminalState is what the page hears besides the screen. All but Typed come
// once, as the first message.
type terminalState struct {
	Type string `json:"type"` // state
	// Screen is the place of the first byte of screen that follows. Up to
	// Replay it was shown before.
	Screen *int64 `json:"screen,omitempty"`
	Replay *int64 `json:"replay,omitempty"`
	// Input is the place of the next byte that the page types. What it typed
	// before and that is after Reached is lost.
	Input   *int64 `json:"input,omitempty"`
	Reached *int64 `json:"reached,omitempty"`
	// Typed is the place up to which no input waits any more: the page keeps
	// its input within wire.MaxWaiting of it.
	Typed int64 `json:"typed"`
}

// next is what p is to get now: a state, a piece of the screen, or neither.
func (t *terminal) next(p *terminalPage) (*terminalState, []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	done := t.input - t.waiting()
	if !p.said {
		p.said, p.done = true, done
		screen, replay, input, reached := p.sent, t.shown, t.input, t.input
		if t.input == t.lostTo {
			reached = t.lostFrom
		}
		return &terminalState{Type: "state", Screen: &screen, Replay: &replay, Input: &input, Reached: &reached, Typed: done}, nil
	}
	if done != p.done {
		p.done = done
		return &terminalState{Type: "state", Typed: done}, nil
	}
	left := t.shown - p.sent
	if left == 0 {
		return nil, nil
	}
	from := len(t.screen) - int(left)
	piece := append([]byte(nil), t.screen[from:from+int(min(left, wire.MaxPiece))]...)
	p.sent += int64(len(piece))
	return nil, piece
}
