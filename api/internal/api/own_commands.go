package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// Single approved commands on the server that runs Deploybot itself (api-v1
// v1.145, docs/spec-ssh-own-server.md). An agent asks for one command, the
// person approves its exact text on the approval page, and that server checks
// the approval itself. Its output goes to the person first. This API passes
// things on, and until the person has decided it tells the agent only that
// they have not.

const (
	ownCommandLink = "/host-command/"

	// ownCommandApproval is how long an approval counts after its terms were
	// made. The format allows wire.MaxCommandAhead: the rest is for clocks that
	// differ.
	ownCommandApproval = wire.MaxCommandAhead - 2*time.Minute
	// ownCommandAnswerWait is what the relay may take beyond the command's own
	// limit: the login, the checks on the host and the way back.
	ownCommandAnswerWait = 2 * time.Minute

	msgOwnOther      = "single commands are only for the server that runs Deploybot; use request_host_session for this host"
	msgOwnAgent      = "only an agent connected over MCP asks for a command"
	msgOwnOwner      = "only the owner of this server, who also owns the organization, has commands run on the server that runs Deploybot"
	msgOwnKey        = "the session key is missing or wrong; only the answer to the request held it"
	msgOwnNotSetUp   = "single commands on Deploybot's own server are not set up on the relay. The owner does it on the organization's Relay page"
	msgOwnOldRelay   = "the relay's program is too old for single commands; the owner updates it"
	msgOwnUndecided  = "the command before this one still waits for the person, who sends or deletes its output first"
	msgOwnBusy       = "a command is running on Deploybot's own server; try again when it has ended"
	msgOwnSecrets    = "the saved secrets that must be hidden in the output cannot be opened, so nothing was run"
	msgOwnNoDecision = "there is no output to decide about"
	msgOwnChanged    = "the output changed since the page was read; read it again"
	msgOwnSendStepUp = "confirm with your passkey to send this output to the agent"
)

var msgOwnCommand = fmt.Sprintf("command must be 1 to %d characters of plain ASCII text, with line breaks and tabs", wire.MaxOwnCommand)

// ownCommandWaiting is every undecided state, for the agent.
const ownCommandWaiting = "waiting"

// How a command ended, as the person and the agent read it.
const (
	ownEndedExit    = "exit"    // by itself, with an exit code
	ownEndedTime    = "time"    // at its time limit
	ownEndedStopped = "stopped" // with the connection
	ownEndedUnknown = "unknown" // nobody knows; it may have run
)

// ownCommandContent is what is stored sealed.
type ownCommandContent struct {
	Command string            `json:"command"`
	Result  *ownCommandResult `json:"result,omitempty"`
	// Changed names the files that protect the server and that the command
	// changed. It is for the person.
	Changed []string `json:"changed,omitempty"`
}

// ownCommandResult is what the agent gets once the person sent it, and exactly
// what the person sees before that.
type ownCommandResult struct {
	Ended    string         `json:"ended"`
	ExitCode *int           `json:"exit_code"`
	Stdout   hostOutputView `json:"stdout"`
	Stderr   hostOutputView `json:"stderr"`
}

// hash names one result: the passkey that sends it is asked for this one.
func (r ownCommandResult) hash() string {
	sum := sha256.Sum256(plainJSON(r))
	return hex.EncodeToString(sum[:])
}

// plainJSON writes v without the escapes for HTML, which make a text longer.
func plainJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // a struct of texts and numbers always encodes
	return buf.Bytes()
}

func (s *Server) sealOwnCommand(ctx context.Context, id uuid.UUID, content ownCommandContent) (seal.Sealed, error) {
	return s.Secrets.Seal(ctx, seal.HostCommandAAD(id.String()), plainJSON(content))
}

// openOwnCommand is the command's content, with nothing in it once it is
// forgotten.
func (s *Server) openOwnCommand(ctx context.Context, c store.OwnCommand) (ownCommandContent, error) {
	var out ownCommandContent
	if c.Content == nil {
		return out, nil
	}
	plain, err := s.Secrets.Open(ctx, seal.HostCommandAAD(c.ID.String()), *c.Content)
	if err == nil {
		err = json.Unmarshal(plain, &out)
	}
	return out, err
}

// ownCommandProblem is relayProblem for a single command.
func ownCommandProblem(relay store.Relay, host store.Host, conn *relayConn) (code, msg string) {
	if code, msg = relayProblem(relay, host, conn); code != "" || conn == nil {
		return code, msg
	}
	theirs, _ := conn.host(host.ID)
	switch {
	case !conn.can(wire.CanCommand):
		return "host_not_on_relay", msgOwnOldRelay
	case theirs.Only != wire.OnlyCommand:
		return "host_not_on_relay", msgOwnNotSetUp
	}
	return "", ""
}

// ownCommandRow is an audit row about a command, without any text of it.
func ownCommandRow(c store.OwnCommand, action string, detail map[string]any) store.AuditRow {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["command"] = c.ID.String()
	return store.AuditRow{OrgID: idPtr(c.OrgID), HostID: idPtr(c.HostID), Action: action, Detail: detail}
}

// auditOwnCommand records what the relay or the server did with a command.
func (s *Server) auditOwnCommand(ctx context.Context, c store.OwnCommand, action string, detail map[string]any) {
	row := ownCommandRow(c, action, detail)
	row.ActorUserID, row.Decision, row.Via = c.UserID, audit.DecisionAllowed, audit.ViaSystem
	s.Audit.Record(ctx, row)
}

// handleOwnCommandCreate is POST /v1/hosts/{id}/command-requests
// {"reason","command","timeout_seconds","network"}. Nothing runs until the
// person approves it.
func (s *Server) handleOwnCommandCreate(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	if _, ok := s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, audit.ActionHostCmdAsk); !ok {
		return
	}
	if !p.agent() || p.Session.GrantID == nil {
		writeCode(w, "forbidden", msgOwnAgent)
		return
	}
	switch s.ServerHostID {
	case uuid.Nil:
		writeCode(w, "unavailable", msgHostUnknown)
		return
	case host.ID:
	default:
		writeCode(w, "conflict", msgOwnOther)
		return
	}
	allowed, err := s.ownsServerAnd(r.Context(), p, host.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !allowed {
		writeCode(w, "forbidden", msgOwnOwner)
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, ownCommandLink)
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a link cannot be made")
		return
	}
	var body struct {
		Reason  string `json:"reason"`
		Command string `json:"command"`
		Seconds *int   `json:"timeout_seconds"`
		Network bool   `json:"network"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	seconds, reason := int(wire.DefaultTimeout/time.Second), strings.TrimSpace(body.Reason)
	if body.Seconds != nil {
		seconds = *body.Seconds
	}
	switch {
	case !wire.Readable(reason, wire.MaxReason):
		writeCode(w, "bad_request", msgSessionReason)
		return
	case !wire.PlainCommand(body.Command):
		writeCode(w, "bad_request", msgOwnCommand)
		return
	case seconds < 1 || seconds > int(wire.MaxTimeout/time.Second):
		writeCode(w, "bad_request", msgCommandSeconds)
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
	if code, msg := ownCommandProblem(relay, host, s.relays.conn(relay.ID)); code != "" {
		s.refuseOffRelay(w, code, msg, host)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.hostSessionLimits, s.HostSessions.rule(), p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.fail(w, err)
		return
	}
	key, keyHash, err := secret.NewToken()
	if err != nil {
		s.fail(w, err)
		return
	}
	now := s.now()
	c := store.OwnCommand{ID: uuid.New(), Hash: hash, OrgID: host.OrgID, HostID: host.ID, UserID: idPtr(p.User.ID), GrantID: p.Session.GrantID, KeyHash: keyHash,
		Reason: reason, Seconds: seconds, Network: body.Network, CreatedAt: now, ExpiresAt: now.Add(s.HostSessions.RequestTTL)}
	content, err := s.sealOwnCommand(r.Context(), c.ID, ownCommandContent{Command: body.Command})
	if err != nil {
		s.fail(w, err)
		return
	}
	c.Content = &content
	if err := s.Store.CreateOwnCommand(r.Context(), c); err != nil {
		if errors.Is(err, store.ErrCommandUndecided) {
			writeCode(w, "conflict", msgOwnUndecided)
			return
		}
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, ownCommandRow(c, audit.ActionHostCmdAsk, map[string]any{"seconds": seconds, "network": body.Network}))
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain, "session_key": key, "url": prefix + plain, "code": unlockCode(hash), "expires_at": c.ExpiresAt.UTC(), "timeout_seconds": seconds,
	})
}

type callersCommand struct {
	p  principal
	id string
	c  store.OwnCommand
}

// loadOwnCommand is the caller's own command, while they still own the server
// and its organization. An agent reaches only the ones its own connection asked
// for. Anything else is not_found. In the console the command also answers to
// its own id: the approval page knows only that one.
func (s *Server) loadOwnCommand(w http.ResponseWriter, r *http.Request, consoleOnly bool) (callersCommand, bool) {
	var out callersCommand
	p, ok := s.require(w, r)
	if !ok || (consoleOnly && !requireConsole(w, p)) {
		return out, false
	}
	id := r.PathValue("id")
	var c store.OwnCommand
	var err error
	if hash, ok := requestHash(id, false); ok {
		c, err = s.Store.GetOwnCommand(r.Context(), hash)
	} else if own, bad := uuid.Parse(id); bad == nil && p.Session.Kind == store.KindConsole {
		c, err = s.Store.OwnCommandByID(r.Context(), own)
	} else {
		err = store.ErrNotFound
	}
	mine := err == nil && p.askedFor(c.UserID, c.GrantID)
	if mine {
		mine, err = s.ownsServerAnd(r.Context(), p, c.OrgID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return out, false
	}
	if !mine {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	return callersCommand{p, id, c}, true
}

// stateForAgent hides what the person has not decided about.
func stateForAgent(c store.OwnCommand, now time.Time) string {
	if c.Undecided() {
		return ownCommandWaiting
	}
	return c.StateAt(now)
}

// ownCommandView is what both the person and the agent read. It says nothing
// about a command that is undecided.
type ownCommandView struct {
	RequestID string    `json:"request_id,omitempty"`
	CommandID uuid.UUID `json:"command_id"`
	HostID    uuid.UUID `json:"host_id"`
	HostName  string    `json:"host_name"`
	State     string    `json:"state"`
	Failure   string    `json:"failure"`
	Code      string    `json:"code"`
	Reason    string    `json:"reason"`
	Seconds   int       `json:"timeout_seconds"`
	Network   bool      `json:"network"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func viewOwnCommand(id string, c store.OwnCommand, state string) ownCommandView {
	return ownCommandView{id, c.ID, c.HostID, c.HostName, state, c.Failure, unlockCode(c.Hash), c.Reason, c.Seconds, c.Network, c.CreatedAt.UTC(), c.ExpiresAt.UTC()}
}

// handleOwnCommandGet is GET /v1/host-commands/{id}, for the agent: with the
// key also the result, once the person sent it.
func (s *Server) handleOwnCommandGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCommand(w, r, false)
	if !ok {
		return
	}
	out := struct {
		ownCommandView
		Result *ownCommandResult `json:"result"`
	}{ownCommandView: viewOwnCommand(own.id, own.c, stateForAgent(own.c, s.now()))}
	key := r.Header.Get(sessionKeyHeader)
	if key != "" && subtle.ConstantTimeCompare(secret.Hash(key), own.c.KeyHash) != 1 {
		writeCode(w, "forbidden", msgOwnKey)
		return
	}
	if key != "" && own.c.State == store.OwnCommandSent {
		content, err := s.openOwnCommand(r.Context(), own.c)
		if err != nil {
			s.fail(w, err)
			return
		}
		out.Result = content.resultOf()
	}
	writeOK(w, http.StatusOK, out)
}

// resultOf is the result to show and to send, nil once it is forgotten.
func (c ownCommandContent) resultOf() *ownCommandResult {
	if c.Result != nil || c.Command == "" {
		return c.Result
	}
	return &ownCommandResult{Ended: ownEndedUnknown}
}

// ownCommandEntry is a command in the host's list.
type ownCommandEntry struct {
	ownCommandView
	UserName   string     `json:"user_name"`
	UserEmail  string     `json:"user_email"`
	ClientName string     `json:"client_name"`
	StartedAt  *time.Time `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
	DecidedAt  *time.Time `json:"decided_at"`
}

func (s *Server) viewOwnCommandEntry(id string, c store.OwnCommand) ownCommandEntry {
	return ownCommandEntry{viewOwnCommand(id, c, c.StateAt(s.now())), c.UserName, c.UserEmail, c.ClientName, utcPtr(c.StartedAt), utcPtr(c.EndedAt), utcPtr(c.DecidedAt)}
}

// handleOwnCommandPage is GET /v1/host-commands/{id}/page, for the person. The
// command, the reason and the connection's name are the agent's words.
func (s *Server) handleOwnCommandPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCommand(w, r, true)
	if !ok {
		return
	}
	s.writeOwnCommandPage(w, r, own)
}

func (s *Server) writeOwnCommandPage(w http.ResponseWriter, r *http.Request, own callersCommand) {
	ctx, c := r.Context(), own.c
	relay, err := s.Store.GetRelay(ctx, c.OrgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	host, err := s.Store.GetHost(ctx, c.HostID)
	if err != nil {
		s.fail(w, err)
		return
	}
	org, err := s.Store.GetOrg(ctx, c.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	content, err := s.openOwnCommand(ctx, c)
	if err != nil {
		s.fail(w, err)
		return
	}
	conn := s.relays.conn(relay.ID)
	entry, _ := relay.Host(c.HostID)
	_, blocked := ownCommandProblem(relay, host, conn)
	out := struct {
		ownCommandEntry
		OrgID     uuid.UUID          `json:"org_id"`
		OrgName   string             `json:"org_name"`
		Address   string             `json:"address"`
		Command   *string            `json:"command"` // null once it is forgotten
		Result    *ownCommandResult  `json:"result"`
		Hash      string             `json:"output_hash"` // names the result for send
		Changed   []string           `json:"changed"`
		DeleteAt  *time.Time         `json:"delete_at"` // of a result nobody decided about
		Relay     relayStateView     `json:"relay"`
		Blocked   string             `json:"blocked"` // why it cannot be approved any more, or ""
		Client    *hostSessionClient `json:"client"`
		ApproveAt string             `json:"approve_at"`
	}{
		ownCommandEntry: s.viewOwnCommandEntry(own.id, c), OrgID: org.ID, OrgName: org.Name, Address: relayHostAddress(entry),
		Changed: append([]string{}, content.Changed...), Relay: s.viewRelayState(relay, conn), Blocked: blocked, ApproveAt: approveOrigin,
	}
	if content.Command != "" {
		out.Command = &content.Command
	}
	if c.State == store.OwnCommandHeld || c.State == store.OwnCommandUnknown || c.State == store.OwnCommandSent {
		if out.Result = content.resultOf(); out.Result != nil {
			out.Hash = out.Result.hash()
		}
	}
	if c.Undecided() && c.EndedAt != nil {
		out.DeleteAt = utcPtr(new(c.EndedAt.Add(s.HostSessions.Held)))
	}
	if c.ConnectedAt != nil {
		out.Client = &hostSessionClient{c.ClientName, c.ConnectedAt.UTC(), utcPtr(c.LastUsedAt), s.now().Sub(*c.ConnectedAt) < newConnection}
	}
	writeOK(w, http.StatusOK, out)
}

// openOwnCommandRequest is loadOwnCommand for a yes to a request that is still
// open, with the relay that would carry it. It writes the refusal.
func (s *Server) openOwnCommandRequest(w http.ResponseWriter, r *http.Request) (own callersCommand, host store.Host, relay store.Relay, conn *relayConn, ok bool) {
	if own, ok = s.loadOwnCommand(w, r, true); !ok {
		return
	}
	ok = false
	if err := own.c.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return
	}
	if own.c.HostID != s.ServerHostID {
		writeCode(w, "conflict", msgOwnOther)
		return
	}
	host, err := s.Store.GetHost(r.Context(), own.c.HostID)
	if err == nil {
		relay, err = s.Store.GetRelay(r.Context(), own.c.OrgID)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	conn = s.relays.conn(relay.ID)
	if code, msg := ownCommandProblem(relay, host, conn); code != "" {
		s.refuseOffRelay(w, code, msg, host)
		return
	}
	if conn == nil {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	return own, host, relay, conn, true
}

// handleOwnCommandTerms is POST /v1/host-commands/{id}/terms: the terms with a
// fresh nonce of the relay, and the link to the page that shows and signs them.
// They stand after the #, which a browser sends to no server.
func (s *Server) handleOwnCommandTerms(w http.ResponseWriter, r *http.Request) {
	own, host, relay, conn, ok := s.openOwnCommandRequest(w, r)
	if !ok {
		return
	}
	c := own.c
	if c.GrantID == nil {
		writeCode(w, "conflict", store.ErrRequestExpired.Error())
		return
	}
	content, err := s.openOwnCommand(r.Context(), c)
	if err != nil {
		s.fail(w, err)
		return
	}
	nonce, err := s.relayNonce(r.Context(), conn, c.ID)
	if errors.Is(err, errRelayAsleep) {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	if err != nil {
		writeCode(w, "conflict", "the relay refused; try again")
		return
	}
	entry, _ := relay.Host(host.ID)
	agent := c.ClientName
	if !wire.Readable(agent, 100) {
		agent = "an agent"
	}
	text, err := wire.Command{
		V: wire.CommandVersion, Act: wire.ActCommand, Relay: relay.ID, Request: c.ID, HostID: host.ID, Host: host.Name, Address: relayHostAddress(entry),
		Reason: c.Reason, GrantID: *c.GrantID, Agent: agent, Code: unlockCode(c.Hash), Nonce: nonce,
		Command: content.Command, Seconds: c.Seconds, Internet: c.Network, Ends: wire.CommandTime(s.now().Add(ownCommandApproval)),
	}.Encode()
	if err != nil {
		s.logger().Error("relay terms failed", "command", c.ID.String())
		writeCode(w, "error", "internal error")
		return
	}
	unlock := s.relays.lock()
	if asked := s.relays.asked[c.ID]; asked != nil {
		asked.text = string(text)
	}
	unlock()
	writeOK(w, http.StatusOK, map[string]string{
		"terms": string(text), "url": approveOrigin + "/#" + base64.RawURLEncoding.EncodeToString(text),
	})
}

// handleOwnCommandApprove is POST /v1/host-commands/{id}/approve
// {"terms","answer"}. The relay and the server itself decide whether the
// answer holds.
func (s *Server) handleOwnCommandApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Terms  string          `json:"terms"`
		Answer json.RawMessage `json:"answer"`
	}
	own, _, relay, conn, ok := s.openOwnCommandRequest(w, r)
	if !ok || !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Answer) == 0 || len(body.Answer) > maxPasskeyAnswer {
		writeCode(w, "bad_request", "answer is missing or too long")
		return
	}
	c := own.c
	unlock := s.relays.lock()
	asked := s.relays.asked[c.ID]
	fresh := asked != nil && asked.relay == relay.ID && asked.text != "" && asked.text == body.Terms
	unlock()
	if !fresh {
		writeCode(w, "conflict", msgTermsOld)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	// The relay does one thing at a time.
	active, err := s.Store.ListActiveHostSessions(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	if slices.ContainsFunc(active, func(sess store.HostSession) bool { return sess.OrgID == c.OrgID }) {
		writeCode(w, "conflict", msgSessionBusy)
		return
	}
	forms, err := s.orgSecretForms(ctx, c.OrgID, own.p.User.ID)
	if err != nil {
		s.logger().Error("own command: no saved values to hide by", "command", c.ID.String())
		writeCode(w, "unavailable", msgOwnSecrets)
		return
	}
	err = s.Store.StartOwnCommand(ctx, c.ID, own.p.User.ID, s.now())
	if errors.Is(err, store.ErrCommandUndecided) {
		writeCode(w, "conflict", msgOwnUndecided)
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	unlock = s.relays.lock()
	delete(s.relays.asked, c.ID)
	s.relays.live[c.ID] = &liveSession{relay: relay.ID, boot: conn.hello.Boot, command: true, forms: forms, opened: true}
	unlock()
	s.auditOK(ctx, own.p, ownCommandRow(c, audit.ActionHostCmdYes, map[string]any{"seconds": c.Seconds, "network": c.Network, "client": c.ClientName}))
	// Read after the command can be seen: stopRelays stopped it, or this does.
	if !s.relaysOn() {
		s.stopOwnCommand(ctx, c, endRelaysOff)
	} else if err := conn.send(ctx, wire.Message{Type: wire.TypeCommand, Session: c.ID, Open: &wire.Open{Terms: body.Terms, Answer: body.Answer}}); err != nil {
		// Part of it may have reached the relay, so nobody can say that it never
		// started.
		s.loseOwnCommand(ctx, c, wire.ReasonRelayAsleep)
	}
	if own.c, err = s.Store.OwnCommandByID(ctx, c.ID); err != nil {
		s.fail(w, err)
		return
	}
	if own.c.Stopped {
		// Stopped while it was on its way: that end may have come first.
		s.tellEnd(ctx, c.ID)
	}
	writeOK(w, http.StatusAccepted, s.viewOwnCommandEntry(own.id, own.c))
}

// handleOwnCommandDecline is POST /v1/host-commands/{id}/decline.
func (s *Server) handleOwnCommandDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCommand(w, r, true)
	if !ok {
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineOwnCommand(r.Context(), own.c.ID, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, ownCommandRow(own.c, audit.ActionHostCmdNo, nil))
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// purposeOwnCommandSend is for giving the agent this one result.
func purposeOwnCommandSend(id uuid.UUID, hash string) string {
	return purposeHostCommand + id.String() + "/" + hash
}

// handleOwnCommandSend is POST /v1/host-commands/{id}/send
// {"output_hash","credential"}: the agent may read the result from now on. The
// passkey was asked for this result (POST /v1/me/passkey-prompt with
// send_host_command), because an agent can work in a signed-in browser.
func (s *Server) handleOwnCommandSend(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCommand(w, r, true)
	if !ok {
		return
	}
	var body struct {
		Hash       string          `json:"output_hash"`
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	c := own.c
	if c.State != store.OwnCommandHeld && c.State != store.OwnCommandUnknown {
		writeCode(w, "conflict", msgOwnNoDecision)
		return
	}
	content, err := s.openOwnCommand(r.Context(), c)
	if err != nil {
		s.fail(w, err)
		return
	}
	result := content.resultOf()
	if result == nil || result.hash() != body.Hash {
		writeCode(w, "conflict", msgOwnChanged)
		return
	}
	if !s.finishPrompt(w, r, own.p, purposeOwnCommandSend(c.ID, body.Hash), body.Credential, msgOwnSendStepUp) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if err := s.Store.SendOwnCommand(ctx, c.ID, c.State, s.now()); err != nil {
		s.ownDecisionErr(w, err)
		return
	}
	s.auditOK(ctx, own.p, ownCommandRow(c, audit.ActionHostCmdSend, nil))
	s.writeDecided(w, r, own)
}

// ownDecisionErr answers for a decision that came too late.
func (s *Server) ownDecisionErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, "conflict", msgOwnChanged)
		return
	}
	s.fail(w, err)
}

func (s *Server) writeDecided(w http.ResponseWriter, r *http.Request, own callersCommand) {
	var err error
	if own.c, err = s.Store.OwnCommandByID(r.Context(), own.c.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.writeOwnCommandPage(w, r, own)
}

// handleOwnCommandDelete is POST /v1/host-commands/{id}/delete: the output is
// forgotten and the agent hears that it was.
func (s *Server) handleOwnCommandDelete(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCommand(w, r, true)
	if !ok {
		return
	}
	if own.c.State != store.OwnCommandHeld && own.c.State != store.OwnCommandUnknown {
		writeCode(w, "conflict", msgOwnNoDecision)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if err := s.deleteOwnOutput(ctx, own.c); err != nil {
		s.ownDecisionErr(w, err)
		return
	}
	s.auditOK(ctx, own.p, ownCommandRow(own.c, audit.ActionHostCmdDelete, nil))
	s.writeDecided(w, r, own)
}

// deleteOwnOutput keeps the command's text and the names of the files that
// protect the server and that it changed, which only the person sees. If that
// cannot be sealed again nothing is kept: a delete always deletes.
func (s *Server) deleteOwnOutput(ctx context.Context, c store.OwnCommand) error {
	var keep *seal.Sealed
	if content, err := s.openOwnCommand(ctx, c); err == nil && content.Command != "" {
		if sealed, err := s.sealOwnCommand(ctx, c.ID, ownCommandContent{Command: content.Command, Changed: content.Changed}); err == nil {
			keep = &sealed
		}
	}
	return s.Store.DeleteOwnCommand(ctx, c.ID, keep, s.now())
}

// --- what the relay says ---------------------------------------------------

// ownCommandMessage handles one message of the relay about a command that is
// its own.
func (s *Server) ownCommandMessage(ctx context.Context, conn *relayConn, m wire.Message, live *liveSession) error {
	c, err := s.Store.OwnCommandByID(ctx, m.Session)
	if err != nil {
		return err
	}
	switch m.Type {
	case wire.TypeOpened:
		passkey := clip(m.Passkey, 100)
		if err := s.Store.OwnCommandStarted(ctx, c.ID, passkey, s.now()); err != nil {
			return err // ErrNotFound: the relay said it before
		}
		s.auditOwnCommand(ctx, c, audit.ActionHostCmdRun, map[string]any{"state": "started", "passkey": passkey})
	case wire.TypeFailed:
		s.failOwnCommand(ctx, c, m.Reason)
	case wire.TypeEnded:
		s.loseOwnCommand(ctx, c, m.Reason)
	case wire.TypeResult:
		if err := s.holdOwnCommand(ctx, c, m, live); err != nil {
			return err // the relay repeats it when it connects again
		}
		s.forgetLive(c.ID)
		// The relay keeps the result until it hears this.
		return conn.send(ctx, wire.Message{Type: wire.TypeEnd, Session: c.ID})
	}
	return nil
}

var ownCommandFailures = append([]string{wire.ReasonHostOff, wire.ReasonBusy, wire.ReasonNotSaved, wire.ReasonUsed, wire.ReasonHostFile, wire.ReasonNoStart}, hostSessionFailures...)

// failOwnCommand is for a command that never started.
func (s *Server) failOwnCommand(ctx context.Context, c store.OwnCommand, reason string) {
	if !slices.Contains(ownCommandFailures, reason) {
		reason = wire.ReasonRefused
	}
	s.forgetLive(c.ID)
	s.endOwnCommand(ctx, c, s.Store.FailOwnCommand(ctx, c.ID, reason, s.now()), map[string]any{"state": store.OwnCommandFailed, "reason": reason})
}

// loseOwnCommand is for a command whose answer will not come: it may have run.
func (s *Server) loseOwnCommand(ctx context.Context, c store.OwnCommand, why string) {
	s.forgetLive(c.ID)
	s.endOwnCommand(ctx, c, s.Store.LoseOwnCommand(ctx, c.ID, s.now()), map[string]any{"state": store.OwnCommandUnknown, "reason": clip(why, 40)})
}

// stopOwnCommand stops a command on purpose. What it did until then is not
// known. A relay that is away hears it when it connects, so the row is written
// first. A result that comes all the same is still held for the person.
func (s *Server) stopOwnCommand(ctx context.Context, c store.OwnCommand, why string) {
	err := s.Store.StopOwnCommand(ctx, c.ID, s.now())
	s.tellEnd(ctx, c.ID)
	s.endOwnCommand(ctx, c, err, map[string]any{"state": store.OwnCommandUnknown, "reason": clip(why, 40)})
}

// endOwnCommand records an end, unless the command had ended before.
func (s *Server) endOwnCommand(ctx context.Context, c store.OwnCommand, err error, detail map[string]any) {
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		s.logger().Error("own command not ended", "sqlstate", dbErrCode(err))
	default:
		s.auditOwnCommand(ctx, c, audit.ActionHostCmdRun, detail)
	}
}

// holdOwnCommand keeps the result for the person. It is nil also when somebody
// decided in the meantime.
func (s *Server) holdOwnCommand(ctx context.Context, c store.OwnCommand, m wire.Message, live *liveSession) error {
	if c.State != store.OwnCommandRunning && c.State != store.OwnCommandUnknown {
		return nil
	}
	forms := live.forms
	if !live.opened {
		// The server restarted since the approval.
		if c.UserID == nil {
			return nil
		}
		var err error
		if forms, err = s.orgSecretForms(ctx, c.OrgID, *c.UserID); err != nil {
			return err
		}
	}
	content, err := s.openOwnCommand(ctx, c)
	if err != nil {
		return err
	}
	result := ownResult(*m.Result, forms)
	content.Result, content.Changed = &result, nil
	for _, name := range m.Changed {
		content.Changed = append(content.Changed, visible(name))
	}
	sealed, err := s.sealOwnCommand(ctx, c.ID, content)
	if err != nil {
		return err
	}
	err = s.Store.HoldOwnCommand(ctx, c.ID, sealed, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err == nil {
		s.auditOwnCommand(ctx, c, audit.ActionHostCmdRun, map[string]any{"state": "ended", "changed": len(content.Changed)})
	}
	return err
}

// ownResult is the result as the person sees it and the agent may get it.
func ownResult(res wire.Result, forms []secretForm) ownCommandResult {
	out := ownCommandResult{Ended: ownEndedUnknown, Stdout: ownOutput(res.Stdout, forms), Stderr: ownOutput(res.Stderr, forms)}
	switch {
	case res.Stopped == wire.StoppedTime:
		out.Ended = ownEndedTime
	case res.Stopped == wire.StoppedSession:
		out.Ended = ownEndedStopped
	case res.Exit != nil:
		out.Ended, out.ExitCode = ownEndedExit, res.Exit
	}
	return out
}

// ownOutput hides the saved secrets in an output first and then makes every
// character visible, so that a character between two others hides neither.
func ownOutput(out wire.Output, forms []secretForm) hostOutputView {
	if out.Cut == 0 {
		return hostOutputView{Head: visible(maskHostText(string(slices.Concat(out.Head, out.Tail)), forms))}
	}
	return hostOutputView{Head: visible(maskCutEnd(string(out.Head), forms)), Tail: visible(maskCutStart(string(out.Tail), forms)), Cut: out.Cut}
}

// visible replaces what a page does not show as it is by a mark: control,
// direction and invisible characters as ⟨U+202E⟩, and a byte that is no text as
// ⟨x9B⟩. Line breaks and tabs stay.
func visible(text string) string {
	var out strings.Builder
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&out, "⟨x%02X⟩", text[0])
		case r != '\n' && r != '\t' && (wire.Hidden(r) || !unicode.IsGraphic(r)):
			fmt.Fprintf(&out, "⟨U+%04X⟩", r)
		default:
			out.WriteString(text[:size])
		}
		text = text[size:]
	}
	return out.String()
}

// --- what ends by itself ---------------------------------------------------

// stopOwnCommands stops the commands that may still run and that match accepts.
func (s *Server) stopOwnCommands(ctx context.Context, why string, match func(store.OwnCommand) bool) {
	undecided, err := s.Store.ListUndecidedOwnCommands(ctx)
	if err != nil {
		s.logger().Error("own commands not read", "sqlstate", dbErrCode(err))
		return
	}
	for _, c := range undecided {
		if c.MayRun() && match(c) {
			s.stopOwnCommand(ctx, c, why)
		}
	}
}

// session is the command as hostSessionStop looks at it.
func ownCommandSession(c store.OwnCommand) store.HostSession {
	return store.HostSession{OrgID: c.OrgID, HostID: c.HostID, UserID: c.UserID, Via: audit.ViaMCP, GrantRevoked: c.GrantRevoked}
}

// sweepOwnCommands ends the commands whose time, relay, role or connection is
// gone, and deletes the outputs nobody decided about.
func (s *Server) sweepOwnCommands(ctx context.Context) {
	undecided, err := s.Store.ListUndecidedOwnCommands(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger().Error("own commands not read", "sqlstate", dbErrCode(err))
		}
		return
	}
	// A relay that went away for good never says that a stopped one ended.
	unlock := s.relays.lock()
	for id, live := range s.relays.live {
		if live.command && !live.lost.IsZero() && !slices.ContainsFunc(undecided, func(c store.OwnCommand) bool { return c.ID == id }) {
			delete(s.relays.live, id)
		}
	}
	unlock()
	now := s.now()
	for _, c := range undecided {
		if c.State != store.OwnCommandRunning && s.HostSessions.Held > 0 && !now.Before(c.EndedAt.Add(s.HostSessions.Held)) {
			s.deleteOldOutput(ctx, c.ID)
			continue
		}
		if !c.MayRun() {
			continue
		}
		why, err := s.hostSessionStop(ctx, ownCommandSession(c))
		if err != nil {
			s.logger().Error("own command not checked", "sqlstate", dbErrCode(err))
			continue
		}
		if why != "" {
			s.stopOwnCommand(ctx, c, why)
			continue
		}
		if c.State != store.OwnCommandRunning {
			continue
		}
		unlock := s.relays.lock()
		live := s.relays.live[c.ID]
		if live == nil {
			// After a restart of the API the relay may still have it.
			live = &liveSession{command: true, lost: now}
			s.relays.live[c.ID] = live
		}
		lost := !live.lost.IsZero() && now.Sub(live.lost) > relayLostAfter
		unlock()
		if lost || now.Sub(*c.AnsweredAt) > time.Duration(c.Seconds)*time.Second+ownCommandAnswerWait {
			s.tellEnd(ctx, c.ID)
			s.loseOwnCommand(ctx, c, wire.ReasonLost)
		}
	}
}

// deleteOldOutput deletes an output that nobody decided about in time.
func (s *Server) deleteOldOutput(ctx context.Context, id uuid.UUID) {
	c, err := s.Store.OwnCommandByID(ctx, id) // with its content
	if err == nil {
		err = s.deleteOwnOutput(ctx, c)
	}
	switch {
	case err == nil:
		s.auditOwnCommand(ctx, c, audit.ActionHostCmdDelete, map[string]any{"reason": "time"})
	case !errors.Is(err, store.ErrNotFound):
		s.logger().Error("own command's output not deleted", "sqlstate", dbErrCode(err))
	}
}

// keepOwnCommands takes the relay's hello: the command it names goes on unless
// it was stopped or has to be, and every other running one of its organization
// is lost. It reports whether the relay may keep the one it named.
func (s *Server) keepOwnCommands(ctx context.Context, c *relayConn, named uuid.UUID) (bool, error) {
	undecided, err := s.Store.ListUndecidedOwnCommands(ctx)
	if err != nil {
		return false, err
	}
	kept := false
	for _, own := range undecided {
		switch {
		case own.OrgID != c.relay.OrgID || own.State == store.OwnCommandHeld:
		case own.ID == named:
			why, err := s.hostSessionStop(ctx, ownCommandSession(own))
			if err != nil {
				return false, err
			}
			if why != "" && !own.Stopped {
				s.stopOwnCommand(ctx, own, why)
			}
			kept = why == "" && !own.Stopped
			unlock := s.relays.lock()
			live := s.relays.live[own.ID]
			if live == nil || live.relay != c.relay.ID {
				live = &liveSession{relay: c.relay.ID, command: true}
				s.relays.live[own.ID] = live
			}
			live.lost = time.Time{}
			unlock()
		case own.State == store.OwnCommandRunning:
			s.loseOwnCommand(ctx, own, wire.ReasonLost)
		}
	}
	return kept, nil
}
