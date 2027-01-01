package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Host approval requests (api-v1 v1.104, spec
// docs/spec-host-approval-requests.md): an agent names the enrol codes its
// machines printed, and the person who asked approves the ticked ones on the
// console page /enroll/<id>. The agent only proposes, and learns nothing
// about a machine but its state: hostname, address and the other facts are
// on the console-only page route. Approving a machine here is what
// POST /v1/enroll-requests/{code}/approve does, as the approver.

const (
	// hostApprovalApart is how long before or after every other machine one
	// must have asked to be marked as unlike them.
	hostApprovalApart = 30 * time.Minute

	msgHostApprovalCodes  = "codes must list 1 to 20 enrol codes such as BCDF-GHJK, each once"
	msgHostApprovalTicked = "codes must name one or more machines of this request"
	msgGrantProject       = "the project is not in this organization"
	msgHostApprovalMoved  = "a machine's enrol request changed a moment ago; ask again"
)

// hostApprovalItemView is one item of the HostApprovalRequest object. It
// holds nothing the machine said about itself.
type hostApprovalItemView struct {
	Code      string     `json:"code"`
	State     string     `json:"state"`
	HostID    *uuid.UUID `json:"host_id"`
	Name      *string    `json:"name"`
	ErrorCode *string    `json:"error_code"`
	Message   *string    `json:"message"`
}

// hostApprovalView is the HostApprovalRequest object.
type hostApprovalView struct {
	State     string                 `json:"state"`
	OrgID     uuid.UUID              `json:"org_id"`
	Grant     *store.TokenGrant      `json:"grant"` // the project when there is exactly one
	Grants    []store.TokenGrant     `json:"grants"`
	Reason    string                 `json:"reason"`
	CreatedAt time.Time              `json:"created_at"`
	ExpiresAt time.Time              `json:"expires_at"`
	DoneAt    *time.Time             `json:"done_at"`
	Items     []hostApprovalItemView `json:"items"`
}

func hostApprovalItemViews(items []store.HostApprovalItem) []hostApprovalItemView {
	out := make([]hostApprovalItemView, 0, len(items))
	for _, it := range items {
		out = append(out, hostApprovalItemView{
			Code: it.Code, State: it.State, ErrorCode: nilIfEmpty(it.ErrorCode), Message: nilIfEmpty(it.Message),
		})
	}
	return out
}

// viewHostApproval is the stored request, with each approved machine as its
// enrol request has it now: enrolled with its host once it has collected its
// credential, refused when it never came to collect it.
func (s *Server) viewHostApproval(ctx context.Context, req store.HostApprovalRequest) (hostApprovalView, error) {
	v := hostApprovalView{
		State: req.StateAt(s.now()), OrgID: req.OrgID, Grant: store.OneGrant(req.Grants), Grants: grantsView(req.Grants), Reason: req.Reason,
		CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), Items: hostApprovalItemViews(req.Items),
	}
	if req.DoneAt != nil {
		t := req.DoneAt.UTC()
		v.DoneAt = &t
	}
	for i, it := range req.Items {
		if it.State != store.HostApprovalApproved {
			continue
		}
		r, err := s.Store.EnrollRequestByID(ctx, it.EnrollID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return v, err
		}
		item := &v.Items[i]
		switch store.EnrollRequestStatus(r, s.now()) {
		case store.EnrollConsumed:
			h, err := s.Store.GetHost(ctx, *r.HostID)
			if err != nil {
				return v, err
			}
			item.State, item.HostID, item.Name = store.HostApprovalEnrolled, &h.ID, &h.Name
		case store.EnrollExpired:
			code, text := store.HostApprovalExpired, "approved, but the machine did not connect again in time; run the enrol command on it again"
			item.State, item.ErrorCode, item.Message = store.HostApprovalRefused, &code, &text
		}
	}
	return v, nil
}

// hostApprovalsOn answers not_found when enrol by approval is off.
func (s *Server) hostApprovalsOn(w http.ResponseWriter) bool {
	if !s.EnrollApproval {
		writeCode(w, "not_found", "not found")
	}
	return s.EnrollApproval
}

// handleHostApprovalCreate is POST /v1/orgs/{id}/host-approval-requests. It
// decides in its handler: a delegated session may call it, since it only
// stores a proposal and lets the listed machines wait a little longer.
func (s *Server) handleHostApprovalCreate(w http.ResponseWriter, r *http.Request) {
	if !s.hostApprovalsOn(w) {
		return
	}
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionHostApprovalCreate)
	if !ok {
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/enroll/")
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so an approval link cannot be made")
		return
	}
	var body struct {
		Codes  []string           `json:"codes"`
		Grant  *store.TokenGrant  `json:"grant"`
		Grants []store.TokenGrant `json:"grants"`
		Reason *string            `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	codes := make([]string, 0, len(body.Codes))
	for _, raw := range body.Codes {
		code, ok := auth.NormalizeUserCode(raw)
		if !ok || slices.Contains(codes, code) {
			writeCode(w, "bad_request", msgHostApprovalCodes)
			return
		}
		codes = append(codes, code)
	}
	if len(codes) == 0 || len(codes) > store.MaxHostApprovalItems {
		writeCode(w, "bad_request", msgHostApprovalCodes)
		return
	}
	grants, ok := bodyGrants(w, body.Grant, body.Grants)
	if !ok {
		return
	}
	req := store.HostApprovalRequest{OrgID: orgID, Grants: grants}
	if body.Reason != nil {
		req.Reason = *body.Reason
	}
	if !reasonOK(req.Reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	if !s.hostApprovalGrantsOK(w, r, orgID, grants) {
		return
	}
	if req.Items, ok = s.hostApprovalItems(w, r, p, orgID, codes); !ok {
		return
	}
	if !slices.ContainsFunc(req.Items, func(it store.HostApprovalItem) bool { return it.State == store.HostApprovalWaiting }) {
		writeOK(w, http.StatusOK, map[string]any{
			"request_id": nil, "url": nil, "expires_at": nil, "items": hostApprovalItemViews(req.Items),
		})
		return
	}
	var err error
	if req.ClientName, req.ClientHost, err = s.askingClient(r.Context(), p); err != nil {
		s.fail(w, err)
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("host approval request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	req.UserID, req.CreatedAt, req.Via = p.User.ID, s.now(), viaKind(p.Session.Kind)
	req, err = s.Store.CreateHostApproval(r.Context(), hash, req)
	switch {
	case errors.Is(err, store.ErrHostApprovalOpen), errors.Is(err, store.ErrTooManyHostApprovals):
		writeCode(w, "conflict", err.Error())
		return
	case errors.Is(err, store.ErrState):
		writeCode(w, "conflict", msgHostApprovalMoved)
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	detail := map[string]any{"request": auditRequestRef(hash), "codes": codes, "via": viaKind(p.Session.Kind)}
	if req.ClientName != "" {
		detail["client"] = req.ClientName
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, hostApprovalRow(req, audit.ActionHostApprovalCreate, detail))
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": req.ExpiresAt.UTC(),
		"items":      hostApprovalItemViews(req.Items),
	})
}

// hostApprovalRow is an audit row of a request, with its project access.
func hostApprovalRow(req store.HostApprovalRequest, action string, detail map[string]any) store.AuditRow {
	row := store.AuditRow{OrgID: idPtr(req.OrgID), Action: action, Detail: detail}
	auditGrants(&row, req.Grants)
	return row
}

// askingClient names the connection of a delegated session, as the consent
// page does: the name the client gave itself and the address it returned to.
// Both are empty for the console.
func (s *Server) askingClient(ctx context.Context, p principal) (name, host string, err error) {
	if p.Session.GrantID == nil {
		return "", "", nil
	}
	grants, err := s.Store.ListUserGrants(ctx, p.User.ID)
	if err != nil {
		return "", "", err
	}
	for _, g := range grants {
		if g.ID == *p.Session.GrantID {
			return g.ClientName, g.RedirectHost, nil
		}
	}
	return "", "", nil
}

// hostApprovalGrantsOK checks that every project of grants is in the org. It
// is false when it has answered.
func (s *Server) hostApprovalGrantsOK(w http.ResponseWriter, r *http.Request, orgID uuid.UUID, grants []store.TokenGrant) bool {
	for _, g := range grants {
		project, err := s.Store.GetProject(r.Context(), g.ProjectID)
		if errors.Is(err, store.ErrNotFound) || (err == nil && project.OrgID != orgID) {
			writeCode(w, "not_found", msgGrantProject)
			return false
		}
		if err != nil {
			s.fail(w, err)
			return false
		}
	}
	return true
}

// hostApprovalItems looks the codes up and builds the items. A code no
// machine is waiting with refuses the whole request, by name, and counts as
// one miss each, as on the single approve page. ok is false when it has
// answered.
func (s *Server) hostApprovalItems(w http.ResponseWriter, r *http.Request, p principal, orgID uuid.UUID, codes []string) ([]store.HostApprovalItem, bool) {
	now := s.now()
	if s.enrollMiss.blocked(p.User.ID, now) {
		writeCode(w, "rate_limited", "too many unknown codes; wait a few minutes")
		return nil, false
	}
	items := make([]store.HostApprovalItem, 0, len(codes))
	missing := []string{}
	for _, code := range codes {
		req, err := s.Store.EnrollRequestByCode(r.Context(), code)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return nil, false
		}
		item := store.HostApprovalItem{Code: code, EnrollID: req.ID, State: store.HostApprovalWaiting}
		switch store.HostApprovalCheck(req, err == nil, orgID, now).Code {
		case "":
		case store.HostApprovalAlready:
			item.State = store.HostApprovalAlready
		default:
			s.enrollMiss.miss(p.User.ID, now)
			missing = append(missing, code)
		}
		items = append(items, item)
	}
	if len(missing) > 0 {
		writeCode(w, "not_found", "no machine is waiting with code "+strings.Join(missing, ", "))
		return nil, false
	}
	return items, true
}

// ownHostApproval is the caller's own host approval request.
type ownHostApproval struct {
	p    principal
	hash []byte
	req  store.HostApprovalRequest
}

// loadOwnHostApproval reads the caller's own request ({request_id} route),
// while the caller is still owner or admin of its org. consoleOnly routes
// also take a handle. An unknown or malformed id, another user's request, or
// a creator who lost the role all get not_found.
func (s *Server) loadOwnHostApproval(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownHostApproval, bool) {
	var out ownHostApproval
	if !s.hostApprovalsOn(w) {
		return out, false
	}
	p, ok := s.require(w, r)
	if !ok || (consoleOnly && !requireConsole(w, p)) {
		return out, false
	}
	hash, ok := requestHash(r.PathValue("request_id"), consoleOnly)
	if !ok {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	req, err := s.Store.GetHostApproval(r.Context(), hash)
	if errors.Is(err, store.ErrNotFound) || (err == nil && req.UserID != p.User.ID) {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	if err != nil {
		s.writeErr(w, err, false)
		return out, false
	}
	admin, err := s.isOrgAdmin(r, req.OrgID, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return out, false
	}
	if !admin {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	return ownHostApproval{p: p, hash: hash, req: req}, true
}

// handleHostApprovalGet is GET /v1/host-approval-requests/{request_id}: the
// states, console or delegated. It contacts no host.
func (s *Server) handleHostApprovalGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostApproval(w, r, false)
	if !ok {
		return
	}
	s.writeHostApproval(w, r, own.req)
}

func (s *Server) writeHostApproval(w http.ResponseWriter, r *http.Request, req store.HostApprovalRequest) {
	view, err := s.viewHostApproval(r.Context(), req)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, view)
}

// hostApprovalMachine is what the API recorded when a machine first
// connected. RemoteAddr and CreatedAt are the API's own; the rest is what
// the machine says about itself.
type hostApprovalMachine struct {
	Hostname     string    `json:"hostname"`
	OS           string    `json:"os"`
	Arch         string    `json:"arch"`
	AgentVersion string    `json:"agent_version"`
	AlwaysOn     bool      `json:"always_on"`
	RemoteAddr   string    `json:"remote_addr"`
	CreatedAt    time.Time `json:"created_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	// NewName is the name the host will get. NameTaken is true when a live
	// host of the org has the hostname.
	NewName   string `json:"new_name"`
	NameTaken bool   `json:"name_taken"`
	// Unlike marks a machine unlike the others: "network", or "earlier",
	// "later" or "apart" with UnlikeMinutes to the nearest other machine.
	Unlike        *string `json:"unlike"`
	UnlikeMinutes *int    `json:"unlike_minutes"`
}

// hostApprovalPageItem is an item with its machine, which is null once the
// machine can no longer be approved, except into this org.
type hostApprovalPageItem struct {
	hostApprovalItemView
	Machine    *hostApprovalMachine `json:"machine"`
	CanRun     bool                 `json:"can_run"`
	ReasonCode *string              `json:"reason_code"`
	Reason     *string              `json:"reason"`
}

type hostApprovalProject struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type hostApprovalClient struct {
	Name string `json:"name"`
	Host string `json:"host"`
}

// handleHostApprovalPage is GET /v1/host-approval-requests/{request_id}/page:
// the request with each machine as it first connected. Console only.
func (s *Server) handleHostApprovalPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostApproval(w, r, true)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	view, err := s.viewHostApproval(ctx, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	org, err := s.Store.GetOrg(ctx, req.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err := s.Store.ListOrgProjects(ctx, req.OrgID, own.p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	projects := make([]hostApprovalProject, 0, len(list))
	for _, pr := range list {
		projects = append(projects, hostApprovalProject{ID: pr.ID, Name: pr.Name})
	}
	items, err := s.hostApprovalPageItems(ctx, req, view.Items)
	if err != nil {
		s.fail(w, err)
		return
	}
	var client *hostApprovalClient
	if req.ClientName != "" {
		client = &hostApprovalClient{Name: req.ClientName, Host: req.ClientHost}
	}
	writeOK(w, http.StatusOK, struct {
		hostApprovalView
		Items    []hostApprovalPageItem `json:"items"`
		OrgName  string                 `json:"org_name"`
		Projects []hostApprovalProject  `json:"projects"`
		AskedBy  *hostApprovalClient    `json:"asked_by"`
		requestVia
	}{view, items, org.Name, projects, client, viaOf(req.RequestMeta)})
}

func (s *Server) hostApprovalPageItems(ctx context.Context, req store.HostApprovalRequest, views []hostApprovalItemView) ([]hostApprovalPageItem, error) {
	hosts, _, err := s.Store.ListOrgHosts(ctx, req.OrgID, 10000, nil)
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, h := range hosts {
		if h.RevokedAt == nil {
			live[h.Name] = true
		}
	}
	names := map[string]bool{}
	out := make([]hostApprovalPageItem, len(req.Items))
	machines := []*hostApprovalMachine{}
	for i, it := range req.Items {
		out[i].hostApprovalItemView = views[i]
		r, err := s.Store.EnrollRequestByID(ctx, it.EnrollID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		block := store.HostApprovalCheck(r, err == nil, req.OrgID, s.now())
		out[i].CanRun = block.Code == "" && it.State == store.HostApprovalWaiting
		out[i].ReasonCode, out[i].Reason = nilIfEmpty(block.Code), nilIfEmpty(block.Message)
		if block.Code != "" && block.Code != store.HostApprovalAlready {
			continue
		}
		m := &hostApprovalMachine{
			Hostname: r.Hostname, OS: r.OS, Arch: r.Arch, AgentVersion: r.AgentVersion, AlwaysOn: r.AlwaysOn,
			RemoteAddr: r.RemoteAddr, CreatedAt: r.CreatedAt.UTC(), ExpiresAt: r.ExpiresAt.UTC(), NewName: r.Hostname,
		}
		if block.Code == "" {
			m.NameTaken = live[r.Hostname]
			if m.NewName, err = store.Unique(r.Hostname, 63, func(n string) bool { return live[n] || names[n] }); err != nil {
				return nil, err
			}
			names[m.NewName] = true
		}
		out[i].Machine = m
		machines = append(machines, m)
	}
	markUnlike(machines)
	return out, nil
}

// markUnlike marks the machines that stand out by the two facts that are the
// API's own. By address: at least two others share a network and this one is
// outside it. By time: it asked more than hostApprovalApart before or after
// every other one.
func markUnlike(machines []*hostApprovalMachine) {
	count := map[string]int{}
	for _, m := range machines {
		count[addrNetwork(m.RemoteAddr)]++
	}
	for _, m := range machines {
		mark := func(code string) { m.Unlike = &code }
		for network, n := range count {
			if n >= 2 && network != addrNetwork(m.RemoteAddr) {
				mark("network")
			}
		}
		if m.Unlike != nil || len(machines) < 2 {
			continue
		}
		nearest := time.Duration(math.MaxInt64)
		earlier, later := false, false
		for _, other := range machines {
			if other == m {
				continue
			}
			gap := other.CreatedAt.Sub(m.CreatedAt)
			earlier, later = earlier || gap > 0, later || gap < 0
			nearest = min(nearest, gap.Abs())
		}
		if nearest <= hostApprovalApart {
			continue
		}
		switch {
		case !later:
			mark("earlier")
		case !earlier:
			mark("later")
		default:
			mark("apart")
		}
		minutes := int(nearest / time.Minute)
		m.UnlikeMinutes = &minutes
	}
}

// addrNetwork is the network an address is compared by: its IPv4 /24 or
// IPv6 /64, or the text itself when it is not an address.
func addrNetwork(addr string) string {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return addr
	}
	a = a.Unmap().WithZone("")
	bits := 64
	if a.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(a, bits).Masked().String()
}

// handleHostApprovalApprove is POST /v1/host-approval-requests/{request_id}/approve
// {"codes":[…],"grants":[{…}]}: approve the ticked machines as the caller,
// with the project access as the page has it. It ends the request, also when
// some machines were refused. Console only.
func (s *Server) handleHostApprovalApprove(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostApproval(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	var body struct {
		Codes  []string           `json:"codes"`
		Grant  *store.TokenGrant  `json:"grant"`
		Grants []store.TokenGrant `json:"grants"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	for _, code := range body.Codes {
		if !slices.ContainsFunc(own.req.Items, func(it store.HostApprovalItem) bool { return it.Code == code }) {
			writeCode(w, "bad_request", msgHostApprovalTicked)
			return
		}
	}
	if len(body.Codes) == 0 {
		writeCode(w, "bad_request", msgHostApprovalTicked)
		return
	}
	grants, ok := bodyGrants(w, body.Grant, body.Grants)
	if !ok || !s.hostApprovalGrantsOK(w, r, own.req.OrgID, grants) {
		return
	}
	if !s.orgProjectsChangeAllowed(w, r, own.p, own.req.OrgID, audit.ActionHostApprovalApprove, grantProjects(grants)...) {
		return
	}
	// The store checks every machine again and writes the approvals and the
	// request's end in one transaction with the request's row locked, so two
	// taps never both run.
	req, err := s.Store.ApproveHostApproval(r.Context(), own.hash, own.p.User.ID, body.Codes, grants, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditHostApproval(context.WithoutCancel(r.Context()), own, req)
	s.writeHostApproval(w, r, req)
}

// auditHostApproval writes the usual row of each machine the approval let
// in, marked with the request, and then the request's own.
func (s *Server) auditHostApproval(ctx context.Context, own ownHostApproval, req store.HostApprovalRequest) {
	ref := auditRequestRef(own.hash)
	results := make([]map[string]string, 0, len(req.Items))
	for i, it := range req.Items {
		result := map[string]string{"user_code": it.Code, "state": it.State}
		if it.ErrorCode != "" {
			result["error_code"] = it.ErrorCode
		}
		results = append(results, result)
		if it.State != store.HostApprovalApproved || own.req.Items[i].State != store.HostApprovalWaiting {
			continue
		}
		detail := map[string]any{"user_code": it.Code}
		if r, err := s.Store.EnrollRequestByID(ctx, it.EnrollID); err == nil {
			detail["hostname"], detail["remote_addr"] = r.Hostname, r.RemoteAddr
		}
		s.auditOK(audit.WithHostApproval(ctx, ref), own.p, hostApprovalRow(req, audit.ActionEnrollApprove, detail))
	}
	s.auditOK(ctx, own.p, hostApprovalRow(req, audit.ActionHostApprovalApprove, map[string]any{"request": ref, "machines": results}))
}

// handleHostApprovalDecline is POST /v1/host-approval-requests/{request_id}/decline.
// It ends the link and decides nothing about the machines. Console only.
func (s *Server) handleHostApprovalDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnHostApproval(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	err := s.Store.DeclineHostApproval(r.Context(), own.hash, own.p.User.ID, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, store.AuditRow{
		OrgID:  idPtr(own.req.OrgID),
		Action: audit.ActionHostApprovalDecline,
		Detail: map[string]any{"request": auditRequestRef(own.hash)},
	})
	writeOK(w, http.StatusOK, nil)
}
