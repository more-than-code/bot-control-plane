package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/wire"
)

// Turning SSH access to a host on again (api-v1 v1.154,
// docs/spec-ssh-turn-on.md). The person approves it with a passkey that only
// the relay can check; this API passes the approval on and follows what the
// relay says. Whenever the two could differ, the host ends up off.

const (
	msgTurnOnOwner   = "only the owner of the organization turns SSH access on again, and on the server that runs Deploybot only the person who owns both"
	msgTurnOnOld     = "the relay's program is too old for this: turn the host on in the relay's setup and give the relay a new file"
	msgTurnOnThere   = "the relay turns a host on itself: use Turn on again on the host's page, tab SSH"
	msgHostIsOn      = "SSH access to this host is on"
	msgTurnOnTerms   = "these terms are not the last ones made for this host, or they are too old; press Turn on again once more"
	msgTurnOnRefused = "the relay refused the approval; try again"
	msgTurnOnUnsaved = "the relay cannot save the change on its disk, so the host stays off"
	msgTurnOnLate    = "the relay did not answer in time; look again in a moment"
	msgTurnOnOffNow  = "the host was turned off again in the meantime, or the change could not be saved; it is off"

	// relayAnswerWait is how long a page waits for the relay's answer. A later
	// answer still counts.
	relayAnswerWait = 10 * time.Second
)

// askedTurnOn is what a request to turn a host on remembers.
type askedTurnOn struct {
	by    principal
	host  store.Host
	offAt *time.Time // as it was when the terms were made
	sent  bool       // the approval went to the relay, once
	done  chan wire.Message
}

func (c *relayConn) can(what string) bool { return slices.Contains(c.hello.Can, what) }

// relayHostOff reports whether one of the two sides has the host off. conn is
// nil while the relay sleeps.
func relayHostOff(entry store.RelayHost, conn *relayConn) bool {
	if entry.OffAt != nil || conn == nil {
		return entry.OffAt != nil
	}
	theirs, ok := conn.host(entry.HostID)
	return ok && theirs.Off
}

// turnOnView is what the host's page offers.
type turnOnView struct {
	Allowed bool   `json:"allowed"` // the caller may
	Blocked string `json:"blocked"` // why it cannot be done now, or ""
	// ApproveAt is the approval page's address, the only one the page goes to.
	ApproveAt string `json:"approve_at"`
}

// viewTurnOn is nil with a relay that cannot do it.
func (s *Server) viewTurnOn(ctx context.Context, p principal, host store.Host, relay store.Relay, conn *relayConn) (*turnOnView, error) {
	if conn != nil && !conn.can(wire.CanTurnOn) {
		return nil, nil
	}
	allowed, err := s.mayTurnOn(ctx, p, host)
	if err != nil {
		return nil, err
	}
	_, blocked := turnOnBlocked(relay, host, conn)
	return &turnOnView{allowed, blocked, approveOrigin}, nil
}

// mayTurnOn holds for the owner of the host's organization, and on the server
// that runs Deploybot only if they own that too.
func (s *Server) mayTurnOn(ctx context.Context, p principal, host store.Host) (bool, error) {
	if host.ID == s.ServerHostID {
		return s.ownsServerAnd(ctx, p, host.OrgID)
	}
	return s.ownsOrg(ctx, p, host.OrgID)
}

// ownsServerAnd holds for the server's owner on an organization they own.
func (s *Server) ownsServerAnd(ctx context.Context, p principal, orgID uuid.UUID) (bool, error) {
	owner, err := s.serverOwner().Is(ctx, p.User.ID.String())
	if err != nil || !owner {
		return false, err
	}
	return s.ownsOrg(ctx, p, orgID)
}

func (s *Server) ownsOrg(ctx context.Context, p principal, orgID uuid.UUID) (bool, error) {
	role, err := s.Store.OrgRole(ctx, orgID, p.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return role == store.OrgRoleOwner, err
}

// turnOnBlocked is why the host cannot be turned on now: a code and its
// message, or "" twice.
func turnOnBlocked(relay store.Relay, host store.Host, conn *relayConn) (code, msg string) {
	entry, ok := relay.Host(host.ID)
	switch {
	case !ok:
		return "not_found", msgNotOnRelay
	case conn == nil:
		return "relay_asleep", msgRelayAsleep
	case !conn.can(wire.CanTurnOn):
		return "conflict", msgTurnOnOld
	}
	theirs, ok := conn.host(host.ID)
	switch {
	case !ok || theirs.Name != host.Name || theirs.Address != relayHostAddress(entry):
		return "conflict", msgHostRenamed
	case !relayHostOff(entry, conn):
		return "conflict", msgHostIsOn
	}
	return "", ""
}

// turnOnHost is the common start of the two routes. It writes the refusal.
func (s *Server) turnOnHost(w http.ResponseWriter, r *http.Request) (p principal, host store.Host, relay store.Relay, conn *relayConn, ok bool) {
	if p, host, relay, ok = s.sshAccessHost(w, r, audit.ActionRelayHostOn); !ok {
		return
	}
	ok = false
	allowed, err := s.mayTurnOn(r.Context(), p, host)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !allowed {
		s.auditTurnOn(r.Context(), p, host, "forbidden", map[string]any{})
		writeCode(w, "forbidden", msgTurnOnOwner)
		return
	}
	conn = s.relays.conn(relay.ID)
	if code, msg := turnOnBlocked(relay, host, conn); code != "" {
		writeCode(w, code, msg)
		return
	}
	return p, host, relay, conn, true
}

// handleSSHAccessOnTerms is POST /v1/hosts/{id}/ssh-access/on/terms: the terms
// with a fresh nonce of the relay, and the link to the page that shows and
// signs them. They stand after the #, which a browser sends to no server.
func (s *Server) handleSSHAccessOnTerms(w http.ResponseWriter, r *http.Request) {
	p, host, relay, conn, ok := s.turnOnHost(w, r)
	if !ok {
		return
	}
	request := uuid.New()
	nonce, err := s.relayNonce(r.Context(), conn, request)
	if errors.Is(err, errRelayAsleep) {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	if err != nil {
		writeCode(w, "conflict", "the relay refused; try again")
		return
	}
	entry, _ := relay.Host(host.ID)
	text, err := wire.TurnOn{
		V: wire.TermsVersion, Act: wire.ActTurnOn, Relay: relay.ID, Request: request, HostID: host.ID, Host: host.Name, Address: relayHostAddress(entry), Nonce: nonce,
	}.Encode()
	if err != nil {
		s.logger().Error("relay terms failed", "host_id", host.ID.String())
		writeCode(w, "error", "internal error")
		return
	}
	unlock := s.relays.lock()
	for id, a := range s.relays.asked {
		// Only the last terms of this person for this host count.
		if a.on != nil && !a.on.sent && a.on.host.ID == host.ID && a.on.by.User.ID == p.User.ID {
			delete(s.relays.asked, id)
		}
	}
	if asked := s.relays.asked[request]; asked != nil {
		asked.text, asked.on = string(text), &askedTurnOn{by: p, host: host, offAt: entry.OffAt, done: make(chan wire.Message, 1)}
	}
	unlock()
	writeOK(w, http.StatusOK, map[string]string{
		"terms": string(text), "url": approveOrigin + "/#" + base64.RawURLEncoding.EncodeToString(text),
	})
}

// takeTurnOn marks the request of these terms as sent and returns it with the
// channel of its answer, which is nil when the terms are not the last ones made for the person and the host,
// were sent before or are too old for the relay.
func (s *Server) takeTurnOn(p principal, relay, host uuid.UUID, terms string) (uuid.UUID, <-chan wire.Message) {
	defer s.relays.lock()()
	for id, a := range s.relays.asked {
		if a.on != nil && a.text == terms && a.relay == relay && a.on.host.ID == host && a.on.by.User.ID == p.User.ID && !a.on.sent && s.now().Sub(a.at) < wire.NonceTTL {
			a.on.sent = true
			return id, a.on.done
		}
	}
	return uuid.Nil, nil
}

// handleSSHAccessOn is POST /v1/hosts/{id}/ssh-access/on {"terms","answer"}.
// The relay decides whether the answer holds.
func (s *Server) handleSSHAccessOn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Terms  string          `json:"terms"`
		Answer json.RawMessage `json:"answer"`
	}
	p, host, relay, conn, ok := s.turnOnHost(w, r)
	if !ok || !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Answer) == 0 || len(body.Answer) > maxPasskeyAnswer {
		writeCode(w, "bad_request", "answer is missing or too long")
		return
	}
	request, done := s.takeTurnOn(p, relay.ID, host.ID, body.Terms)
	if done == nil {
		writeCode(w, "conflict", msgTurnOnTerms)
		return
	}
	if err := conn.send(r.Context(), wire.Message{Type: wire.TypeTurnOn, Session: request, Open: &wire.Open{Terms: body.Terms, Answer: body.Answer}}); err != nil {
		writeCode(w, "relay_asleep", s.asleepText())
		return
	}
	wait := time.NewTimer(relayAnswerWait)
	defer wait.Stop()
	select {
	case m := <-done:
		switch {
		case m.Type == wire.TypeTurnedOn:
		case m.Reason == wire.ReasonNotSaved:
			writeCode(w, "conflict", msgTurnOnUnsaved)
			return
		case m.Reason == wire.ReasonHostOff:
			writeCode(w, "conflict", msgTurnOnOffNow)
			return
		default:
			writeCode(w, "conflict", msgTurnOnRefused)
			return
		}
	case <-wait.C:
		writeCode(w, "relay_asleep", msgTurnOnLate)
		return
	case <-r.Context().Done():
		return
	}
	relay, err := s.Store.GetRelay(r.Context(), host.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeSSHAccess(w, r, p, host, relay)
}

// turnOnAnswered handles the relay's answer to an approval, also when the page
// no longer waits for it.
func (s *Server) turnOnAnswered(ctx context.Context, c *relayConn, m wire.Message) error {
	unlock := s.relays.lock()
	asked := s.relays.asked[m.Session]
	mine := asked != nil && asked.on != nil && asked.on.sent && asked.relay == c.relay.ID && (m.Type == wire.TypeFailed || m.HostID == asked.on.host.ID)
	if mine {
		delete(s.relays.asked, m.Session)
	}
	unlock()
	if !mine {
		if m.Type == wire.TypeTurnedOn {
			// Nobody here knows of it, for example after a restart.
			return c.turnOff(ctx, m.HostID)
		}
		return nil
	}
	on := asked.on
	var err error
	if m.Type == wire.TypeTurnedOn {
		c.setOff(on.host.ID, false)
		if err = s.Store.TurnOnRelayHost(ctx, c.relay.ID, on.host.ID, on.offAt); err != nil {
			// Somebody pressed Turn off, or it cannot be stored: off on both sides.
			_ = c.turnOff(ctx, on.host.ID)
			m = wire.Message{Type: wire.TypeFailed, Session: m.Session, Reason: wire.ReasonHostOff, Passkey: m.Passkey}
		}
	}
	code, detail := "", map[string]any{}
	if m.Passkey != "" {
		detail["passkey"] = clip(m.Passkey, 100)
	}
	if m.Type == wire.TypeFailed {
		code = wire.ReasonRefused
		if m.Reason == wire.ReasonNotSaved || m.Reason == wire.ReasonHostOff {
			code = m.Reason
		}
	}
	s.auditTurnOn(ctx, on.by, on.host, code, detail)
	on.done <- m // it has room: an approval is answered once
	if errors.Is(err, store.ErrConflict) {
		return nil
	}
	return err
}

// auditTurnOn records that a host was turned on, or with a code that it was not.
func (s *Server) auditTurnOn(ctx context.Context, p principal, host store.Host, code string, detail map[string]any) {
	row := store.AuditRow{OrgID: idPtr(host.OrgID), HostID: idPtr(host.ID), Action: audit.ActionRelayHostOn, Detail: detail}
	if code != "" {
		row.Decision, row.ErrorCode = audit.DecisionDenied, &code
	}
	s.auditOK(context.WithoutCancel(ctx), p, row)
}
