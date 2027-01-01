package api

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Host sessions (api-v1 v1.135, docs/spec-ssh-relay.md): an agent asks to run
// commands on one host, the person approves on the approval page, and the
// relay checks that approval itself. This API only passes it on.

const (
	hostSessionPage = "/host-session/"
	// approveOrigin is the approval page, a site this server does not serve.
	approveOrigin = "https://approve.deploybot.dev"
	// sessionKeyHeader carries the key that only the asking agent holds.
	sessionKeyHeader = "X-Session-Key"

	// hostOpeningWait is how long the relay may take to log in.
	hostOpeningWait = time.Minute
	// hostEndGrace is how long after its end time the relay may still say how
	// a session ended.
	hostEndGrace    = 10 * time.Second
	hostSessionTick = 5 * time.Second
	// hostSinceSlack is what a reader gets twice, so that a change stored while
	// it read is not missed.
	hostSinceSlack = 2 * time.Second
	// hostReadMax is about how much text one read of the page holds.
	hostReadMax = 2 << 20
	// maxPasskeyAnswer is far more than a passkey's answer needs.
	maxPasskeyAnswer = 16 << 10

	msgSessionAgent   = "only an agent connected over MCP asks for a session"
	msgSessionReason  = "say why in reason: 1 to 200 characters of plain text"
	msgSessionKey     = "the session key is missing or wrong; only the answer to the request held it"
	msgSessionNotOpen = "the session is not open"
	msgNoRelay        = "commands on a host are not available: this organization has no SSH relay. Its owner sets one up on the organization's page, tab SSH"
	msgNotOnRelay     = "this host is not set up for the relay. The owner sets it up on the organization's page, tab SSH"
	msgHostOff        = "SSH access to this host is turned off. The owner turns it on again on the host's page, tab SSH"
	msgHostRenamed    = "the host's name or address changed since the relay was set up; the owner puts a new file on the relay"
	msgRelayAsleep    = "the relay is not connected; if it is not back in a few minutes, start its server in Google Cloud"
	msgRelaysOff      = "SSH relays are turned off on this Deploybot server"
	msgDeploybotHost  = "the host that runs Deploybot takes no sessions; ask for one command at a time with request_host_command"
	msgHostUnknown    = "this server does not know which host it runs on (BOT_API_SERVER_HOST), so host sessions are off"
	msgCommand        = "command must be 1 to 16000 characters of text"
	msgCommandSeconds = "timeout_seconds must be 1 to 900"
	msgCommandBusy    = "a command is still running; read the session until it has ended"
	msgSessionBusy    = "another session of this organization is open; end it first"
	msgTermsOld       = "these terms are not the last ones made for this request; open the request again"
)

// Why a session ended, besides the reasons of wire.
const (
	endSignOut      = "signout_all"
	endConnection   = "connection_removed"
	endRole         = "role"
	endAway         = "away"    // nobody came back to the terminal
	endConsole      = "signout" // the console session of the terminal ended
	endRelayChanged = "relay_changed"
	endRelaysOff    = "relays_off"
)

// HostSessionLimits is what the sessions over a relay may use (config/relay.go).
type HostSessionLimits struct {
	Minutes      int           // a session's length when the agent names none
	RequestTTL   time.Duration // how long a request can be answered
	PersonHour   int           // requests of one person in an hour
	Commands     int           // commands of one session
	CommandsKeep time.Duration // how long commands and outputs are kept
	Away         time.Duration // how long a terminal waits for its page
	Held         time.Duration // how long an output on Deploybot's own server waits for the person
}

func (l HostSessionLimits) rule() ratelimit.Rule {
	return ratelimit.Rule{Kind: "host-session", Window: time.Hour, Limit: l.PersonHour}
}

func relayHostAddress(h store.RelayHost) string {
	addr, err := netip.ParseAddr(h.Address)
	if err != nil {
		return ""
	}
	return netip.AddrPortFrom(addr, uint16(h.Port)).String()
}

// relayProblem is why the relay cannot open a session on the host now: a code
// and its message, or "" twice. conn is nil while the relay sleeps.
func relayProblem(relay store.Relay, host store.Host, conn *relayConn) (code, msg string) {
	if relay.ID == uuid.Nil {
		return "host_not_on_relay", msgNoRelay
	}
	entry, ok := relay.Host(host.ID)
	switch {
	case !ok:
		return "host_not_on_relay", msgNotOnRelay
	case relayHostOff(entry, conn):
		return "host_not_on_relay", msgHostOff
	case conn == nil:
		return "", ""
	}
	theirs, ok := conn.host(host.ID)
	switch {
	case !ok:
		return "host_not_on_relay", msgNotOnRelay
	case theirs.Name != host.Name || theirs.Address != relayHostAddress(entry):
		return "host_not_on_relay", msgHostRenamed
	}
	return "", ""
}

// sshReach says whether a session can be asked for on the host: ready, asleep
// (the person starts the relay first), off (set up, but turned off or changed
// since) or none.
func (s *Server) sshReach(relay store.Relay, host store.Host) string {
	conn := s.relays.conn(relay.ID)
	if _, ok := relay.Host(host.ID); !ok || s.ServerHostID == uuid.Nil || host.ID == s.ServerHostID {
		return "none"
	}
	if code, _ := relayProblem(relay, host, conn); code != "" {
		return "off"
	}
	if conn == nil {
		return "asleep"
	}
	return "ready"
}

// refuseOwnHost answers for the host that runs Deploybot itself.
func (s *Server) refuseOwnHost(w http.ResponseWriter, host uuid.UUID) bool {
	switch {
	case s.ServerHostID == uuid.Nil:
		writeCode(w, "unavailable", msgHostUnknown)
	case host == s.ServerHostID:
		writeCode(w, "deploybot_host", msgDeploybotHost)
	default:
		return false
	}
	return true
}

// handleHostSessionCreate is POST /v1/hosts/{id}/session-requests
// {"reason","minutes"}. It opens nothing until the person approves it.
func (s *Server) handleHostSessionCreate(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	if _, ok := s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, audit.ActionHostSessAsk); !ok {
		return
	}
	if !p.agent() || p.Session.GrantID == nil {
		writeCode(w, "forbidden", msgSessionAgent)
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, hostSessionPage)
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a link cannot be made")
		return
	}
	var body struct {
		Reason  string `json:"reason"`
		Minutes *int   `json:"minutes"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	minutes, reason := s.HostSessions.Minutes, strings.TrimSpace(body.Reason)
	if body.Minutes != nil {
		minutes = *body.Minutes
	}
	switch {
	case !wire.Readable(reason, wire.MaxReason):
		writeCode(w, "bad_request", msgSessionReason)
		return
	case minutes < wire.MinMinutes || minutes > wire.MaxMinutes:
		writeCode(w, "bad_request", fmt.Sprintf("minutes must be %d to %d", wire.MinMinutes, wire.MaxMinutes))
		return
	}
	if s.refuseOwnHost(w, host.ID) {
		return
	}
	relay, err := s.Store.GetRelay(r.Context(), host.OrgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if !s.relaysOn() {
		writeCode(w, "unavailable", msgRelaysOff)
		return
	}
	if code, msg := relayProblem(relay, host, s.relays.conn(relay.ID)); code != "" {
		s.refuseOffRelay(w, code, msg, host)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.hostSessionLimits, s.HostSessions.rule(), p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	sess, id, key, ok := s.storeHostSession(w, r, p, store.HostSession{OrgID: host.OrgID, HostID: host.ID, Via: audit.ViaMCP, GrantID: p.Session.GrantID, Reason: reason, Minutes: minutes})
	if !ok {
		return
	}
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": id, "session_key": key, "url": prefix + id, "code": unlockCode(sess.Hash), "expires_at": sess.ExpiresAt.UTC(), "minutes": minutes,
	})
}

// storeHostSession stores p's request in with an id and a key of its own. Only
// the answer holds the two.
func (s *Server) storeHostSession(w http.ResponseWriter, r *http.Request, p principal, in store.HostSession) (sess store.HostSession, id, key string, ok bool) {
	id, hash, err := secret.NewToken()
	if err == nil {
		key, in.KeyHash, err = secret.NewToken()
	}
	if err != nil {
		s.logger().Error("host session id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	in.ID, in.Hash, in.UserID, in.CreatedAt, in.ExpiresAt = uuid.New(), hash, idPtr(p.User.ID), now, now.Add(s.HostSessions.RequestTTL)
	if err := s.Store.CreateHostSession(r.Context(), in); err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, hostSessionRow(in, audit.ActionHostSessAsk, map[string]any{"minutes": in.Minutes}))
	return in, id, key, true
}

// refuseOffRelay names the page where the person can change it.
func (s *Server) refuseOffRelay(w http.ResponseWriter, code, msg string, host store.Host) {
	path := "/orgs/" + host.OrgID.String() + "/relay"
	if msg == msgHostOff {
		path = "/hosts/" + host.ID.String() + "?tab=ssh"
	}
	var payload any
	if page, ok := consolePagePrefix(s.ConsoleOrigin, path); ok {
		payload = map[string]string{"url": page}
	}
	write(w, statusFor(code), code, msg, payload)
}

// hostSessionRow is an audit row about a session, without any text of it.
func hostSessionRow(sess store.HostSession, action string, detail map[string]any) store.AuditRow {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["session"] = sess.ID.String()
	if sess.Terminal() {
		detail["kind"] = sess.Kind()
	}
	return store.AuditRow{OrgID: idPtr(sess.OrgID), HostID: idPtr(sess.HostID), Action: action, Detail: detail}
}

// auditHostSession records what the relay or the server did with a session.
func (s *Server) auditHostSession(ctx context.Context, sess store.HostSession, action string, detail map[string]any) {
	row := hostSessionRow(sess, action, detail)
	row.ActorUserID, row.Decision, row.Via = sess.UserID, audit.DecisionAllowed, audit.ViaSystem
	s.Audit.Record(ctx, row)
}

type ownHostSession struct {
	p    principal
	id   string
	sess store.HostSession
}

// loadOwnHostSession is the caller's own session, while they are still owner
// or admin of its organization. An agent reaches only the ones its own
// connection asked for. Anything else is not_found. In the console the session
// also answers to its own id: the approval page knows only that one.
func (s *Server) loadOwnHostSession(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownHostSession, bool) {
	var out ownHostSession
	p, ok := s.require(w, r)
	if !ok || (consoleOnly && !requireConsole(w, p)) {
		return out, false
	}
	id := r.PathValue("id")
	var sess store.HostSession
	var err error
	if hash, ok := requestHash(id, false); ok {
		sess, err = s.Store.GetHostSession(r.Context(), hash)
	} else if own, bad := uuid.Parse(id); bad == nil && p.Session.Kind == store.KindConsole {
		sess, err = s.Store.HostSessionByID(r.Context(), own)
	} else {
		err = store.ErrNotFound
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return out, false
	}
	mine := err == nil && p.askedFor(sess.UserID, sess.GrantID)
	if mine {
		if mine, err = s.isOrgAdmin(r, sess.OrgID, p.User.ID); err != nil {
			s.fail(w, err)
			return out, false
		}
	}
	if !mine {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	return ownHostSession{p, id, sess}, true
}

// askedFor reports whether a request is the caller's own: the person's in the
// console, and for an agent one that its own connection made.
func (p principal) askedFor(userID, grantID *uuid.UUID) bool {
	if userID == nil || *userID != p.User.ID {
		return false
	}
	return p.Session.Kind == store.KindConsole || p.agent() && p.Session.GrantID != nil && grantID != nil && *p.Session.GrantID == *grantID
}

func (own ownHostSession) keyOK(key string) bool {
	return key != "" && subtle.ConstantTimeCompare(secret.Hash(key), own.sess.KeyHash) == 1
}

type hostSessionView struct {
	RequestID string     `json:"request_id,omitempty"`
	SessionID uuid.UUID  `json:"session_id"`
	HostID    uuid.UUID  `json:"host_id"`
	HostName  string     `json:"host_name"`
	Kind      string     `json:"kind"` // agent or terminal
	State     string     `json:"state"`
	Failure   string     `json:"failure"`
	Code      string     `json:"code"`
	Reason    string     `json:"reason"`
	Minutes   int        `json:"minutes"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	OpenedAt  *time.Time `json:"opened_at"`
	EndsAt    *time.Time `json:"ends_at"`
	EndedAt   *time.Time `json:"ended_at"`
	EndReason string     `json:"end_reason"`
	// SecondsLeft is of an open session.
	SecondsLeft int `json:"seconds_left"`
}

func (s *Server) viewHostSession(id string, sess store.HostSession) hostSessionView {
	now := s.now()
	v := hostSessionView{
		RequestID: id, SessionID: sess.ID, HostID: sess.HostID, HostName: sess.HostName, Kind: sess.Kind(), State: sess.StateAt(now), Failure: sess.Failure,
		Code: unlockCode(sess.Hash), Reason: sess.Reason, Minutes: sess.Minutes, CreatedAt: sess.CreatedAt.UTC(), ExpiresAt: sess.ExpiresAt.UTC(),
		OpenedAt: utcPtr(sess.OpenedAt), EndsAt: utcPtr(sess.EndsAt), EndedAt: utcPtr(sess.EndedAt), EndReason: sess.EndReason,
	}
	if sess.State == store.HostSessionOpen {
		v.SecondsLeft = max(0, int(sess.EndsAt.Sub(now)/time.Second))
	}
	return v
}

type hostOutputView struct {
	Head string `json:"head"`
	Tail string `json:"tail"`
	Cut  int64  `json:"cut"`
}

type hostCommandView struct {
	Number         int            `json:"number"`
	Command        string         `json:"command"`
	TimeoutSeconds int            `json:"timeout_seconds"`
	State          string         `json:"state"`
	ExitCode       *int           `json:"exit_code"`
	Stdout         hostOutputView `json:"stdout"`
	Stderr         hostOutputView `json:"stderr"`
	StartedAt      time.Time      `json:"started_at"`
	FinishedAt     *time.Time     `json:"finished_at"`
}

func viewHostCommands(list []store.HostCommand) []hostCommandView {
	out := make([]hostCommandView, 0, len(list))
	for _, c := range list {
		out = append(out, hostCommandView{c.Number, c.Command, c.Seconds, c.State, c.Exit, hostOutputView(c.Stdout), hostOutputView(c.Stderr), c.StartedAt.UTC(), utcPtr(c.FinishedAt)})
	}
	return out
}

// hostCommandPage is the commands that changed since the reader last looked,
// each one whole. Since is what to send next; More says to read again at once.
type hostCommandPage struct {
	Commands []hostCommandView `json:"commands"`
	Since    time.Time         `json:"since"`
	Now      time.Time         `json:"now"`
	More     bool              `json:"more"`
}

// readHostCommands answers ?since= for a session's commands.
func (s *Server) readHostCommands(w http.ResponseWriter, r *http.Request, sessionID uuid.UUID) (hostCommandPage, bool) {
	now := s.now()
	page := hostCommandPage{Now: now.UTC()}
	var since time.Time
	if v := r.URL.Query().Get("since"); v != "" {
		var err error
		if since, err = time.Parse(time.RFC3339Nano, v); err != nil {
			writeCode(w, "bad_request", "since must be the value of the last answer")
			return page, false
		}
	}
	// A long log comes in parts, in the order of the changes. A part has at
	// least two commands, because the next one starts with this one's last.
	list, more, err := s.Store.ListHostCommands(r.Context(), sessionID, since, hostReadMax)
	if err != nil {
		s.fail(w, err)
		return page, false
	}
	page.Since = now.Add(-hostSinceSlack).UTC()
	if more {
		page.More, page.Since = true, list[len(list)-1].ChangedAt.UTC()
	}
	slices.SortFunc(list, func(a, b store.HostCommand) int { return a.Number - b.Number })
	page.Commands = viewHostCommands(list)
	return page, true
}

// handleHostSessionGet is GET /v1/host-sessions/{id}: the state and, with the
// session key, one command: ?command=<number>, or the newest.
func (s *Server) handleHostSessionGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostSession(w, r, false)
	if !ok {
		return
	}
	out := struct {
		hostSessionView
		Command *hostCommandView `json:"command"`
	}{hostSessionView: s.viewHostSession(own.id, own.sess)}
	key, want := r.Header.Get(sessionKeyHeader), r.URL.Query().Get("command")
	if key == "" && want == "" {
		writeOK(w, http.StatusOK, out)
		return
	}
	if !own.keyOK(key) {
		writeCode(w, "forbidden", msgSessionKey)
		return
	}
	number := 0 // the newest
	if want != "" {
		n, err := strconv.Atoi(want)
		if err != nil || n < 1 || n > math.MaxInt32 {
			writeCode(w, "not_found", "this session has no such command")
			return
		}
		number = n
	}
	command, err := s.Store.GetHostCommand(r.Context(), own.sess.ID, number)
	switch {
	case err == nil:
		out.Command = &viewHostCommands([]store.HostCommand{command})[0]
	case !errors.Is(err, store.ErrNotFound):
		s.fail(w, err)
		return
	case number > 0:
		writeCode(w, "not_found", "this session has no such command")
		return
	}
	writeOK(w, http.StatusOK, out)
}

// handleHostSessionPage is GET /v1/host-sessions/{id}/page, for the person.
// The connection's name and the reason are its own words.
func (s *Server) handleHostSessionPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostSession(w, r, true)
	if !ok {
		return
	}
	ctx, sess := r.Context(), own.sess
	relay, err := s.Store.GetRelay(ctx, sess.OrgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	host, err := s.Store.GetHost(ctx, sess.HostID)
	if err != nil {
		s.fail(w, err)
		return
	}
	org, err := s.Store.GetOrg(ctx, sess.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	projects, err := s.hostProjects(ctx, sess.HostID)
	if err != nil {
		s.fail(w, err)
		return
	}
	log, ok := s.readHostCommands(w, r, sess.ID)
	if !ok {
		return
	}
	conn := s.relays.conn(relay.ID)
	entry, _ := relay.Host(sess.HostID)
	_, blocked := relayProblem(relay, host, conn)
	if sess.Terminal() && blocked == "" {
		_, blocked = s.terminalProblem(conn)
	}
	out := struct {
		hostSessionView
		hostCommandPage
		OrgID     uuid.UUID          `json:"org_id"`
		OrgName   string             `json:"org_name"`
		Address   string             `json:"address"`
		Projects  []hostProject      `json:"projects"`
		Relay     relayStateView     `json:"relay"`
		Blocked   string             `json:"blocked"` // why it cannot be approved any more, or ""
		Client    *hostSessionClient `json:"client"`
		ApproveAt string             `json:"approve_at"`
		// AwayUntil is when an open terminal ends if its page does not come back.
		AwayUntil *time.Time `json:"away_until"`
	}{
		hostSessionView: s.viewHostSession(own.id, sess), hostCommandPage: log, OrgID: org.ID, OrgName: org.Name, Address: relayHostAddress(entry),
		Projects: projects, Relay: s.viewRelayState(relay, conn), Blocked: blocked, ApproveAt: approveOrigin,
	}
	if sess.State == store.HostSessionOpen {
		if term := s.terminalOf(sess.ID); term != nil {
			out.AwayUntil = utcPtr(term.awayUntil(s.HostSessions.Away))
		}
	}
	if sess.ConnectedAt != nil {
		out.Client = &hostSessionClient{sess.ClientName, sess.ConnectedAt.UTC(), utcPtr(sess.LastUsedAt), s.now().Sub(*sess.ConnectedAt) < newConnection}
	}
	writeOK(w, http.StatusOK, out)
}

type hostSessionClient struct {
	Name        string     `json:"name"`
	ConnectedAt time.Time  `json:"connected_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	New         bool       `json:"new"` // younger than a day
}

type hostProject struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Protected bool      `json:"protected"`
}

// hostProjects is every project with access to the host.
func (s *Server) hostProjects(ctx context.Context, hostID uuid.UUID) ([]hostProject, error) {
	access, err := s.Store.ListHostAccess(ctx, hostID)
	if err != nil {
		return nil, err
	}
	out := []hostProject{}
	for _, a := range access {
		project, err := s.Store.GetProject(ctx, a.ProjectID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, hostProject{project.ID, project.Name, project.Protected})
	}
	return out, nil
}

// openHostSessionRequest is loadOwnHostSession for a yes to a request that is
// still open, with the relay that would open it. It writes the refusal.
func (s *Server) openHostSessionRequest(w http.ResponseWriter, r *http.Request) (own ownHostSession, host store.Host, relay store.Relay, conn *relayConn, ok bool) {
	if own, ok = s.loadOwnHostSession(w, r, true); !ok {
		return
	}
	ok = false
	if own.sess.Terminal() && !own.keyOK(r.Header.Get(sessionKeyHeader)) {
		writeCode(w, "forbidden", msgTerminalKey)
		return
	}
	if err := own.sess.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return
	}
	if s.refuseOwnHost(w, own.sess.HostID) {
		return
	}
	host, err := s.Store.GetHost(r.Context(), own.sess.HostID)
	if err == nil {
		relay, err = s.Store.GetRelay(r.Context(), own.sess.OrgID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	conn = s.relays.conn(relay.ID)
	if code, msg := relayProblem(relay, host, conn); code != "" {
		s.refuseOffRelay(w, code, msg, host)
		return
	}
	if conn == nil {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	if own.sess.Terminal() {
		if code, msg := s.terminalProblem(conn); code != "" {
			writeCode(w, code, msg)
			return
		}
	}
	return own, host, relay, conn, true
}

// handleHostSessionTerms is POST /v1/host-sessions/{id}/terms: the terms with
// a fresh nonce of the relay, and the link to the page that shows and signs
// them. They stand after the #, which a browser sends to no server.
func (s *Server) handleHostSessionTerms(w http.ResponseWriter, r *http.Request) {
	own, host, relay, conn, ok := s.openHostSessionRequest(w, r)
	if !ok {
		return
	}
	if own.sess.GrantID == nil && !own.sess.Terminal() {
		writeCode(w, "conflict", store.ErrRequestExpired.Error())
		return
	}
	nonce, err := s.relayNonce(r.Context(), conn, own.sess.ID)
	if errors.Is(err, errRelayAsleep) {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	if err != nil {
		writeCode(w, "conflict", "the relay refused; try again")
		return
	}
	text, err := hostSessionTerms(own.sess, host, relay, nonce)
	if err != nil {
		s.logger().Error("relay terms failed", "session", own.sess.ID.String())
		writeCode(w, "error", "internal error")
		return
	}
	unlock := s.relays.lock()
	if asked := s.relays.asked[own.sess.ID]; asked != nil {
		asked.text = string(text)
	}
	unlock()
	writeOK(w, http.StatusOK, map[string]string{
		"terms": string(text), "url": approveOrigin + "/#" + base64.RawURLEncoding.EncodeToString(text),
	})
}

// hostSessionTerms is what the person signs for sess.
func hostSessionTerms(sess store.HostSession, host store.Host, relay store.Relay, nonce string) ([]byte, error) {
	entry, _ := relay.Host(host.ID)
	address := relayHostAddress(entry)
	if sess.Terminal() {
		return wire.Terminal{
			V: wire.TermsVersion, Act: wire.ActTerminal, Relay: relay.ID, Session: sess.ID, HostID: host.ID, Host: host.Name, Address: address,
			Minutes: sess.Minutes, Nonce: nonce,
		}.Encode()
	}
	agent := sess.ClientName
	if !wire.Readable(agent, 100) {
		agent = "an agent"
	}
	return wire.Terms{
		V: wire.TermsVersion, Relay: relay.ID, Session: sess.ID, HostID: host.ID, Host: host.Name, Address: address,
		Minutes: sess.Minutes, Reason: sess.Reason, GrantID: *sess.GrantID, Agent: agent, Code: unlockCode(sess.Hash), Nonce: nonce,
	}.Encode()
}

// handleHostSessionApprove is POST /v1/host-sessions/{id}/approve
// {"terms","answer"}. The relay decides whether the answer holds.
func (s *Server) handleHostSessionApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Terms  string          `json:"terms"`
		Answer json.RawMessage `json:"answer"`
	}
	own, _, relay, conn, ok := s.openHostSessionRequest(w, r)
	if !ok || !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Answer) == 0 || len(body.Answer) > maxPasskeyAnswer {
		writeCode(w, "bad_request", "answer is missing or too long")
		return
	}
	unlock := s.relays.lock()
	asked := s.relays.asked[own.sess.ID]
	fresh := asked != nil && asked.relay == relay.ID && asked.text != "" && asked.text == body.Terms
	unlock()
	if !fresh {
		writeCode(w, "conflict", msgTermsOld)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	// The relay does one thing at a time.
	undecided, err := s.Store.ListUndecidedOwnCommands(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	if slices.ContainsFunc(undecided, func(c store.OwnCommand) bool {
		return c.OrgID == own.sess.OrgID && c.State == store.OwnCommandRunning
	}) {
		writeCode(w, "conflict", msgOwnBusy)
		return
	}
	err = s.Store.StartHostSession(ctx, own.sess.ID, own.p.User.ID, s.now())
	if errors.Is(err, store.ErrConflict) {
		writeCode(w, "conflict", msgSessionBusy)
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	live, open := &liveSession{relay: relay.ID, boot: conn.hello.Boot}, wire.TypeOpen
	if own.sess.Terminal() {
		live.term, open = newTerminal(own.p.Session.ID, conn, s.now()), wire.TypeTerminal
	}
	unlock = s.relays.lock()
	delete(s.relays.asked, own.sess.ID)
	s.relays.live[own.sess.ID] = live
	unlock()
	s.auditOK(ctx, own.p, hostSessionRow(own.sess, audit.ActionHostSessYes, map[string]any{"minutes": own.sess.Minutes, "client": own.sess.ClientName}))
	// Read after the session can be seen: stopRelays ended it, or this does.
	if !s.relaysOn() {
		_ = s.endHostSession(ctx, own.sess, nil, endRelaysOff)
	} else if err := conn.send(ctx, wire.Message{Type: open, Session: own.sess.ID, Open: &wire.Open{Terms: body.Terms, Answer: body.Answer}}); err != nil {
		s.failHostSession(ctx, own.sess, wire.ReasonRelayAsleep)
	}
	sess, err := s.Store.HostSessionByID(ctx, own.sess.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusAccepted, s.viewHostSession(own.id, sess))
}

// handleHostSessionDecline is POST /v1/host-sessions/{id}/decline.
func (s *Server) handleHostSessionDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostSession(w, r, true)
	if !ok {
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineHostSession(r.Context(), own.sess.ID, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, hostSessionRow(own.sess, audit.ActionHostSessNo, nil))
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// handleHostSessionEnd is POST /v1/host-sessions/{id}/end: for the asking
// person and agent by the id in the link, and for every owner and admin of
// the organization by the session's own id.
func (s *Server) handleHostSessionEnd(w http.ResponseWriter, r *http.Request) {
	var p principal
	var sess store.HostSession
	if id, err := uuid.Parse(r.PathValue("id")); err == nil {
		var ok bool
		if p, ok = s.require(w, r); !ok || !requireConsole(w, p) {
			return
		}
		admin := false
		if sess, err = s.Store.HostSessionByID(r.Context(), id); err == nil {
			admin, err = s.isOrgAdmin(r, sess.OrgID, p.User.ID)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
		if !admin {
			writeCode(w, "not_found", "not found")
			return
		}
	} else {
		own, ok := s.loadOwnHostSession(w, r, false)
		if !ok {
			return
		}
		p, sess = own.p, own.sess
	}
	ctx := context.WithoutCancel(r.Context())
	if sess.State == store.RequestPending && sess.UserID != nil {
		// A request that is not answered is closed, so nobody can approve it:
		// taken back by the agent that asked, declined by a person.
		var err error
		if p.agent() {
			_, err = s.withdrawRequest(ctx, p, sess.Hash)
		} else if err = s.Store.DeclineHostSession(ctx, sess.ID, *sess.UserID, s.now()); err == nil {
			s.auditOK(ctx, p, hostSessionRow(sess, audit.ActionHostSessNo, nil))
		}
		if err == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// It was answered in the meantime: the session it became ends below.
		if !errors.Is(err, store.ErrRequestUsed) && !errors.Is(err, store.ErrRequestExpired) && !errors.Is(err, store.ErrRequestWithdrawn) && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
	}
	if err := s.endHostSession(ctx, sess, &p, wire.ReasonAsked); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleHostSessionCommand is POST /v1/host-sessions/{id}/commands
// {"session_key","command","timeout_seconds"}, for the agent that asked.
func (s *Server) handleHostSessionCommand(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostSession(w, r, false)
	if !ok {
		return
	}
	if !own.p.agent() {
		writeCode(w, "forbidden", "only the agent that asked runs commands")
		return
	}
	var body struct {
		SessionKey string `json:"session_key"`
		Command    string `json:"command"`
		Seconds    *int   `json:"timeout_seconds"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	limit := wire.DefaultTimeout
	if body.Seconds != nil {
		limit = time.Duration(*body.Seconds) * time.Second
	}
	switch {
	case !own.keyOK(body.SessionKey):
		writeCode(w, "forbidden", msgSessionKey)
		return
	case strings.TrimSpace(body.Command) == "" || strings.ContainsRune(body.Command, 0) || !utf8.ValidString(body.Command) || utf8.RuneCountInString(body.Command) > wire.MaxCommand:
		writeCode(w, "bad_request", msgCommand)
		return
	case body.Seconds != nil && (*body.Seconds < 1 || *body.Seconds > int(wire.MaxTimeout/time.Second)):
		writeCode(w, "bad_request", msgCommandSeconds)
		return
	case own.sess.State != store.HostSessionOpen:
		writeCode(w, "conflict", msgSessionNotOpen)
		return
	}
	ctx, now := context.WithoutCancel(r.Context()), s.now()
	why, err := s.hostSessionStop(ctx, own.sess)
	if err != nil {
		s.fail(w, err)
		return
	}
	left := own.sess.EndsAt.Sub(now)
	if why == "" && left < time.Second {
		why = wire.ReasonTime
	}
	if why != "" {
		_ = s.endHostSession(ctx, own.sess, nil, why)
		writeCode(w, "conflict", msgSessionNotOpen)
		return
	}
	relay, err := s.Store.GetRelay(ctx, own.sess.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	conn := s.relays.conn(relay.ID)
	if conn == nil {
		writeCode(w, "relay_asleep", "the relay lost its connection; if it is not back within 30 seconds, the session ends")
		return
	}
	forms, err := s.orgSecretForms(ctx, own.sess.OrgID, own.p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	seconds := int(min(limit, left) / time.Second)
	number, err := s.Store.AddHostCommand(ctx, own.sess.ID, maskHostText(body.Command, forms), seconds, s.HostSessions.Commands, now)
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgCommandBusy)
		return
	case errors.Is(err, store.ErrState):
		writeCode(w, "conflict", msgSessionNotOpen)
		return
	case errors.Is(err, store.ErrTooManyHostCommands):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	unlock := s.relays.lock()
	live := s.relays.live[own.sess.ID]
	if live != nil {
		live.forms = forms
	}
	unlock()
	s.auditOK(ctx, own.p, hostSessionRow(own.sess, audit.ActionHostSessCmd, map[string]any{"command": number}))
	if live == nil || conn.send(ctx, wire.Message{Type: wire.TypeRun, Session: own.sess.ID, Run: &wire.Run{Number: number, Command: body.Command, Seconds: seconds}}) != nil {
		if err := s.Store.FinishHostCommand(ctx, own.sess.ID, store.HostCommand{Number: number, State: store.HostCommandUnknown, FinishedAt: &now}); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.logger().Error("host command not ended", "sqlstate", dbErrCode(err))
		}
	}
	writeOK(w, http.StatusAccepted, map[string]any{"command_id": number, "timeout_seconds": seconds})
}

// --- what the relay says ---------------------------------------------------

func (s *Server) hostSessionOpened(ctx context.Context, m wire.Message, now time.Time) error {
	sess, err := s.Store.HostSessionByID(ctx, m.Session)
	if err != nil {
		return err
	}
	ends := now.Add(time.Duration(sess.Minutes) * time.Minute)
	if m.Until.Before(ends) {
		ends = m.Until
	}
	if err := s.Store.HostSessionOpened(ctx, sess.ID, clip(m.Passkey, 100), now, ends); err != nil {
		return err
	}
	s.auditHostSession(ctx, sess, audit.ActionHostSessOpen, map[string]any{"until": ends.UTC().Format(time.RFC3339), "passkey": clip(m.Passkey, 100)})
	return nil
}

var hostSessionFailures = []string{wire.ReasonRelayAsleep, wire.ReasonRefused, wire.ReasonUnreachable, wire.ReasonHostKey, wire.ReasonLogin, wire.ReasonKeyService, wire.ReasonNoTerminal}

// failHostSession ends an opening session that never opened. The relay's own
// words for a refusal that is none of the listed ones are approval_refused.
func (s *Server) failHostSession(ctx context.Context, sess store.HostSession, reason string) {
	if !slices.Contains(hostSessionFailures, reason) {
		reason = wire.ReasonRefused
	}
	s.forgetLive(sess.ID)
	err := s.Store.FailHostSession(ctx, sess.ID, reason)
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	if err != nil {
		s.logger().Error("host session not failed", "sqlstate", dbErrCode(err))
		return
	}
	s.auditHostSession(ctx, sess, audit.ActionHostSessFail, map[string]any{"reason": reason})
}

func (s *Server) forgetLive(id uuid.UUID) {
	defer s.relays.lock()()
	delete(s.relays.live, id)
}

var hostSessionEnds = []string{wire.ReasonTime, wire.ReasonAsked, wire.ReasonLost, wire.ReasonHostOff, wire.ReasonExit, endSignOut, endConnection, endRole, endRelayChanged, endAway, endConsole, endRelaysOff}

// endHostSession ends an active session here and on the relay, for by, or for
// the reason alone when by is nil. A session that is over stays as it is.
func (s *Server) endHostSession(ctx context.Context, sess store.HostSession, by *principal, why string) error {
	if !slices.Contains(hostSessionEnds, why) {
		why = wire.ReasonLost
	}
	unlock := s.relays.lock()
	var conn *relayConn
	var term *terminal
	if live := s.relays.live[sess.ID]; live != nil {
		term = live.term
		if conn = s.relays.conns[live.relay]; conn != nil && conn.hello == nil {
			conn = nil
		}
		delete(s.relays.live, sess.ID)
	}
	unlock()
	if conn != nil {
		// Without an answer the relay ends it when it connects again, or by itself.
		_ = conn.send(ctx, wire.Message{Type: wire.TypeEnd, Session: sess.ID})
	}
	if term != nil {
		term.end(s.now())
	}
	var user *uuid.UUID
	if by != nil {
		user = &by.User.ID
	}
	err := s.Store.EndHostSession(ctx, sess.ID, user, why, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil // it is over already
	}
	if err != nil {
		s.logger().Error("host session not ended", "sqlstate", dbErrCode(err))
		return err
	}
	detail := map[string]any{"reason": why}
	if term != nil {
		detail["pages"], detail["typed_bytes"], detail["shown_bytes"] = term.counts()
	}
	if by != nil {
		s.auditOK(ctx, *by, hostSessionRow(sess, audit.ActionHostSessEnd, detail))
		return nil
	}
	s.auditHostSession(ctx, sess, audit.ActionHostSessEnd, detail)
	return nil
}

// endHostSessions ends every active session that match accepts.
func (s *Server) endHostSessions(ctx context.Context, why string, match func(store.HostSession) bool) {
	active, err := s.Store.ListActiveHostSessions(ctx)
	if err != nil {
		s.logger().Error("host sessions not read", "sqlstate", dbErrCode(err))
		return
	}
	for _, sess := range active {
		if match(sess) {
			_ = s.endHostSession(ctx, sess, nil, why)
		}
	}
}

func (s *Server) endUserHostSessions(ctx context.Context, userID uuid.UUID, why string) {
	s.stopOwnCommands(ctx, why, func(c store.OwnCommand) bool { return c.UserID != nil && *c.UserID == userID })
	s.endHostSessions(ctx, why, func(sess store.HostSession) bool { return sess.UserID != nil && *sess.UserID == userID })
}

// hostSessionStop is why an active session may not go on, or "".
func (s *Server) hostSessionStop(ctx context.Context, sess store.HostSession) (string, error) {
	if !s.relaysOn() {
		return endRelaysOff, nil
	}
	if sess.UserID == nil {
		return endRole, nil
	}
	if sess.Via == audit.ViaMCP && sess.GrantRevoked {
		return endConnection, nil
	}
	role, err := s.Store.OrgRole(ctx, sess.OrgID, *sess.UserID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if !store.OrgAdmin(role) {
		return endRole, nil
	}
	relay, err := s.Store.GetRelay(ctx, sess.OrgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	entry, ok := relay.Host(sess.HostID)
	switch {
	case !ok:
		return endRelayChanged, nil
	case entry.OffAt != nil:
		return wire.ReasonHostOff, nil
	}
	return "", nil
}

// RunHostSessions watches the sessions until ctx is done.
func (s *Server) RunHostSessions(ctx context.Context) {
	tick := time.NewTicker(hostSessionTick)
	defer tick.Stop()
	for {
		s.SweepHostSessions(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// SweepHostSessions ends the sessions whose time, relay, role or connection is
// gone, and forgets old terms.
func (s *Server) SweepHostSessions(ctx context.Context) {
	now := s.now()
	unlock := s.relays.lock()
	for id, a := range s.relays.asked {
		if now.Sub(a.at) > s.HostSessions.RequestTTL {
			delete(s.relays.asked, id)
		}
	}
	unlock()
	s.sweepOwnCommands(ctx)
	active, err := s.Store.ListActiveHostSessions(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger().Error("host sessions not read", "sqlstate", dbErrCode(err))
		}
		return
	}
	for _, sess := range active {
		why, err := s.hostSessionStop(ctx, sess)
		if err != nil {
			s.logger().Error("host session not checked", "sqlstate", dbErrCode(err))
			continue
		}
		if why == "" {
			if why, err = s.terminalStop(ctx, sess, now); err != nil {
				s.logger().Error("terminal not checked", "sqlstate", dbErrCode(err))
				continue
			}
		}
		unlock := s.relays.lock()
		live := s.relays.live[sess.ID]
		// After a restart of the API nobody can say whose session it is.
		lost := live == nil || !live.lost.IsZero() && now.Sub(live.lost) > relayLostAfter
		unlock()
		opening := sess.State == store.HostSessionOpening
		switch {
		case why != "":
			_ = s.endHostSession(ctx, sess, nil, why)
		case opening && now.Sub(*sess.AnsweredAt) < hostEndGrace:
			// The approval is still being passed on.
		case opening && (lost || now.Sub(*sess.AnsweredAt) > hostOpeningWait):
			// The relay hears it too: it may still get there.
			s.tellEnd(ctx, sess.ID)
			s.failHostSession(ctx, sess, wire.ReasonUnreachable)
		case !opening && lost:
			_ = s.endHostSession(ctx, sess, nil, wire.ReasonLost)
		case !opening && now.After(sess.EndsAt.Add(hostEndGrace)):
			_ = s.endHostSession(ctx, sess, nil, wire.ReasonTime)
		}
	}
}

func (s *Server) tellEnd(ctx context.Context, id uuid.UUID) {
	unlock := s.relays.lock()
	live := s.relays.live[id]
	unlock()
	if live != nil {
		if conn := s.relays.conn(live.relay); conn != nil {
			_ = conn.send(ctx, wire.Message{Type: wire.TypeEnd, Session: id})
		}
	}
}

// SweepHostCommands empties the commands and outputs that are old enough.
func (s *Server) SweepHostCommands(ctx context.Context) {
	if s.HostSessions.CommandsKeep <= 0 {
		return // not set: never empty them all
	}
	before := s.now().Add(-s.HostSessions.CommandsKeep)
	if err := errors.Join(s.Store.ForgetHostCommands(ctx, before), s.Store.ForgetOwnCommands(ctx, before)); err != nil {
		s.logger().Error("host commands not emptied", "sqlstate", dbErrCode(err))
	}
}

// --- masking ---------------------------------------------------------------

// orgSecretForms is every saved secret of the organization's projects, with the
// rule of projectSecretForms over all of them.
func (s *Server) orgSecretForms(ctx context.Context, orgID, userID uuid.UUID) ([]secretForm, error) {
	projects, err := s.Store.ListOrgProjects(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	sets := make([][]secretForm, 0, len(projects))
	opened, closed := false, false
	for _, p := range projects {
		forms, some, left, err := s.openSecretForms(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		opened, closed = opened || some, closed || left
		sets = append(sets, forms)
	}
	if closed && !opened {
		return nil, errNoneOpens
	}
	return mergeSecretForms(sets...), nil
}

// maskHostText hides forms in a text that is whole.
func maskHostText(text string, forms []secretForm) string {
	return strings.TrimSuffix(maskSQL(text+"\x00", forms), "\x00")
}

// hostOutput is what is kept of one output: text that Postgres takes, with
// the secrets hidden. A secret that a cut goes through, or that is still being
// printed, is hidden by the part of it that is there.
func hostOutput(out wire.Output, forms []secretForm, going bool) store.HostOutput {
	text := func(b []byte) string {
		return strings.Trim(strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", ""), "\uFFFD"), "\uFFFD")
	}
	if out.Cut == 0 {
		whole := text(slices.Concat(out.Head, out.Tail))
		if going {
			return store.HostOutput{Head: maskCutEnd(whole, forms)}
		}
		return store.HostOutput{Head: maskHostText(whole, forms)}
	}
	tail := maskCutStart(text(out.Tail), forms)
	if going {
		tail = maskCutEnd(tail, forms)
	}
	return store.HostOutput{Head: maskCutEnd(text(out.Head), forms), Tail: tail, Cut: out.Cut}
}

// maskCutEnd is maskHostText for a text that may end inside a secret.
func maskCutEnd(text string, forms []secretForm) string {
	return strings.TrimSuffix(maskSQL(text+"…", forms), "…")
}

// maskCutStart is maskHostText for a text that may start inside a secret.
func maskCutStart(text string, forms []secretForm) string {
	part := 0
	if len(text) >= secretRedactMin {
		start := text[:secretRedactMin]
		for _, form := range forms {
			end := form.text[1:]
			for at := strings.Index(end, start); at >= 0 && len(end)-at > part; {
				end = end[at:]
				if strings.HasPrefix(text, end) {
					part = len(end)
					break
				}
				end = end[1:]
				at = strings.Index(end, start)
			}
		}
	}
	text = maskHostText(text[part:], forms)
	if part > 0 {
		return redactedMarker + text
	}
	return text
}

// hostCommandEnd is how a command ended, as it is stored.
func hostCommandEnd(res wire.Result, forms []secretForm, now time.Time) store.HostCommand {
	out := store.HostCommand{Number: res.Number, State: store.HostCommandUnknown, Stdout: hostOutput(res.Stdout, forms, false), Stderr: hostOutput(res.Stderr, forms, false), FinishedAt: &now}
	switch {
	case res.Stopped == wire.StoppedTime:
		out.State = store.HostCommandTimeout
	case res.Stopped == wire.StoppedSession:
		out.State = store.HostCommandStopped
	case res.Exit != nil:
		out.State, out.Exit = store.HostCommandDone, res.Exit
	}
	return out
}
