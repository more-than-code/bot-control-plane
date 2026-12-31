package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"golang.org/x/time/rate"
)

// The connection of an SSH relay (api-v1 v1.135, docs/spec-ssh-relay.md, "The
// relay"). The relay dials in and proves with a token Google signed for its
// server that it is the one the organization's owner set up.

const (
	// RelaySocketPath is where a relay connects.
	RelaySocketPath = "/relay/v1/ws"
	googleIssuer    = "https://accounts.google.com"
	googleKeysURL   = "https://www.googleapis.com/oauth2/v3/certs"

	relayTokenAge  = 5 * time.Minute
	relayClockSkew = time.Minute
	relayHelloWait = 10 * time.Second
	relayWriteWait = 5 * time.Second
	relayPing      = 5 * time.Second
	relaySeenEvery = time.Minute
	relayKeysWait  = 10 * time.Second
	// relayLostAfter is how long a session outlives the relay's connection.
	relayLostAfter = 30 * time.Second
	relaysStopWait = time.Minute
)

// relayConnectRule counts the attempts to connect per address.
var relayConnectRule = ratelimit.Rule{Kind: "relay-connect", Window: time.Minute, Limit: 20}

// RelayLimits is what one relay may send. Its program is its owner's, so nothing
// that comes from it is trusted. The rows it leaves in the audit log are one
// for each connection, and those of sessions and hosts a person approved.
type RelayLimits struct {
	HourConnections, MinuteMessages, MinuteMegabytes int
}

func (l RelayLimits) rule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "relay-server", Window: time.Hour, Limit: l.HourConnections}
}

// relayPace slows a relay down that sends more than RelayLimits: what comes
// next is read later. It outlives the connection.
type relayPace struct{ messages, bytes *rate.Limiter }

func (l RelayLimits) pace() *relayPace {
	per := func(minute int) *rate.Limiter { return rate.NewLimiter(rate.Limit(float64(minute)/60), minute) }
	return &relayPace{per(l.MinuteMessages), per(l.MinuteMegabytes << 20)}
}

// wait returns when a message of this size may be read.
func (p *relayPace) wait(ctx context.Context, size int) error {
	if err := p.messages.Wait(ctx); err != nil {
		return err
	}
	return p.bytes.WaitN(ctx, size)
}

var errRelayAsleep = errors.New("the relay is not connected")

// relayHub is the relays that are connected and the sessions that go on, in
// memory: one API process holds them.
type relayHub struct {
	mu     sync.Mutex
	conns  map[uuid.UUID]*relayConn   // by relay
	live   map[uuid.UUID]*liveSession // by session
	asked  map[uuid.UUID]*askedTerms  // by session
	used   map[[sha256.Size]byte]time.Time
	pace   map[uuid.UUID]*relayPace // by relay
	limits lazyLimiter
	// pages is how many connections of a terminal a person has.
	pages map[uuid.UUID]int
}

// relayConn is one connection. hello is nil until the relay has said it.
type relayConn struct {
	relay store.Relay // as it was at the start
	ws    *websocket.Conn
	hello *wire.Hello
	write sync.Mutex
	stop  context.CancelFunc
	hosts sync.Mutex // guards hello.Hosts, whose Off follows what the two sides say
}

// liveSession is an opening or open session.
type liveSession struct {
	relay uuid.UUID
	boot  string // the run of the relay that has it
	// lost is since when the relay is gone, zero while it is connected.
	lost  time.Time
	forms []secretForm // what is masked in the running command
	// command is a single command on Deploybot's own server (own_commands.go),
	// and opened says that forms is read.
	command, opened bool
	term            *terminal // nil for anything but a terminal
}

// askedTerms is the last terms made for a request, and who waits for the nonce.
type askedTerms struct {
	relay uuid.UUID
	at    time.Time
	text  string
	nonce chan wire.Message
	on    *askedTurnOn // nil for a session
}

func (h *relayHub) lock() func() {
	h.mu.Lock()
	if h.conns == nil {
		h.pages = map[uuid.UUID]int{}
		h.conns, h.live, h.asked, h.used = map[uuid.UUID]*relayConn{}, map[uuid.UUID]*liveSession{}, map[uuid.UUID]*askedTerms{}, map[[sha256.Size]byte]time.Time{}
		h.pace = map[uuid.UUID]*relayPace{}
	}
	return h.mu.Unlock
}

// conn is the relay's connection once it has said hello, or nil.
func (h *relayHub) conn(relay uuid.UUID) *relayConn {
	defer h.lock()()
	if c := h.conns[relay]; c != nil && c.hello != nil {
		return c
	}
	return nil
}

// host is the connected relay's own entry for a host.
func (c *relayConn) host(id uuid.UUID) (wire.HelloHost, bool) {
	c.hosts.Lock()
	defer c.hosts.Unlock()
	for _, h := range c.hello.Hosts {
		if h.ID == id {
			return h, true
		}
	}
	return wire.HelloHost{}, false
}

func (c *relayConn) setOff(host uuid.UUID, off bool) {
	c.hosts.Lock()
	defer c.hosts.Unlock()
	for i := range c.hello.Hosts {
		if c.hello.Hosts[i].ID == host {
			c.hello.Hosts[i].Off = off
		}
	}
}

// turnOff tells the relay to refuse the host. If that fails the connection
// ends, and the relay hears it when it connects again.
func (c *relayConn) turnOff(ctx context.Context, host uuid.UUID) error {
	err := c.send(ctx, wire.Message{Type: wire.TypeHostOff, HostID: host})
	if err != nil {
		c.stop()
		return err
	}
	c.setOff(host, true)
	return nil
}

// send writes one message to the relay.
func (c *relayConn) send(ctx context.Context, m wire.Message) error {
	if c == nil {
		return errRelayAsleep
	}
	data, err := wire.Encode(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), relayWriteWait)
	defer cancel()
	c.write.Lock()
	defer c.write.Unlock()
	return c.ws.Write(ctx, websocket.MessageText, data)
}

// relayIdentity is what Google says about the server that made the token, and
// when that was.
type relayIdentity struct {
	project, server, account string
	issued                   time.Time
}

// relayIdentity checks the token: Google's signature, the audience and the age.
func (s *Server) relayIdentity(ctx context.Context, token string) (relayIdentity, error) {
	var none relayIdentity
	s.relayKeysOnce.Do(func() {
		if s.RelayKeys == nil {
			s.RelayKeys = oidc.NewRemoteKeySet(oidc.ClientContext(context.WithoutCancel(ctx), &http.Client{Timeout: relayKeysWait}), googleKeysURL)
		}
	})
	id, err := oidc.NewVerifier(googleIssuer, s.RelayKeys, &oidc.Config{SkipClientIDCheck: true, Now: s.now}).Verify(ctx, token)
	if err != nil {
		return none, errors.New("not a token of Google, or expired")
	}
	// Every connection asks for a token of its own with ?n=<random>: Google may
	// answer the same audience with the same token again.
	if len(id.Audience) != 1 {
		return none, errors.New("audience")
	}
	aud, n, _ := strings.Cut(id.Audience[0], "?n=")
	if s.RelayAudience == "" || aud != s.RelayAudience || len(n) < 16 {
		return none, errors.New("audience")
	}
	now := s.now()
	if age := now.Sub(id.IssuedAt); age > relayTokenAge || age < -relayClockSkew {
		return none, errors.New("age")
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		Google   struct {
			Engine struct {
				Project  string `json:"project_id"`
				Instance string `json:"instance_id"`
			} `json:"compute_engine"`
		} `json:"google"`
	}
	if err := id.Claims(&claims); err != nil || !claims.Verified || claims.Email == "" || claims.Google.Engine.Instance == "" || claims.Google.Engine.Project == "" {
		return none, errors.New("not a token of a server")
	}
	return relayIdentity{claims.Google.Engine.Project, claims.Google.Engine.Instance, claims.Email, id.IssuedAt}, nil
}

// useRelayToken takes the token of a relay that is set up, once.
func (s *Server) useRelayToken(token string, issued time.Time) bool {
	key, now := sha256.Sum256([]byte(token)), s.now()
	defer s.relays.lock()()
	for k, until := range s.relays.used {
		if now.After(until) {
			delete(s.relays.used, k)
		}
	}
	if _, again := s.relays.used[key]; again {
		return false
	}
	s.relays.used[key] = issued.Add(relayTokenAge + relayClockSkew)
	return true
}

// RelaySocket serves GET /relay/v1/ws.
func (s *Server) RelaySocket() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := s.limitAllow(r.Context(), &s.relays.limits, relayConnectRule, s.clientIP(r)); !ok {
			writeRetryLimited(w, wait)
			return
		}
		refuse := func(why string) {
			s.logger().Warn("relay refused", "reason", why)
			writeCode(w, "unauthorized", "unauthorized")
		}
		if !s.relaysOn() {
			writeCode(w, "unavailable", msgRelaysOff)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			refuse("no token")
			return
		}
		who, err := s.relayIdentity(r.Context(), token)
		if err != nil {
			refuse(err.Error())
			return
		}
		theirs, err := s.Store.RelaysByServer(r.Context(), who.server)
		if err != nil {
			s.fail(w, err)
			return
		}
		server := store.Relay{ServerID: who.server, GoogleProject: who.project, ServiceAccount: who.account}
		theirs = slices.DeleteFunc(theirs, func(relay store.Relay) bool { return !relay.SameServer(server) })
		if len(theirs) == 0 {
			refuse("not a relay that was set up")
			return
		}
		if ok, wait := s.limitAllow(r.Context(), &s.relays.limits, s.RelayLimits.rule(), who.server); !ok {
			writeRetryLimited(w, wait)
			return
		}
		if !s.useRelayToken(token, who.issued) {
			refuse("used before")
			return
		}
		ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
		defer stop()
		c := &relayConn{stop: stop}
		if c.ws, err = websocket.Accept(w, r, nil); err != nil {
			return
		}
		defer c.ws.CloseNow()
		c.ws.SetReadLimit(wire.MaxMessage)
		s.serveRelay(ctx, c, theirs)
	})
}

func (s *Server) claimRelay(c *relayConn) bool {
	defer s.relays.lock()()
	if s.relays.conns[c.relay.ID] != nil {
		return false
	}
	s.relays.conns[c.relay.ID] = c
	return true
}

// dropRelay forgets the connection. Its sessions have relayLostAfter to be
// taken up again.
func (s *Server) dropRelay(c *relayConn) {
	defer s.relays.lock()()
	if s.relays.conns[c.relay.ID] != c {
		return
	}
	delete(s.relays.conns, c.relay.ID)
	for _, l := range s.relays.live {
		if l.relay == c.relay.ID && l.lost.IsZero() {
			l.lost = s.now()
			if l.term != nil {
				l.term.relayGone(l.lost)
			}
		}
	}
}

// closeRelay ends the relay's connection, if there is one.
func (s *Server) closeRelay(relay uuid.UUID) {
	defer s.relays.lock()()
	if c := s.relays.conns[relay]; c != nil {
		c.stop()
	}
}

// serveRelay takes the connection of a server that is the one of each of theirs.
// Its hello says which relay it is.
func (s *Server) serveRelay(ctx context.Context, c *relayConn, theirs []store.Relay) {
	var pace *relayPace
	read := func(ctx context.Context) (wire.Message, error) {
		typ, data, err := c.ws.Read(ctx)
		if err != nil {
			return wire.Message{}, err
		}
		if typ != websocket.MessageText {
			return wire.Message{}, wire.ErrMessage
		}
		if pace != nil {
			if err := pace.wait(ctx, len(data)); err != nil {
				return wire.Message{}, err
			}
		}
		return wire.Decode(data)
	}
	refused := func(err error) {
		if errors.Is(err, wire.ErrMessage) {
			s.logger().Warn("relay message refused", "relay_id", c.relay.ID.String(), "reason", err.Error())
			_ = c.ws.Close(websocket.StatusPolicyViolation, err.Error())
		}
	}
	first, cancel := context.WithTimeout(ctx, relayHelloWait)
	m, err := read(first)
	cancel()
	if err != nil {
		refused(err)
		return
	}
	mine := -1
	if m.Type == wire.TypeHello && wire.Readable(m.Hello.Boot, 100) {
		mine = slices.IndexFunc(theirs, func(relay store.Relay) bool { return relay.ID == m.Hello.Relay })
	}
	if mine < 0 {
		_ = c.ws.Close(websocket.StatusPolicyViolation, "say hello first, with this relay's id")
		return
	}
	c.relay = theirs[mine]
	if !s.claimRelay(c) {
		_ = c.ws.Close(websocket.StatusTryAgainLater, "this relay is already connected")
		return
	}
	defer s.dropRelay(c)
	pace = s.paceOf(c.relay.ID)
	// Read after the claim: from now on a new setup, and the switch for every
	// relay, close this connection.
	err = s.proveRelay(ctx, c)
	if errors.Is(err, errRelayUnusable) {
		s.logger().Warn("relay refused", "relay_id", c.relay.ID.String(), "reason", err.Error())
		_ = c.ws.Close(websocket.StatusPolicyViolation, msgRelayTaken)
		return
	}
	if err == nil {
		err = s.relayHello(ctx, c, m.Hello)
	}
	if err != nil {
		s.logger().Error("relay hello failed", "sqlstate", dbErrCode(err))
		return
	}
	go s.watchRelay(ctx, c)
	for {
		m, err := read(ctx)
		if err != nil {
			refused(err)
			return
		}
		if err := s.relayMessage(ctx, c, m); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.logger().Error("relay message not stored", "type", m.Type, "sqlstate", dbErrCode(err))
		}
	}
}

var errRelayUnusable = errors.New("the setup changed, another relay has this server, or relays are off")

// proveRelay notes that the relay's server is the one it says. Drafts of others
// that name the server end.
func (s *Server) proveRelay(ctx context.Context, c *relayConn) error {
	now, err := s.Store.GetRelay(ctx, c.relay.OrgID)
	if errors.Is(err, store.ErrNotFound) || err == nil && (now.ID != c.relay.ID || !now.SameServer(c.relay)) || !s.relaysOn() {
		return errRelayUnusable
	}
	if err != nil {
		return err
	}
	drafts, err := s.Store.ProveRelay(ctx, c.relay.ID, c.relay.ServerID, s.now())
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrConflict) {
		return errRelayUnusable
	}
	for _, r := range drafts {
		s.Audit.Record(ctx, store.AuditRow{OrgID: idPtr(r.OrgID), Action: audit.ActionRelayDelete, Decision: audit.DecisionAllowed, Via: audit.ViaSystem,
			Detail: map[string]any{"relay": r.ID.String(), "reason": "server_not_theirs"}})
	}
	return err
}

func (s *Server) paceOf(relay uuid.UUID) *relayPace {
	defer s.relays.lock()()
	if s.relays.pace[relay] == nil {
		s.relays.pace[relay] = s.RelayLimits.pace()
	}
	return s.relays.pace[relay]
}

// relaysOn is false while the server's owner lets no relay in.
func (s *Server) relaysOn() bool {
	return s.limitValues().Choice(limits.Relays) != limits.RelaysNobody
}

// stopRelays ends every session and closes every relay's connection. What
// starts at the same moment reads relaysOn after it can be seen here.
func (s *Server) stopRelays() {
	ctx, cancel := context.WithTimeout(context.Background(), relaysStopWait)
	defer cancel()
	s.stopOwnCommands(ctx, endRelaysOff, func(store.OwnCommand) bool { return true })
	s.endHostSessions(ctx, endRelaysOff, func(store.HostSession) bool { return true })
	defer s.relays.lock()()
	for _, c := range s.relays.conns {
		c.stop()
	}
}

// watchRelay ends a connection that no longer answers.
func (s *Server) watchRelay(ctx context.Context, c *relayConn) {
	defer c.stop()
	tick := time.NewTicker(relayPing)
	defer tick.Stop()
	seen := s.now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		ping, cancel := context.WithTimeout(ctx, relayPing)
		err := c.ws.Ping(ping)
		cancel()
		if err != nil {
			return
		}
		if now := s.now(); now.Sub(seen) >= relaySeenEvery {
			seen = now
			if err := s.Store.SetRelaySeen(ctx, c.relay.ID, now); err != nil {
				return // the relay was removed, or the database is gone
			}
		}
	}
}

// relayHello takes the relay in: it goes on with the session this same run of
// it has, ends every other one, and hears which hosts are off.
func (s *Server) relayHello(ctx context.Context, c *relayConn, hello *wire.Hello) error {
	active, err := s.Store.ListActiveHostSessions(ctx)
	if err != nil {
		return err
	}
	kept, err := s.keepOwnCommands(ctx, c, hello.Session)
	if err != nil {
		return err
	}
	for _, sess := range active {
		if sess.OrgID != c.relay.OrgID {
			continue
		}
		if sess.ID == hello.Session && s.keepSession(sess.ID, c.relay.ID, hello.Boot) {
			kept = true
			continue
		}
		_ = s.endHostSession(ctx, sess, nil, wire.ReasonLost)
	}
	unlock := s.relays.lock()
	c.hello = hello
	unlock()
	if kept {
		// Read again after c.hello is set: a stop from now on tells the relay itself.
		if own, err := s.Store.OwnCommandByID(ctx, hello.Session); err == nil && own.Stopped {
			kept = false
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err // ErrNotFound: it is a session
		}
	}
	if hello.Session != uuid.Nil && !kept {
		if err := c.send(ctx, wire.Message{Type: wire.TypeEnd, Session: hello.Session}); err != nil {
			return nil
		}
	}
	// Read after c.hello is set: a Turn off from now on tells the relay itself.
	relay, err := s.Store.GetRelay(ctx, c.relay.OrgID)
	if err != nil {
		return err
	}
	for _, h := range relay.Hosts {
		if theirs, ok := c.host(h.HostID); ok && h.OffAt != nil && !theirs.Off {
			if err := c.turnOff(ctx, h.HostID); err != nil {
				return nil
			}
		}
	}
	s.logger().Info("relay connected", "relay_id", c.relay.ID.String(), "program", clip(hello.Program, 40), "hosts", len(hello.Hosts))
	s.Audit.Record(ctx, store.AuditRow{OrgID: idPtr(c.relay.OrgID), Action: audit.ActionRelayConnect, Decision: audit.DecisionAllowed, Via: audit.ViaSystem,
		Detail: map[string]any{"relay": c.relay.ID.String(), "program": clip(hello.Program, 40)}})
	return nil
}

func (s *Server) keepSession(id, relay uuid.UUID, boot string) bool {
	defer s.relays.lock()()
	l := s.relays.live[id]
	if l == nil || l.relay != relay || l.boot != boot || !l.lost.IsZero() && s.now().Sub(l.lost) > relayLostAfter {
		return false
	}
	l.lost = time.Time{}
	return true
}

// relayMessage handles one message after the hello. A message about a session
// that is not this relay's is dropped.
func (s *Server) relayMessage(ctx context.Context, c *relayConn, m wire.Message) error {
	if m.Result != nil {
		cutOutput(&m.Result.Stdout)
		cutOutput(&m.Result.Stderr)
	}
	unlock := s.relays.lock()
	asked, live := s.relays.asked[m.Session], s.relays.live[m.Session]
	var forms []secretForm
	if live != nil {
		forms = live.forms
	}
	turnOn := m.Type == wire.TypeTurnedOn || m.Type == wire.TypeFailed && asked != nil && asked.on != nil
	unlock()
	if turnOn {
		return s.turnOnAnswered(ctx, c, m)
	}
	if m.Type == wire.TypeNonce || m.Type == wire.TypeFailed && live == nil {
		if asked != nil && asked.relay == c.relay.ID {
			select {
			case asked.nonce <- m:
			default: // nobody waits any more
			}
		}
		return nil
	}
	mine := live != nil && live.relay == c.relay.ID
	if mine && live.command {
		return s.ownCommandMessage(ctx, c, m, live)
	}
	now := s.now()
	if m.Type == wire.TypeOpened {
		if mine {
			err := s.hostSessionOpened(ctx, m, now)
			if err == nil && live.term != nil {
				live.term.opened(now)
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
			// The relay says it again when it connects again.
			if sess, err := s.Store.HostSessionByID(ctx, m.Session); err != nil || sess.State == store.HostSessionOpen {
				return err
			}
			s.forgetLive(m.Session)
		}
		// It ended while the relay was opening it.
		return c.send(ctx, wire.Message{Type: wire.TypeEnd, Session: m.Session})
	}
	if !mine {
		return nil
	}
	switch m.Type {
	case wire.TypeScreen, wire.TypeTyped:
		return s.terminalMessage(ctx, c, m, live.term)
	case wire.TypeFailed:
		sess, err := s.Store.HostSessionByID(ctx, m.Session)
		if err != nil {
			return err
		}
		s.failHostSession(ctx, sess, m.Reason)
	case wire.TypeEnded:
		sess, err := s.Store.HostSessionByID(ctx, m.Session)
		if err != nil {
			return err
		}
		_ = s.endHostSession(ctx, sess, nil, m.Reason)
	case wire.TypeOutput:
		return s.Store.SetHostCommandOutput(ctx, m.Session, m.Result.Number, hostOutput(m.Result.Stdout, forms, true), hostOutput(m.Result.Stderr, forms, true), now)
	case wire.TypeResult:
		return s.Store.FinishHostCommand(ctx, m.Session, hostCommandEnd(*m.Result, forms, now))
	}
	return nil
}

// cutOutput keeps no more of an output than the relay's program sends.
func cutOutput(out *wire.Output) {
	out.Head, out.Tail = out.Head[:min(len(out.Head), wire.KeepOutput)], out.Tail[max(0, len(out.Tail)-wire.KeepOutput):]
	out.Cut = max(0, out.Cut)
}

// relayNonce asks the relay for a nonce for the session's request.
func (s *Server) relayNonce(ctx context.Context, c *relayConn, session uuid.UUID) (string, error) {
	ask := &askedTerms{relay: c.relay.ID, at: s.now(), nonce: make(chan wire.Message, 1)}
	unlock := s.relays.lock()
	s.relays.asked[session] = ask
	unlock()
	if err := c.send(ctx, wire.Message{Type: wire.TypeNonce, Session: session}); err != nil {
		return "", errRelayAsleep
	}
	wait := time.NewTimer(relayWriteWait)
	defer wait.Stop()
	select {
	case m := <-ask.nonce:
		if m.Type != wire.TypeNonce || len(m.Nonce) != wire.NonceLen {
			return "", errors.New("the relay refused")
		}
		return m.Nonce, nil
	case <-wait.C:
		return "", errRelayAsleep
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// clip is text from outside for a log line or an audit row.
func clip(text string, limit int) string {
	if !wire.Readable(text, limit) {
		return "?"
	}
	return text
}
