package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// A terminal in the console that the person types in (api-v1 v1.155,
// docs/spec-ssh-terminal.md): a host session of the person, which only the
// browser tab that asked for it can use. This API passes the bytes on.

const (
	// terminalReason stands where an agent's session has its reason.
	terminalReason = "Terminal"

	// terminalSockets is how many connections a person may have at once: one is
	// in use, the others are pages that connect again.
	terminalSockets  = 4
	terminalKeyWait  = 10 * time.Second
	terminalWrite    = 30 * time.Second // for a phone on a slow network
	terminalPing     = 15 * time.Second
	terminalLastWait = 5 * time.Second // for the end of the screen after exit
	// maxTerminalText bounds what the page says besides input.
	maxTerminalText = 1 << 10

	msgTerminalKey     = "this terminal was opened in another browser tab, and only that one can use it"
	msgTerminalOld     = "the relay's server needs its new version before it can open a terminal"
	msgTerminalNotHere = "the terminal is not open, or the relay is connecting again"
	msgTerminalMany    = "too many connections to terminals; close some pages"
)

// terminalView is what the host's page offers.
type terminalView struct {
	Allowed bool   `json:"allowed"` // the host can have one
	Blocked string `json:"blocked"` // why it cannot be opened now, or ""
	Minutes int    `json:"minutes"` // the length to start with
}

func (s *Server) viewTerminal(relay store.Relay, host store.Host, conn *relayConn) terminalView {
	_, set := relay.Host(host.ID)
	out := terminalView{Allowed: set && s.ServerHostID != uuid.Nil && host.ID != s.ServerHostID, Minutes: s.HostSessions.Minutes}
	if out.Allowed {
		if _, out.Blocked = relayProblem(relay, host, conn); out.Blocked == "" {
			_, out.Blocked = s.terminalProblem(conn)
		}
	}
	return out
}

// terminalProblem is why a relay that has the host cannot open a terminal: a
// code and its message, or "" twice.
func (s *Server) terminalProblem(conn *relayConn) (code, msg string) {
	switch {
	case conn == nil:
		return "relay_asleep", s.asleepText()
	case !conn.can(wire.CanTerminal):
		return "relay_old", msgTerminalOld
	}
	return "", ""
}

// handleTerminalCreate is POST /v1/hosts/{id}/terminals {"minutes"}. It opens
// nothing until the person approves it on the approval page.
func (s *Server) handleTerminalCreate(w http.ResponseWriter, r *http.Request) {
	p, host, relay, ok := s.sshAccessHost(w, r, audit.ActionHostSessAsk)
	if !ok {
		return
	}
	var body struct {
		Minutes *int `json:"minutes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	minutes := s.HostSessions.Minutes
	if body.Minutes != nil {
		minutes = *body.Minutes
	}
	if minutes < wire.MinMinutes || minutes > wire.MaxMinutes {
		writeCode(w, "bad_request", fmt.Sprintf("minutes must be %d to %d", wire.MinMinutes, wire.MaxMinutes))
		return
	}
	if s.refuseOwnHost(w, host.ID) {
		return
	}
	if !s.relaysOn() {
		writeCode(w, "unavailable", msgRelaysOff)
		return
	}
	conn := s.relays.conn(relay.ID)
	if code, msg := relayProblem(relay, host, conn); code != "" {
		s.refuseOffRelay(w, code, msg, host)
		return
	}
	if code, msg := s.terminalProblem(conn); code != "" {
		writeCode(w, code, msg)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.hostSessionLimits, s.HostSessions.rule(), p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	sess, id, key, ok := s.storeHostSession(w, r, p, store.HostSession{OrgID: host.OrgID, HostID: host.ID, Via: audit.ViaConsole, Reason: terminalReason, Minutes: minutes})
	if !ok {
		return
	}
	writeOK(w, http.StatusCreated, map[string]any{"request_id": id, "session_key": key, "expires_at": sess.ExpiresAt.UTC(), "minutes": minutes})
}

// terminalOf is the terminal of a session that is opening or open, or nil.
func (s *Server) terminalOf(session uuid.UUID) *terminal {
	defer s.relays.lock()()
	if l := s.relays.live[session]; l != nil {
		return l.term
	}
	return nil
}

// terminalStop is why an active terminal may not go on, or "".
func (s *Server) terminalStop(ctx context.Context, sess store.HostSession, now time.Time) (string, error) {
	term := s.terminalOf(sess.ID)
	if term == nil {
		return "", nil
	}
	if lives, err := s.Store.SessionLives(ctx, term.console, now); err != nil {
		return "", err
	} else if !lives {
		return endConsole, nil
	}
	if until := term.awayUntil(s.HostSessions.Away); sess.State == store.HostSessionOpen && until != nil && now.After(*until) {
		return endAway, nil
	}
	return "", nil
}

// endTerminalsOf ends what a console session opened that is signed out.
func (s *Server) endTerminalsOf(ctx context.Context, console uuid.UUID) {
	s.endHostSessions(context.WithoutCancel(ctx), endConsole, func(sess store.HostSession) bool {
		term := s.terminalOf(sess.ID)
		return term != nil && term.console == console
	})
}

// terminalMessage is what the relay c says about an open terminal.
func (s *Server) terminalMessage(ctx context.Context, c *relayConn, m wire.Message, term *terminal) error {
	if term == nil {
		return nil
	}
	seen, ok := int64(-1), false
	if m.Type == wire.TypeScreen {
		seen, ok = term.show(m.At, m.Bytes)
	} else {
		seen, ok = term.progress(c, m.At, m.Taken, m.Refused, s.now())
	}
	if !ok {
		s.logger().Warn("relay message refused", "relay_id", c.relay.ID.String(), "reason", "the count of "+m.Type+" cannot be")
		c.stop()
		return nil
	}
	if seen >= 0 {
		_ = c.send(ctx, wire.Message{Type: wire.TypeSeen, Session: m.Session, At: seen})
	}
	return nil
}

// terminalPages counts a person's connections. It is false when there are too
// many.
func (s *Server) terminalPages(user uuid.UUID, change int) bool {
	defer s.relays.lock()()
	n := s.relays.pages[user] + change
	if n > terminalSockets {
		return false
	}
	if s.relays.pages[user] = n; n <= 0 {
		delete(s.relays.pages, user)
	}
	return true
}

// handleTerminal is GET /v1/host-sessions/{id}/terminal: the websocket of the
// page that asked for the terminal. Its first message holds the session key.
// Then binary messages are input and screen, text messages are JSON.
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	// A browser sends the cookie from any site, and it cannot send the header
	// that guards the writes, so the origin decides.
	origin := r.Header.Values("Origin")
	if _, cookie := s.credential(r); !cookie || len(origin) != 1 || origin[0] != s.consoleOrigin() {
		writeCode(w, "forbidden", "forbidden")
		return
	}
	own, ok := s.loadOwnHostSession(w, r, true)
	if !ok {
		return
	}
	term := s.terminalOf(own.sess.ID)
	if term == nil || own.sess.State != store.HostSessionOpen {
		writeCode(w, "conflict", msgTerminalNotHere)
		return
	}
	if !s.terminalPages(own.p.User.ID, 1) {
		writeCode(w, "rate_limited", msgTerminalMany)
		return
	}
	defer s.terminalPages(own.p.User.ID, -1)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(wire.MaxPiece)
	ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
	defer stop()

	first, cancel := context.WithTimeout(ctx, terminalKeyWait)
	said, _, err := readTerminal(first, ws)
	cancel()
	if err != nil || said.Type != "key" || !own.keyOK(said.Key) {
		_ = ws.Close(closeNoKey, "")
		return
	}
	page := newTerminalPage()
	if !term.connect(page) {
		_ = ws.Close(closeWaiting, "")
		return
	}
	defer func() {
		if relay, at := term.disconnect(page, s.now()); relay != nil {
			_ = relay.send(ctx, wire.Message{Type: wire.TypeSeen, Session: own.sess.ID, At: at})
		}
	}()
	go func() {
		defer stop()
		writeTerminal(ctx, ws, term, page)
	}()
	go pingTerminal(ctx, ws, stop)
	if why := s.readPage(ctx, ws, own.sess.ID, term, page); why != 0 {
		_ = ws.Close(why, "")
	}
}

// terminalSaid is a text message of the page.
type terminalSaid struct {
	Type    string `json:"type"` // key, size or seen
	Key     string `json:"key"`
	Columns int    `json:"columns"`
	Rows    int    `json:"rows"`
	At      int64  `json:"at"`
}

var errTerminalText = errors.New("not a message of the terminal's page")

// readTerminal is the page's next message: input, or what it said.
func readTerminal(ctx context.Context, ws *websocket.Conn) (said terminalSaid, input []byte, err error) {
	kind, data, err := ws.Read(ctx)
	if err != nil || kind == websocket.MessageBinary {
		return said, data, err
	}
	if len(data) > maxTerminalText || json.Unmarshal(data, &said) != nil {
		return said, nil, errTerminalText
	}
	return said, nil, nil
}

// readPage passes on what the page says until its connection ends. It returns
// the code to close it with, or 0 when it is closed.
func (s *Server) readPage(ctx context.Context, ws *websocket.Conn, session uuid.UUID, term *terminal, page *terminalPage) websocket.StatusCode {
	for {
		said, input, err := readTerminal(ctx, ws)
		if err != nil && !errors.Is(err, errTerminalText) {
			return 0
		}
		var relay *relayConn
		m := wire.Message{Session: session}
		switch {
		case err != nil:
			return websocket.StatusPolicyViolation
		case len(input) > 0:
			if why := typeTerminal(ctx, session, term, page, input); why != 0 {
				return why
			}
			continue
		case said.Type == "seen":
			relay, m.Type, m.At = term.sawUpTo(page, said.At), wire.TypeSeen, said.At
		case said.Type == "size":
			size := wire.Size{Columns: said.Columns, Rows: said.Rows}
			if !size.OK() {
				return websocket.StatusPolicyViolation
			}
			relay, m.Type, m.Size = term.relayOf(page), wire.TypeSize, &size
		default:
			return websocket.StatusPolicyViolation
		}
		if relay != nil {
			_ = relay.send(ctx, m)
		}
	}
}

// typeTerminal sends input to the relay, each piece after the one before.
func typeTerminal(ctx context.Context, session uuid.UUID, term *terminal, page *terminalPage, input []byte) websocket.StatusCode {
	term.send.Lock()
	defer term.send.Unlock()
	relay, m, why := term.typeIn(page, input)
	if why == websocket.StatusNormalClosure {
		return 0
	}
	if why != 0 {
		return why
	}
	// If it does not arrive, the relay's connection is lost and the page hears
	// how far its input got when it connects again.
	m.Session = session
	if err := relay.send(ctx, m); err != nil {
		relay.stop()
	}
	return 0
}

// writeTerminal brings the page the state and the screen until its connection
// or the terminal ends.
func writeTerminal(ctx context.Context, ws *websocket.Conn, term *terminal, page *terminalPage) {
	put := func(ctx context.Context) (more bool, err error) {
		state, screen := term.next(page)
		if state == nil && screen == nil {
			return false, nil
		}
		ctx, cancel := context.WithTimeout(ctx, terminalWrite)
		defer cancel()
		if state == nil {
			return true, ws.Write(ctx, websocket.MessageBinary, screen)
		}
		text, err := json.Marshal(state)
		if err != nil {
			return false, err
		}
		return true, ws.Write(ctx, websocket.MessageText, text)
	}
	for {
		select {
		case why := <-page.over:
			if why == closeEnded { // the last words of the shell
				last, cancel := context.WithTimeout(ctx, terminalLastWait)
				for more, err := true, error(nil); more && err == nil; {
					more, err = put(last)
				}
				cancel()
			}
			_ = ws.Close(why, "")
			return
		case <-ctx.Done():
			return
		default:
		}
		more, err := put(ctx)
		if err != nil {
			return
		}
		if more {
			continue
		}
		select {
		case why := <-page.over:
			page.over <- why
		case <-page.wake:
		case <-ctx.Done():
			return
		}
	}
}

// pingTerminal ends a connection whose other end is gone, such as a phone that
// looks at another app.
func pingTerminal(ctx context.Context, ws *websocket.Conn, stop func()) {
	defer stop()
	tick := time.NewTicker(terminalPing)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		ping, cancel := context.WithTimeout(ctx, terminalWrite)
		err := ws.Ping(ping)
		cancel()
		if err != nil {
			return
		}
	}
}
