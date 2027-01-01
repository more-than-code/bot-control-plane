package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/relay/scripts"
	"github.com/more-than-code/bot-control-plane/relay/wire"
	"golang.org/x/crypto/ssh"
)

// The setup of an organization's SSH relay and the SSH access of a host
// (api-v1 v1.135, docs/spec-ssh-relay.md). What is set here is what the relay
// must prove and what the pages show. It opens nothing: the relay goes by its
// own file, which this API cannot change.

const (
	msgRelayStepUp   = "confirm with your passkey to change the relay"
	msgRelayTaken    = "this server can't be used"
	msgRelayNotYet   = "setting up an SSH relay is not open to every organization yet"
	msgRelayDemo     = "the account of the public demo can't have an SSH relay"
	msgRelayOwnHost  = "the host that runs Deploybot can't be added to this relay"
	msgRelayHosts    = "hosts must be 1 to 50 hosts, each one once"
	msgRelayLeft     = "hosts must be 1 to 50 of the left hosts, each with its host_id and left_at"
	msgRelayHost     = "each host needs its host_id, an IP address, a port and its ssh-ed25519 host key"
	msgRelayAddress  = "address must be the relay's public IPv4 address"
	msgRelayCAKey    = "ca_key must be an ssh-ed25519 public key"
	maxRelayHosts    = 50
	sshAccessListMax = 50
)

var relayFields = []struct {
	name string
	ok   *regexp.Regexp
}{
	{"google_project", regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)},
	{"server_id", regexp.MustCompile(`^[0-9]{6,20}$`)},
	{"service_account", regexp.MustCompile(`^[a-z0-9-]{1,63}@[a-z0-9.-]{1,100}\.gserviceaccount\.com$`)},
	{"key_version", regexp.MustCompile(`^projects/[a-z0-9-]{1,30}/locations/[a-z0-9-]{1,30}/keyRings/[A-Za-z0-9_-]{1,63}/cryptoKeys/[A-Za-z0-9_-]{1,63}/cryptoKeyVersions/[0-9]{1,9}$`)},
}

// relayStateView is whether the relay is there, for a page.
type relayStateView struct {
	State      string     `json:"state"` // none, asleep or awake
	LastSeenAt *time.Time `json:"last_seen_at"`
	// URL is where its server is started.
	URL string `json:"url"`
	// CanTurnOn says that the connected relay turns a host on for a passkey.
	CanTurnOn bool `json:"can_turn_on"`
	// Off says that the server's owner lets no relay connect (api-v1 v1.156).
	Off bool `json:"off"`
}

func (s *Server) viewRelayState(relay store.Relay, conn *relayConn) relayStateView {
	out := relayStateView{State: "none", Off: !s.relaysOn()}
	if relay.ID == uuid.Nil {
		return out
	}
	out.State, out.LastSeenAt = "asleep", utcPtr(relay.LastSeenAt)
	if conn != nil {
		out.State, out.CanTurnOn = "awake", conn.can(wire.CanTurnOn)
	}
	out.URL = "https://console.cloud.google.com/compute/instances?project=" + url.QueryEscape(relay.GoogleProject)
	return out
}

type relayHostView struct {
	HostID      uuid.UUID  `json:"host_id"`
	Name        string     `json:"name"`
	Address     string     `json:"address"`
	Port        int        `json:"port"`
	HostKey     string     `json:"host_key"`
	LastLoginAt *time.Time `json:"last_login_at"`
	OffAt       *time.Time `json:"off_at"`
	// Problem is why the relay that is awake would refuse it, or "".
	Problem string `json:"problem"`
}

type relayView struct {
	relayStateView
	ID             uuid.UUID       `json:"id"`
	GoogleProject  string          `json:"google_project"`
	ServerID       string          `json:"server_id"`
	ServiceAccount string          `json:"service_account"`
	KeyVersion     string          `json:"key_version"`
	CAKey          string          `json:"ca_key"`
	Fingerprint    string          `json:"fingerprint"`
	Address        string          `json:"address"`
	UpdatedAt      time.Time       `json:"updated_at"`
	SetBy          relaySetter     `json:"set_by"`
	Hosts          []relayHostView `json:"hosts"`
}

// relaySetter is who made the relay in its Google project. Whoever it is can
// reach the hosts, also after they stopped being the organization's owner.
type relaySetter struct {
	Name  string `json:"name"`
	Email string `json:"email"` // "" once the account is gone
	Owner bool   `json:"owner"` // of the organization, still
}

// viewRelay is the relay as its organization's owner sees it.
func (s *Server) viewRelay(p principal, relay store.Relay) relayView {
	conn := s.relays.conn(relay.ID)
	out := relayView{
		relayStateView: s.viewRelayState(relay, conn), ID: relay.ID, GoogleProject: relay.GoogleProject, ServerID: relay.ServerID, ServiceAccount: relay.ServiceAccount,
		KeyVersion: relay.KeyVersion, CAKey: relay.CAKey, Fingerprint: sshFingerprint(relay.CAKey), Address: relay.Address, UpdatedAt: relay.UpdatedAt.UTC(), Hosts: []relayHostView{},
		SetBy: relaySetter{relay.SetByName, relay.SetByEmail, relay.SetBy != nil && *relay.SetBy == p.User.ID},
	}
	for _, h := range relay.Hosts {
		_, problem := s.hostProblem(relay, store.Host{ID: h.HostID, Name: h.HostName}, conn)
		out.Hosts = append(out.Hosts, relayHostView{h.HostID, h.HostName, h.Address, h.Port, h.HostKey, utcPtr(h.LastLoginAt), utcPtr(h.OffAt), problem})
	}
	return out
}

// hostProblem is why the relay cannot reach the host now, as sessions do or,
// on Deploybot's own server, single commands.
func (s *Server) hostProblem(relay store.Relay, host store.Host, conn *relayConn) (code, msg string) {
	if host.ID == s.ServerHostID {
		return ownCommandProblem(relay, host, conn)
	}
	return relayProblem(relay, host, conn)
}

func sshFingerprint(key string) string {
	parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(parsed)
}

// sshKey is an ssh-ed25519 public key without its comment, or "".
func sshKey(text string) string {
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(text)))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 || len(options) != 0 || len(rest) != 0 {
		return ""
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

// relayOwner is the common start of the relay's routes: the owner of the
// organization.
func (s *Server) relayOwner(w http.ResponseWriter, r *http.Request, agentToo bool, action string) (principal, uuid.UUID, bool) {
	p, ok := s.require(w, r)
	if !ok || !(agentToo && p.agent()) && !requireConsole(w, p) {
		return p, uuid.Nil, false
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedOwner, action)
	return p, orgID, ok
}

// relayRefusal is why an organization's owner may not save a relay for it, or
// "" twice. has is whether there is one.
func (s *Server) relayRefusal(ctx context.Context, p principal, has, serverOwner bool) (code, msg string, err error) {
	who := s.limitValues().Choice(limits.Relays)
	if who == limits.RelaysNobody {
		return "unavailable", msgRelaysOff, nil
	}
	demo, err := s.Store.HasOutsideRole(ctx, p.User.ID)
	switch {
	case err != nil:
		return "", "", err
	case demo:
		return "forbidden", msgRelayDemo, nil
	case has || serverOwner || who == limits.RelaysOrgOwners:
		return "", "", nil
	}
	return "forbidden", msgRelayNotYet, nil
}

// asleepText is what to do about a relay that is not connected.
func (s *Server) asleepText() string {
	if !s.relaysOn() {
		return msgRelaysOff
	}
	return msgRelayAsleep
}

// handleRelayGet is GET /v1/orgs/{id}/relay. An agent reads the state and the
// ids of the hosts that a session can be asked for.
func (s *Server) handleRelayGet(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.relayOwner(w, r, true, "")
	if !ok {
		return
	}
	relay, err := s.Store.GetRelay(r.Context(), orgID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if p.agent() {
		ids := []uuid.UUID{}
		for _, h := range relay.Hosts {
			if h.OffAt == nil && h.HostID != s.ServerHostID {
				ids = append(ids, h.HostID)
			}
		}
		writeOK(w, http.StatusOK, map[string]any{"state": s.viewRelayState(relay, s.relays.conn(relay.ID)).State, "host_ids": ids})
		return
	}
	has := err == nil
	serverOwner, err := s.serverOwner().Is(r.Context(), p.User.ID.String())
	var refused string
	if err == nil {
		refused, _, err = s.relayRefusal(r.Context(), p, has, serverOwner)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	api := strings.TrimSuffix(s.RelayAudience, RelaySocketPath)
	blocks := map[string]string{"server_start": scripts.ServerStart, "host_setup": scripts.HostSetup, "host_remove": scripts.HostRemove}
	out := map[string]any{"relay": nil, "api": api, "approve_at": approveOrigin, "scripts": blocks, "may_set_up": refused == "", "off": !s.relaysOn()}
	if serverOwner {
		// Nobody else learns anything about Deploybot's own server.
		blocks["own_server_setup"], blocks["own_server_remove"] = scripts.OwnServerSetup, scripts.OwnServerRemove
		out["server_host_id"] = nil
		if s.ServerHostID != uuid.Nil {
			out["server_host_id"] = s.ServerHostID
		}
	}
	if has {
		out["relay"] = s.viewRelay(p, relay)
	}
	left, err := s.Store.ListLeftHosts(r.Context(), orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	leftHosts := []relayLeftHost{}
	for _, h := range left {
		leftHosts = append(leftHosts, relayLeftHost{h.HostID, h.Name, h.LeftAt.UTC()})
	}
	out["left_hosts"] = leftHosts
	writeOK(w, http.StatusOK, out)
}

type relayBody struct {
	GoogleProject  string `json:"google_project"`
	ServerID       string `json:"server_id"`
	ServiceAccount string `json:"service_account"`
	KeyVersion     string `json:"key_version"`
	CAKey          string `json:"ca_key"`
	Address        string `json:"address"`
	Hosts          []struct {
		HostID  uuid.UUID `json:"host_id"`
		Address string    `json:"address"`
		Port    int       `json:"port"`
		HostKey string    `json:"host_key"`
		TurnOn  bool      `json:"turn_on"`
	} `json:"hosts"`
}

// relay is the checked setup, or the message for what is wrong with it.
func (b relayBody) relay() (store.Relay, string) {
	for i, v := range []string{b.GoogleProject, b.ServerID, b.ServiceAccount, b.KeyVersion} {
		if !relayFields[i].ok.MatchString(v) {
			return store.Relay{}, "invalid " + relayFields[i].name
		}
	}
	out := store.Relay{GoogleProject: b.GoogleProject, ServerID: b.ServerID, ServiceAccount: b.ServiceAccount, KeyVersion: b.KeyVersion, CAKey: sshKey(b.CAKey)}
	if out.CAKey == "" {
		return out, msgRelayCAKey
	}
	addr, err := netip.ParseAddr(b.Address)
	if err != nil || !addr.Is4() || !addr.IsGlobalUnicast() || addr.IsPrivate() {
		return out, msgRelayAddress
	}
	out.Address = addr.String()
	if len(b.Hosts) == 0 || len(b.Hosts) > maxRelayHosts {
		return out, msgRelayHosts
	}
	for _, h := range b.Hosts {
		if _, twice := out.Host(h.HostID); twice {
			return out, msgRelayHosts
		}
		addr, err := netip.ParseAddr(h.Address)
		key := sshKey(h.HostKey)
		if err != nil || addr.Zone() != "" || addr.IsLoopback() || addr.IsUnspecified() || h.HostID == uuid.Nil || h.Port < 1 || h.Port > 65535 || key == "" {
			return out, msgRelayHost
		}
		out.Hosts = append(out.Hosts, store.RelayHost{HostID: h.HostID, Address: addr.String(), Port: h.Port, HostKey: key, TurnOn: h.TurnOn})
	}
	return out, ""
}

// handleRelayPut is PUT /v1/orgs/{id}/relay: the whole setup. An open session
// ends, and the relay connects again.
func (s *Server) handleRelayPut(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.relayOwner(w, r, false, audit.ActionRelaySet)
	if !ok {
		return
	}
	var body relayBody
	if !decodeJSON(w, r, &body) {
		return
	}
	old, err := s.Store.GetRelay(r.Context(), orgID)
	has := err == nil
	if errors.Is(err, store.ErrNotFound) {
		err = nil
	}
	var serverOwner bool
	if err == nil {
		serverOwner, err = s.serverOwner().Is(r.Context(), p.User.ID.String())
	}
	var code, msg string
	if err == nil {
		code, msg, err = s.relayRefusal(r.Context(), p, has, serverOwner)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if code != "" {
		s.auditOK(r.Context(), p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelaySet, Decision: audit.DecisionDenied, ErrorCode: &code})
		writeCode(w, code, msg)
		return
	}
	in, msg := body.relay()
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return
	}
	// Without it nobody could tell which host takes no sessions.
	if s.ServerHostID == uuid.Nil {
		writeCode(w, "unavailable", msgHostUnknown)
		return
	}
	if _, own := in.Host(s.ServerHostID); own && !serverOwner {
		writeCode(w, "forbidden", msgRelayOwnHost)
		return
	}
	if !s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelaySet}, msgRelayStepUp) {
		return
	}
	if slices.ContainsFunc(in.Hosts, func(h store.RelayHost) bool { return h.TurnOn }) {
		if conn := s.relays.conn(old.ID); conn != nil && conn.can(wire.CanTurnOn) {
			writeCode(w, "conflict", msgTurnOnThere)
			return
		}
	}
	in.ID, in.OrgID, in.CreatedAt, in.UpdatedAt, in.SetBy = uuid.New(), orgID, s.now(), s.now(), idPtr(p.User.ID)
	ctx := context.WithoutCancel(r.Context())
	relay, err := s.Store.PutRelay(ctx, in)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", "one of the hosts is not a host of this organization")
		return
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgRelayTaken)
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	s.dropOrgRelay(ctx, relay)
	s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelaySet, Detail: map[string]any{
		"relay": relay.ID.String(), "server_id": relay.ServerID, "ca_key": sshFingerprint(relay.CAKey), "hosts": len(relay.Hosts),
	}})
	writeOK(w, http.StatusOK, map[string]any{"relay": s.viewRelay(p, relay)})
}

// dropOrgRelay ends the sessions of a relay whose setup changed and closes
// its connection.
func (s *Server) dropOrgRelay(ctx context.Context, relay store.Relay) {
	s.stopOwnCommands(ctx, endRelayChanged, func(c store.OwnCommand) bool { return c.OrgID == relay.OrgID })
	s.endHostSessions(ctx, endRelayChanged, func(sess store.HostSession) bool { return sess.OrgID == relay.OrgID })
	s.closeRelay(relay.ID)
}

// handleRelayDelete is DELETE /v1/orgs/{id}/relay. The hosts go on trusting
// the key until the person runs the removal block there.
func (s *Server) handleRelayDelete(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.relayOwner(w, r, false, audit.ActionRelayDelete)
	if !ok || !s.passkeyChecked(w, r, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelayDelete}, msgRelayStepUp) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	relay, err := s.Store.GetRelay(ctx, orgID)
	if err == nil {
		err = s.Store.DeleteRelay(ctx, orgID, s.now())
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.dropOrgRelay(ctx, relay)
	s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelayDelete, Detail: map[string]any{"relay": relay.ID.String(), "hosts": len(relay.Hosts)}})
	w.WriteHeader(http.StatusNoContent)
}

// relayLeftHost is a host that is no longer the relay's and still has its setup
// until the removal block has run there (api-v1 v1.158).
type relayLeftHost struct {
	HostID uuid.UUID `json:"host_id"`
	Name   string    `json:"name"`
	LeftAt time.Time `json:"left_at"`
}

// handleRelayLeftDone is POST /v1/orgs/{id}/relay/left-hosts/done: the person
// ran the removal block on these hosts. It changes a reminder and no access.
func (s *Server) handleRelayLeftDone(w http.ResponseWriter, r *http.Request) {
	p, orgID, ok := s.relayOwner(w, r, false, audit.ActionRelayLeft)
	if !ok {
		return
	}
	var body struct {
		Hosts []struct {
			HostID uuid.UUID `json:"host_id"`
			LeftAt time.Time `json:"left_at"`
		} `json:"hosts"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	hosts := make([]store.LeftHost, 0, maxRelayHosts)
	for _, h := range body.Hosts {
		if h.HostID == uuid.Nil || h.LeftAt.IsZero() {
			writeCode(w, "bad_request", msgRelayLeft)
			return
		}
		hosts = append(hosts, store.LeftHost{HostID: h.HostID, LeftAt: h.LeftAt})
	}
	if len(hosts) == 0 || len(hosts) > maxRelayHosts {
		writeCode(w, "bad_request", msgRelayLeft)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	gone, err := s.Store.ForgetLeftHosts(ctx, orgID, hosts)
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(gone) > 0 {
		s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(orgID), Action: audit.ActionRelayLeft, Detail: map[string]any{"hosts": gone}})
	}
	w.WriteHeader(http.StatusNoContent)
}

// sshAccessHost is the host of the SSH access routes, for a console session of
// an owner or admin of its organization, with the organization's relay.
func (s *Server) sshAccessHost(w http.ResponseWriter, r *http.Request, action string) (p principal, host store.Host, relay store.Relay, ok bool) {
	if p, host, ok = s.fetchHost(w, r); !ok {
		return
	}
	if _, ok = s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, action); !ok {
		return
	}
	if ok = requireConsole(w, p); !ok {
		return
	}
	relay, err := s.Store.GetRelay(r.Context(), host.OrgID)
	if ok = err == nil || errors.Is(err, store.ErrNotFound); !ok {
		s.fail(w, err)
	}
	return
}

// hostSessionEntry is a session in a host's list.
type hostSessionEntry struct {
	hostSessionView
	Via        string `json:"via"`
	UserName   string `json:"user_name"`
	UserEmail  string `json:"user_email"`
	ClientName string `json:"client_name"`
}

func (s *Server) viewHostSessionEntry(sess store.HostSession) hostSessionEntry {
	return hostSessionEntry{s.viewHostSession("", sess), sess.Via, sess.UserName, sess.UserEmail, sess.ClientName}
}

// handleSSHAccessGet is GET /v1/hosts/{id}/ssh-access: who can get in and the
// last sessions, or with ?session=<id> the log of one.
func (s *Server) handleSSHAccessGet(w http.ResponseWriter, r *http.Request) {
	p, host, relay, ok := s.sshAccessHost(w, r, "")
	if !ok {
		return
	}
	if v := r.URL.Query().Get("session"); v != "" {
		s.writeHostSessionLog(w, r, host, v)
		return
	}
	s.writeSSHAccess(w, r, p, host, relay)
}

// writeSSHAccess answers with the state of a host's SSH access.
func (s *Server) writeSSHAccess(w http.ResponseWriter, r *http.Request, p principal, host store.Host, relay store.Relay) {
	out := struct {
		State       string             `json:"state"` // not_set_up, on or off
		Since       *time.Time         `json:"since"`
		Address     string             `json:"address"`
		Fingerprint string             `json:"fingerprint"`
		RelayFrom   string             `json:"relay_address"`
		LastLoginAt *time.Time         `json:"last_login_at"`
		Relay       relayStateView     `json:"relay"`
		Problem     string             `json:"problem"`
		TurnOn      *turnOnView        `json:"turn_on"` // nil unless it is off and the relay may do it
		Terminal    terminalView       `json:"terminal"`
		Removal     string             `json:"removal"` // the block that takes it away on the host
		Sessions    []hostSessionEntry `json:"sessions"`
		// OneCommand says that the host is Deploybot's own server, which takes
		// no sessions but one approved command at a time.
		OneCommand bool              `json:"one_command"`
		Commands   []ownCommandEntry `json:"commands"`
	}{State: "not_set_up", Removal: scripts.HostRemove, Sessions: []hostSessionEntry{}, Commands: []ownCommandEntry{}}
	conn := s.relays.conn(relay.ID)
	out.Relay, out.Terminal = s.viewRelayState(relay, conn), s.viewTerminal(relay, host, conn)
	if entry, ok := relay.Host(host.ID); ok {
		out.State, out.Since = "on", utcPtr(&relay.UpdatedAt)
		if relayHostOff(entry, conn) {
			out.State, out.Since = "off", utcPtr(entry.OffAt)
			var err error
			if out.TurnOn, err = s.viewTurnOn(r.Context(), p, host, relay, conn); err != nil {
				s.fail(w, err)
				return
			}
		} else {
			_, out.Problem = s.hostProblem(relay, host, conn)
		}
		out.Address, out.Fingerprint, out.RelayFrom, out.LastLoginAt = relayHostAddress(entry), sshFingerprint(relay.CAKey), relay.Address, utcPtr(entry.LastLoginAt)
	}
	list, err := s.Store.ListHostSessions(r.Context(), host.ID, sshAccessListMax)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, sess := range list {
		out.Sessions = append(out.Sessions, s.viewHostSessionEntry(sess))
	}
	if host.ID == s.ServerHostID {
		out.OneCommand, out.Removal = true, scripts.OwnServerRemove
		commands, err := s.Store.ListOwnCommands(r.Context(), host.ID, sshAccessListMax)
		if err != nil {
			s.fail(w, err)
			return
		}
		for _, c := range commands {
			out.Commands = append(out.Commands, s.viewOwnCommandEntry("", c))
		}
	}
	writeOK(w, http.StatusOK, out)
}

func (s *Server) writeHostSessionLog(w http.ResponseWriter, r *http.Request, host store.Host, id string) {
	sessionID, err := uuid.Parse(id)
	if err != nil {
		writeCode(w, "not_found", "not found")
		return
	}
	sess, err := s.Store.HostSessionByID(r.Context(), sessionID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if sess.HostID != host.ID || sess.OrgID != host.OrgID {
		writeCode(w, "not_found", "not found")
		return
	}
	log, ok := s.readHostCommands(w, r, sess.ID)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, struct {
		hostSessionEntry
		hostCommandPage
	}{s.viewHostSessionEntry(sess), log})
}

// handleSSHAccessOff is POST /v1/hosts/{id}/ssh-access/off. Turning it on
// again takes an approval passkey (relay_on.go).
func (s *Server) handleSSHAccessOff(w http.ResponseWriter, r *http.Request) {
	p, host, relay, ok := s.sshAccessHost(w, r, audit.ActionRelayHostOff)
	if !ok {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if err := s.Store.TurnOffRelayHost(ctx, host.ID, p.User.ID, s.now()); err != nil {
		s.fail(w, err)
		return
	}
	s.stopOwnCommands(ctx, wire.ReasonHostOff, func(c store.OwnCommand) bool { return c.HostID == host.ID })
	s.endHostSessions(ctx, wire.ReasonHostOff, func(sess store.HostSession) bool { return sess.HostID == host.ID })
	// A relay that sleeps hears it when it connects.
	if conn := s.relays.conn(relay.ID); conn != nil {
		_ = conn.turnOff(ctx, host.ID)
	}
	s.auditOK(ctx, p, store.AuditRow{OrgID: idPtr(host.OrgID), HostID: idPtr(host.ID), Action: audit.ActionRelayHostOff})
	w.WriteHeader(http.StatusNoContent)
}

// leftRelayNotices are the bell items about a relay whose maker is not the
// organization's owner any more: that person still holds its Google account
// (api-v1 v1.156). They stay until someone sets up a relay of their own.
func (s *Server) leftRelayNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	relays, err := s.Store.ListLeftRelays(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []notification
	for _, l := range relays {
		who, key := l.Email, "gone"
		if l.SetBy != nil {
			key = l.SetBy.String()
		}
		if who == "" {
			who = "The person who set it up"
		}
		out = append(out, notification{
			Key: "relay_left:" + l.RelayID.String() + ":" + key, Kind: "relay_left", Label: l.OrgName, Person: l.Email,
			Title:  who + " can still reach the hosts of " + l.OrgName + " over its SSH relay",
			Detail: "They made the relay and don't own the organization any more. Run the removal block on each host, or set up a new relay.",
			Href:   "/orgs/" + l.OrgID.String() + "/relay", At: l.UpdatedAt.UTC(),
		})
	}
	return out, nil
}
