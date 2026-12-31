package agentws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/hostpolicy"
	"github.com/more-than-code/bot-control-plane/api/internal/ingest"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

var serviceRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// ServeHTTP accepts one agent socket and blocks until it ends.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.acquireUnauth() {
		writeBusy(w)
		return
	}
	held := true
	defer func() {
		if held {
			h.releaseUnauth()
		}
	}()
	// Agents are not browsers; the Origin check is a browser CSRF control, not a TLS check.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxFrame)
	ac := &agentConn{ws: conn, parent: r.Context(), log: h.log}
	defer func() {
		h.disconnect(ac)
		ac.close(websocket.StatusInternalError, "")
	}()

	token, hasBearer := bearerToken(r)
	authed := false
	for {
		typ, data, err := ac.readFrame()
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			ac.fail(websocket.StatusUnsupportedData, "bad_request", "text frames only")
			return
		}
		f, err := parseFrame(data)
		if err != nil || f.V != 1 || f.Type == "" {
			ac.fail(websocket.StatusPolicyViolation, "bad_request", "invalid frame")
			return
		}
		if !authed {
			if hasBearer {
				if f.Type != "hello" {
					ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
					return
				}
				if !h.hello(ac, token, f) {
					return
				}
				h.releaseUnauth()
				held = false
				authed = true
				continue
			}
			switch f.Type {
			case "enroll":
				h.enroll(ac, f)
			case "enroll_request":
				h.enrollRequest(ac, f, agentAddr(r, h.enrollConfig().TrustedProxy))
			default:
				ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
			}
			return
		}
		if err := h.dispatch(ac, f); err != nil {
			return
		}
	}
}

func (ac *agentConn) readFrame() (websocket.MessageType, []byte, error) {
	// The first frame has 10s. Later frames keep a 90s budget, parented on the
	// request so shutdown cancels the read. Hijack means Server.ReadTimeout
	// does not apply to this connection.
	wait := frameWait
	if !ac.sawFrame {
		wait = firstFrameWait
	}
	ctx, cancel := context.WithTimeout(ac.parent, wait)
	defer cancel()
	typ, data, err := ac.ws.Read(ctx)
	if err == nil {
		ac.sawFrame = true
	}
	return typ, data, err
}

func (h *Hub) acquireUnauth() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unauth >= maxUnauthConns {
		return false
	}
	h.unauth++
	return true
}

func (h *Hub) releaseUnauth() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.unauth > 0 {
		h.unauth--
	}
}

func writeBusy(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"code":"unavailable","msg":"unavailable","payload":null}`))
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	scheme, rest, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func (h *Hub) enroll(ac *agentConn, f frame) {
	if !store.ValidHostName(f.Hostname) {
		ac.fail(websocket.StatusPolicyViolation, "bad_request", "invalid hostname")
		return
	}
	plain, credHash, err := secret.NewToken()
	if err != nil {
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return
	}
	credID := uuid.New()
	nodeType := "pi"
	if !f.AlwaysOn {
		nodeType = "workstation"
	}
	host, err := h.st.ConsumeJoinToken(ac.parent, secret.Hash(f.JoinToken), store.EnrollInput{
		Name:         f.Hostname,
		NodeType:     nodeType,
		OS:           f.OS,
		Arch:         f.Arch,
		AlwaysOn:     f.AlwaysOn,
		AgentVersion: f.AgentVersion,
	}, credID, credHash, h.now())
	if err != nil {
		if errors.Is(err, store.ErrUnauthorized) {
			ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
			return
		}
		h.log.Error("enroll failed")
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return
	}
	// api-v1 v1.24 item 5: the org, plus the grant's project when the
	// token carried one.
	orgID := host.OrgID
	hostID := host.ID
	h.aud.Record(ac.parent, store.AuditRow{
		Via:       audit.ViaAgent,
		OrgID:     &orgID,
		ProjectID: host.GrantProjectID(),
		HostID:    &hostID,
		Action:    audit.ActionHostEnroll,
		Decision:  audit.DecisionAllowed,
		Detail:    map[string]any{"name": f.Hostname},
	})
	err = ac.writeThenClose(enrolledFrame{
		V:            1,
		Type:         "enrolled",
		HostID:       host.ID,
		CredentialID: credID,
		Credential:   plain,
	}, websocket.StatusNormalClosure, "")
	if err != nil {
		h.log.Error("enroll write failed")
	}
}

func (h *Hub) hello(ac *agentConn, token string, f frame) bool {
	cred, host, err := h.st.LookupCredential(ac.parent, secret.Hash(token))
	if err != nil {
		if errors.Is(err, store.ErrUnauthorized) {
			ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
			return false
		}
		h.log.Error("could not look up the host credential")
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return false
	}
	if cred.RevokedAt != nil || host.RevokedAt != nil {
		ac.fail(websocket.StatusPolicyViolation, "forbidden", "forbidden")
		return false
	}
	hostID, err := uuid.Parse(f.HostID)
	if err != nil || hostID != cred.HostID {
		ac.fail(websocket.StatusPolicyViolation, "forbidden", "forbidden")
		return false
	}
	if f.CredentialID != "" {
		credID, err := uuid.Parse(f.CredentialID)
		if err != nil || credID != cred.ID {
			ac.fail(websocket.StatusPolicyViolation, "forbidden", "forbidden")
			return false
		}
	}
	old := h.register(ac, host.ID)
	h.retire(old)
	if err := h.st.TouchHost(ac.parent, host.ID, h.now(), f.AgentVersion, f.OS, f.Arch); err != nil {
		h.unregister(ac)
		h.log.Error("touch host failed", "host_id", host.ID.String())
		ac.fail(websocket.StatusInternalError, "error", "unavailable")
		return false
	}
	h.storePrograms(ac, f.Programs)
	h.storeSpecs(ac, f.Specs)
	h.upsertServices(ac, f.Services, servicesComplete(f.ServicesComplete))
	ac.configMu.Lock() // until hello_ok is written: no config_update comes before it
	cfg, err := h.agentConfig(ac.parent, host.ID)
	if err != nil {
		h.log.Error("agent config failed", "host_id", host.ID.String())
		cfg = configBody{MetricsIntervalSec: metricsEvery, ProcessIntervalSec: processEvery, HealthChecks: []checkJSON{}}
	}
	ac.logLimits = cfg.LogLimits.wire()
	msg := helloOKFrame{
		V:            1,
		Type:         "hello_ok",
		HostID:       host.ID,
		HeartbeatSec: heartbeatSec,
		ServerTime:   h.now().UTC().Format(time.RFC3339),
		Config:       cfg,
		PloopDisks:   true,
	}
	// agent-protocol v1.32: the host's org slug. Without it the agent
	// reports the org as unknown, so a failed read does not stop the hello.
	if org, err := h.st.GetOrg(ac.parent, host.OrgID); err == nil {
		msg.Org = org.Slug
	} else {
		h.log.Error("org lookup failed", "host_id", host.ID.String())
	}
	err = ac.write(msg)
	ac.configMu.Unlock()
	if err != nil {
		h.unregister(ac)
		h.log.Error("hello_ok write failed", "host_id", host.ID.String())
		ac.close(websocket.StatusInternalError, "")
		return false
	}
	// api-v1 v1.35 item 5: the full edge config again on every hello. The
	// hook runs apart from the read loop, which delivers the task result.
	h.notifyEdge(host.ID, true)
	// api-v1 v1.48 item 2: an acknowledged hello may settle an upgrade.
	h.helloUpgrade(ac, f.AgentVersion, f.LastUpgrade)
	return true
}

func (h *Hub) dispatch(ac *agentConn, f frame) error {
	switch f.Type {
	case "enroll":
		ac.fail(websocket.StatusPolicyViolation, "unauthenticated", "unauthenticated")
		return errClosed
	case "ping":
		return h.onPing(ac)
	case "services":
		h.upsertServices(ac, f.Services, true)
		h.listenerActivity(ac, f.ListenerActivity)
		// A deploy, stop or removal changes which routes a host serves. An
		// agent from v1.37 on reports every minute: an unchanged set still
		// asks only every 5 minutes, so a failing edge is not tried more.
		if now := h.now(); !bytes.Equal(ac.services, f.Services) || now.Sub(ac.edgeAt) >= edgeAskEvery {
			ac.services, ac.edgeAt = f.Services, now
			h.notifyEdge(ac.hostID, false)
			go h.PushLogLimits(ac.parent, ac.hostID)
		}
		return nil
	case "metrics":
		return h.onMetrics(ac, f)
	case "task_result":
		return h.onTaskResult(ac, f)
	case "task_reject":
		h.onTaskReject(ac, f)
		return nil
	case "auto_action":
		return h.onAutoAction(ac, f)
	case "host_files_status":
		h.onHostFilesStatus(ac, f)
		return nil
	case "log_limit":
		h.onLogLimit(ac, f)
		return nil
	case "agent_upgrade_result":
		h.onUpgradeResult(ac, f)
		return nil
	default:
		h.log.Info("ignored agent frame", "type", f.Type)
		return nil
	}
}

func (h *Hub) onPing(ac *agentConn) error {
	at := h.now()
	h.notePing(ac, at)
	if err := h.st.TouchHost(ac.parent, ac.hostID, at, "", "", ""); err != nil {
		h.log.Error("touch host failed", "host_id", ac.hostID.String())
	}
	return ac.write(map[string]any{
		"v":    1,
		"type": "pong",
		"ts":   at.UTC().Format(time.RFC3339),
	})
}

// storePrograms writes the hello programs object. An absent or null value
// clears a policy stored on an earlier connection. An object that is not
// the v1.3 shape is stored as disabled with no run_as.
func (h *Hub) storePrograms(ac *agentConn, raw json.RawMessage) {
	programs, ok := parsePrograms(raw)
	if !ok {
		programs = &store.HostPrograms{Enabled: false, RunAs: []string{}}
	}
	ac.healthPolicy = programs != nil && programs.HealthPolicy
	if err := h.st.SetHostPrograms(ac.parent, ac.hostID, programs); err != nil {
		h.log.Error("programs update failed", "host_id", ac.hostID.String())
	}
}

// programsKeys are the hello.programs keys this API knows: the JSON names
// of store.HostPrograms, which also carries project_listed.
var programsKeys = func() map[string]bool {
	keys := map[string]bool{}
	t := reflect.TypeFor[store.HostPrograms]()
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}()

// knownProgramsKeys drops the top-level keys of a hello.programs object that
// this API does not know (agent-protocol v1.31), so an agent may advertise a
// new capability before the API that uses it. The values of known keys,
// nested objects included, are left for the strict decode in parsePrograms.
// A value that is not a JSON object is refused.
func knownProgramsKeys(raw json.RawMessage) (json.RawMessage, bool) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil || all == nil {
		return nil, false
	}
	for k := range all {
		if !programsKeys[k] {
			delete(all, k)
		}
	}
	out, err := json.Marshal(all)
	return out, err == nil
}

func parsePrograms(raw json.RawMessage) (*store.HostPrograms, bool) {
	if len(bytes.TrimSpace(raw)) == 0 || string(raw) == "null" {
		return nil, true
	}
	known, ok := knownProgramsKeys(raw)
	if !ok {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(known))
	dec.DisallowUnknownFields()
	// project_listed is computed by the API (api-v1 v1.23); it is not a hello
	// field. The outer field shadows the embedded one so a hello that sends
	// it is refused.
	var wire struct {
		store.HostPrograms
		ProjectListed json.RawMessage `json:"project_listed"`
	}
	if err := dec.Decode(&wire); err != nil || wire.ProjectListed != nil {
		return nil, false
	}
	p := wire.HostPrograms
	if p.RunAs == nil {
		p.RunAs = []string{}
	}
	// agent-protocol v1.12 item 5: at most 32 project slugs.
	if len(p.Projects) > maxHelloProjects {
		return nil, false
	}
	for _, slug := range p.Projects {
		if !helloSlugRe.MatchString(slug) {
			return nil, false
		}
	}
	if !validSharedNetworks(p.SharedNetworks) {
		return nil, false
	}
	// agent-protocol v1.18 item 3.
	if !validHostFiles(p.HostFiles) {
		return nil, false
	}
	// agent-protocol v1.22 item 1: patterns only from an opted-in host.
	if len(p.ImagePatterns) > hostpolicy.MaxImages || (!p.ConsolePolicy && p.ImagePatterns != nil) {
		return nil, false
	}
	for _, pat := range p.ImagePatterns {
		if !hostpolicy.ValidPattern(pat) {
			return nil, false
		}
	}
	// agent-protocol v1.15 item 2: the pinned Caddy image, by digest.
	if p.Edge != nil && p.Edge.Image != "" && !edgeImageRe.MatchString(p.Edge.Image) {
		return nil, false
	}
	// api-v1 v1.83: a value out of bounds drops the key, not the object.
	if p.PrivatePorts != nil && !validPrivatePorts(*p.PrivatePorts) {
		p.PrivatePorts = nil
	}
	// api-v1 v1.25 amendment A2: a network's "projects": null is no members.
	for i := range p.SharedNetworks {
		if p.SharedNetworks[i].Projects == nil {
			p.SharedNetworks[i].Projects = []string{}
		}
	}
	return &p, true
}

// rfc1918 is the private IPv4 space a shared network subnet must lie in.
var rfc1918 = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

// privateInterfaceRe is the agent's private_interface name rule.
var privateInterfaceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,14}$`)

// sharedAddressSpace is 100.64.0.0/10, which Tailscale and NetBird use.
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

// validPrivatePorts checks hello.programs.private_ports (agent-protocol
// v1.34): an interface name or "", and a canonical private IPv4 address or
// "". An address without an interface is refused.
func validPrivatePorts(p store.HostPrivatePorts) bool {
	if p.Interface == "" {
		return p.Address == ""
	}
	if !privateInterfaceRe.MatchString(p.Interface) {
		return false
	}
	if p.Address == "" {
		return true
	}
	addr, err := netip.ParseAddr(p.Address)
	if err != nil || addr.String() != p.Address {
		return false
	}
	return sharedAddressSpace.Contains(addr) || slices.ContainsFunc(rfc1918, func(r netip.Prefix) bool { return r.Contains(addr) })
}

// validSharedNetworks checks hello.programs.shared_networks (api-v1 v1.25
// item 2): caps, unique valid names, a canonical RFC 1918 subnet with a
// prefix from 16 to 28, and unique valid member slugs. nil (key absent)
// is valid. It does not change nets.
func validSharedNetworks(nets []store.SharedNetwork) bool {
	if len(nets) > maxHelloNetworks {
		return false
	}
	names := map[string]struct{}{}
	for _, n := range nets {
		if !catalog.ValidNetworkName(n.Name) || !validSharedSubnet(n.Subnet) {
			return false
		}
		if _, dup := names[n.Name]; dup {
			return false
		}
		names[n.Name] = struct{}{}
		if len(n.Projects) > maxHelloMembers {
			return false
		}
		slugs := map[string]struct{}{}
		for _, slug := range n.Projects {
			if !helloSlugRe.MatchString(slug) {
				return false
			}
			if _, dup := slugs[slug]; dup {
				return false
			}
			slugs[slug] = struct{}{}
		}
	}
	return true
}

func validSharedSubnet(cidr string) bool {
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Masked() != prefix || prefix.String() != cidr {
		return false
	}
	if prefix.Bits() < 16 || prefix.Bits() > 28 {
		return false
	}
	for _, private := range rfc1918 {
		if private.Contains(prefix.Addr()) {
			return true
		}
	}
	return false
}

// Hello caps: maxHelloProjects is agent-protocol v1.12 item 5;
// maxHelloNetworks (shared networks) and maxHelloMembers (member slugs per
// network) are agent-protocol v1.13 item 1. helloSlugRe is the runner.toml
// projects grammar (agent-protocol v1.4).
const (
	maxHelloProjects = 32
	maxHelloNetworks = 8
	maxHelloMembers  = 32
)

var helloSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// edgeImageRe is hello.programs.edge.image: a repository pinned by digest.
var edgeImageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._/:-]{0,200}@sha256:[0-9a-f]{64}$`)

// servicesComplete is true when hello omits services_complete or sends true.
// JSON null is incomplete. A non-bool never reaches here: parseFrame rejects it.
func servicesComplete(raw json.RawMessage) bool {
	if len(bytes.TrimSpace(raw)) == 0 {
		return true
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	return v
}

func (h *Hub) upsertServices(ac *agentConn, raw json.RawMessage, complete bool) {
	if !complete {
		return
	}
	items, presence, report := h.discoveredReport(raw)
	if !report {
		return
	}
	if err := h.st.UpsertDiscovered(ac.parent, ac.hostID, items, h.now(), true, presence); err != nil {
		h.log.Error("services upsert failed", "host_id", ac.hostID.String())
	}
}

// discoveredReport parses a services array. An absent, blank, or null payload
// is not a report. An empty array is a complete empty set. A non-empty array
// whose every element fails validation is not a report. Valid elements of a
// mixed array are upserted, and presence is applied only when every element
// was valid.
func (h *Hub) discoveredReport(raw json.RawMessage) ([]store.Discovered, bool, bool) {
	if len(strings.TrimSpace(string(raw))) == 0 || string(raw) == "null" {
		return nil, false, false
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		h.log.Warn("skip service", "name", "")
		return nil, false, false
	}
	if len(items) == 0 {
		return []store.Discovered{}, true, true
	}
	out := make([]store.Discovered, 0, len(items))
	dropped, hidden := false, false
	for _, item := range items {
		d, ok := h.oneService(item)
		if !ok {
			dropped = true
			continue
		}
		// The container of a backup run or of a volume's copy comes and goes:
		// it is not a service.
		if d.Owner != nil && (strings.HasPrefix(d.Owner.Entry, store.BackupEntryPrefix) || strings.HasPrefix(d.Owner.Entry, store.VolumeCopyEntryPrefix)) {
			hidden = true
			continue
		}
		out = append(out, d)
	}
	if len(out) == 0 && (dropped || !hidden) {
		return nil, false, false
	}
	return out, !dropped, true
}

func (h *Hub) oneService(raw json.RawMessage) (store.Discovered, bool) {
	var peek struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(raw, &peek)
	var in struct {
		Name          string          `json:"name"`
		Kind          string          `json:"kind"`
		Ports         []int           `json:"ports"`
		SystemdUnit   *string         `json:"systemd_unit"`
		SystemdScope  *string         `json:"systemd_scope"`
		ContainerName *string         `json:"container_name"`
		ImageDigest   *string         `json:"image_digest"`
		ProcessName   *string         `json:"process_name"`
		User          json.RawMessage `json:"user"`
		Owner         json.RawMessage `json:"owner"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || !validService(in.Name, in.Kind, in.Ports, in.SystemdScope) {
		h.log.Warn("skip service", "name", clipName(peek.Name))
		return store.Discovered{}, false
	}
	digest, digestOK := serviceDigest(in.ImageDigest)
	if !digestOK || !containerToken(in.ContainerName) {
		h.log.Warn("skip service", "name", clipName(peek.Name))
		return store.Discovered{}, false
	}
	if in.ContainerName != nil {
		redacted := ingest.RedactCmdline(*in.ContainerName)
		in.ContainerName = &redacted
	}
	ports := in.Ports
	if ports == nil {
		ports = []int{}
	}
	return store.Discovered{
		Name:          in.Name,
		Kind:          in.Kind,
		Ports:         ports,
		SystemdUnit:   in.SystemdUnit,
		SystemdScope:  in.SystemdScope,
		ContainerName: in.ContainerName,
		ImageDigest:   digest,
		ProcessName:   in.ProcessName,
		OwnerUser:     ownerUser(in.User),
		Owner:         discoveredOwner(in.Owner),
	}, true
}

func discoveredOwner(raw json.RawMessage) *store.DiscoveredOwner {
	if len(bytes.TrimSpace(raw)) == 0 || string(raw) == "null" {
		return nil
	}
	var o struct {
		Kind    string `json:"kind"`
		Project string `json:"project"`
		Entry   string `json:"entry"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil
	}
	if o.Kind == "" && o.Project == "" && o.Entry == "" {
		return nil
	}
	return &store.DiscoveredOwner{Kind: o.Kind, Project: o.Project, Entry: o.Entry}
}

// ownerUser reads Discovered.user. A missing, null, or non-string value
// becomes nil. The store drops strings that are not printable account names.
// A bad user does not drop the service.
func ownerUser(raw json.RawMessage) *string {
	if strings.TrimSpace(string(raw)) == "" || string(raw) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	return &s
}

func validService(name, kind string, ports []int, scope *string) bool {
	if !serviceRe.MatchString(name) {
		return false
	}
	if kind != "systemd" && kind != "process" && kind != "container" {
		return false
	}
	for _, p := range ports {
		if p < 1 || p > 65535 {
			return false
		}
	}
	if scope != nil && *scope != "system" && *scope != "user" {
		return false
	}
	return true
}

// serviceDigest accepts a missing or empty digest. Anything else must be sha256:64 hex.
func serviceDigest(raw *string) (*string, bool) {
	if raw == nil || *raw == "" {
		return nil, true
	}
	if !catalog.ValidDigest(*raw) {
		return nil, false
	}
	return raw, true
}

func containerToken(name *string) bool {
	if name == nil {
		return true
	}
	if *name == "" || len(*name) > 128 {
		return false
	}
	for i := 0; i < len(*name); i++ {
		c := (*name)[i]
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func clipName(name string) string {
	if len(name) > 128 {
		return name[:128]
	}
	return name
}

func (h *Hub) onMetrics(ac *agentConn, f frame) error {
	now := h.now()
	if !ac.allowMetrics(now) {
		if ac.metricLogged.IsZero() || now.Sub(ac.metricLogged) >= time.Minute {
			ac.metricLogged = now
			h.log.Warn("metrics rate limited", "host_id", ac.hostID.String())
		}
		return nil
	}
	dockerHealth := false
	if host, err := h.st.GetHost(ac.parent, ac.hostID); err == nil && host.Programs != nil {
		dockerHealth = host.Programs.DockerHealth
	}
	id, samples, err := ingest.ValidateBatch(f.BatchID, f.Samples, dockerHealth)
	if err != nil {
		reason := "invalid"
		var rej *ingest.Reject
		if errors.As(err, &rej) {
			reason = rej.Reason
		}
		h.log.Warn("metrics rejected", "reason", reason)
		return nil
	}
	if h.seen.Has(ac.hostID, id) {
		h.seen.Add(ac.hostID, id)
		return ac.write(metricsAck(id))
	}
	_, err = h.st.InsertBatch(ac.parent, ac.hostID, id, samples, h.now())
	if err != nil {
		h.log.Error("metrics insert failed")
		return nil
	}
	h.seen.Add(ac.hostID, id)
	return ac.write(metricsAck(id))
}

// allowMetrics is a token bucket: 2 frames per second, burst 20.
func (ac *agentConn) allowMetrics(now time.Time) bool {
	if ac.metricAt.IsZero() {
		ac.metricTokens = metricsBurst
	} else if elapsed := now.Sub(ac.metricAt); elapsed > 0 {
		ac.metricTokens += elapsed.Seconds() * metricsPerSec
		if ac.metricTokens > metricsBurst {
			ac.metricTokens = metricsBurst
		}
	}
	ac.metricAt = now
	if ac.metricTokens < 1 {
		return false
	}
	ac.metricTokens--
	return true
}

func metricsAck(id uuid.UUID) map[string]any {
	return map[string]any{
		"v":        1,
		"type":     "metrics_ack",
		"batch_id": id.String(),
	}
}
