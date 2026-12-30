package api

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// api-v1 v1.70 (spec docs/spec-host-enroll-approve.md): an org owner or
// admin approves or denies a host's enrol request in the console. These
// routes are console only: MCP sessions are refused before this code runs.

const (
	enrollMissLimit  = 20
	enrollMissWindow = 10 * time.Minute
)

// enrollMisses counts not_found code lookups per user, so codes cannot be
// guessed through the console. The zero value is ready to use.
type enrollMisses struct {
	mu sync.Mutex
	m  map[uuid.UUID][]time.Time
}

func (e *enrollMisses) blocked(user uuid.UUID, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.recentLocked(user, now)) >= enrollMissLimit
}

func (e *enrollMisses) miss(user uuid.UUID, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.m == nil {
		e.m = map[uuid.UUID][]time.Time{}
	}
	e.m[user] = append(e.recentLocked(user, now), now)
}

func (e *enrollMisses) recentLocked(user uuid.UUID, now time.Time) []time.Time {
	keep := e.m[user][:0]
	for _, at := range e.m[user] {
		if now.Sub(at) < enrollMissWindow {
			keep = append(keep, at)
		}
	}
	if len(keep) == 0 {
		delete(e.m, user)
		return nil
	}
	e.m[user] = keep
	return keep
}

// enrollView is EnrollRequest as the API answers it: the derived status,
// and every detail only while the request is pending. Once decided, only
// the code and the status are shown, plus the host to an owner or admin of
// the org it went to.
func enrollView(r store.EnrollRequest, now time.Time, orgAdmin bool) map[string]any {
	status := store.EnrollRequestStatus(r, now)
	if status != store.EnrollPending {
		out := map[string]any{"user_code": r.UserCode, "status": status, "expires_at": r.ExpiresAt.UTC()}
		if orgAdmin {
			out["org_id"] = r.OrgID
			out["name"] = r.Name
			out["grant"] = store.OneGrant(r.Grants)
			out["grants"] = grantsView(r.Grants)
			out["host_id"] = r.HostID
		}
		return out
	}
	return map[string]any{
		"user_code":     r.UserCode,
		"hostname":      r.Hostname,
		"os":            r.OS,
		"arch":          r.Arch,
		"agent_version": r.AgentVersion,
		"always_on":     r.AlwaysOn,
		"remote_addr":   r.RemoteAddr,
		"created_at":    r.CreatedAt.UTC(),
		"expires_at":    r.ExpiresAt.UTC(),
		"status":        status,
		"org_id":        nil,
		"name":          nil,
		"grant":         nil,
		"grants":        grantsView(nil),
		"host_id":       nil,
	}
}

const (
	msgGrants     = `grants must list {"project_id","level"} with level metrics or deploy, each project once`
	msgGrantTwice = "send grants or grant, not both"
)

// grantsView is grants as the API answers them: a list, never null.
func grantsView(grants []store.TokenGrant) []store.TokenGrant {
	if grants == nil {
		return []store.TokenGrant{}
	}
	return grants
}

// bodyGrants is the project access a body names: grants (api-v1 v1.146), or
// the one grant of clients from before it. ok is false when it has answered.
func bodyGrants(w http.ResponseWriter, one *store.TokenGrant, grants []store.TokenGrant) ([]store.TokenGrant, bool) {
	if one != nil {
		if grants != nil {
			writeCode(w, "bad_request", msgGrantTwice)
			return nil, false
		}
		grants = []store.TokenGrant{*one}
	}
	seen := map[uuid.UUID]bool{}
	for _, g := range grants {
		if g.ProjectID == uuid.Nil || !store.ValidAccessLevel(g.Level) || seen[g.ProjectID] {
			writeCode(w, "bad_request", msgGrants)
			return nil, false
		}
		seen[g.ProjectID] = true
	}
	return grants, true
}

// grantProjects is the projects of grants, in their order.
func grantProjects(grants []store.TokenGrant) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(grants))
	for _, g := range grants {
		ids = append(ids, g.ProjectID)
	}
	return ids
}

// auditGrants names the project access on an audit row: one project as the
// row's own, several as a list.
func auditGrants(row *store.AuditRow, grants []store.TokenGrant) {
	if one := store.OneGrant(grants); one != nil {
		row.ProjectID = idPtr(one.ProjectID)
		row.Detail["level"] = one.Level
	} else if len(grants) > 1 {
		row.Detail["grants"] = grants
	}
}

// enrollCaller is the console user, when enrol by approval is on and the
// user owns or administers at least one org; otherwise it has answered.
func (s *Server) enrollCaller(w http.ResponseWriter, r *http.Request, action string) (principal, bool) {
	if !s.EnrollApproval {
		writeCode(w, "not_found", "not found")
		return principal{}, false
	}
	p, ok := s.consoleUser(w, r)
	if !ok {
		return principal{}, false
	}
	orgs, err := s.Store.ListUserOrgs(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return principal{}, false
	}
	for _, o := range orgs {
		if store.OrgAdmin(o.Role) {
			return p, true
		}
	}
	s.deny(w, r, p, nil, nil, nil, action, &authz.Denied{Code: "forbidden"})
	return principal{}, false
}

// enrollRequest looks up the path's user code, counting misses.
func (s *Server) enrollRequest(w http.ResponseWriter, r *http.Request, p principal) (store.EnrollRequest, bool) {
	now := s.now()
	if s.enrollMiss.blocked(p.User.ID, now) {
		writeCode(w, "rate_limited", "too many unknown codes; wait a few minutes")
		return store.EnrollRequest{}, false
	}
	code, ok := auth.NormalizeUserCode(r.PathValue("user_code"))
	if !ok {
		s.enrollMiss.miss(p.User.ID, now)
		writeCode(w, "not_found", "no enrol request has this code")
		return store.EnrollRequest{}, false
	}
	req, err := s.Store.EnrollRequestByCode(r.Context(), code)
	if errors.Is(err, store.ErrNotFound) {
		s.enrollMiss.miss(p.User.ID, now)
		writeCode(w, "not_found", "no enrol request has this code")
		return store.EnrollRequest{}, false
	}
	if err != nil {
		s.fail(w, err)
		return store.EnrollRequest{}, false
	}
	return req, true
}

// orgAdminOf reports whether the user owns or administers orgID.
func (s *Server) orgAdminOf(r *http.Request, orgID *uuid.UUID, user uuid.UUID) bool {
	if orgID == nil {
		return false
	}
	role, err := s.Store.OrgRole(r.Context(), *orgID, user)
	return err == nil && store.OrgAdmin(role)
}

func (s *Server) handleEnrollGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.enrollCaller(w, r, "")
	if !ok {
		return
	}
	req, ok := s.enrollRequest(w, r, p)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, enrollView(req, s.now(), s.orgAdminOf(r, req.OrgID, p.User.ID)))
}

func (s *Server) handleEnrollApprove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.enrollCaller(w, r, audit.ActionEnrollApprove)
	if !ok {
		return
	}
	var body struct {
		OrgID  uuid.UUID          `json:"org_id"`
		Name   *string            `json:"name"`
		Grant  *store.TokenGrant  `json:"grant"`
		Grants []store.TokenGrant `json:"grants"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.OrgID == uuid.Nil {
		writeCode(w, "bad_request", "org_id is required")
		return
	}
	if body.Name != nil && *body.Name == "" {
		body.Name = nil
	}
	if body.Name != nil && !store.ValidHostName(*body.Name) {
		writeCode(w, "bad_request", "name must be 1–63 characters: lowercase letters, digits and -")
		return
	}
	grants, ok := bodyGrants(w, body.Grant, body.Grants)
	if !ok {
		return
	}
	role, err := s.Store.OrgRole(r.Context(), body.OrgID, p.User.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if !store.OrgAdmin(role) {
		var org *uuid.UUID
		if role != "" {
			org = idPtr(body.OrgID)
		}
		s.denyRow(w, r, p, org, nil, nil, nil, audit.ActionEnrollApprove, nil, &authz.Denied{Code: "forbidden"})
		return
	}
	req, ok := s.enrollRequest(w, r, p)
	if !ok {
		return
	}
	if !s.orgProjectsChangeAllowed(w, r, p, body.OrgID, audit.ActionEnrollApprove, grantProjects(grants)...) {
		return
	}
	now := s.now()
	done, err := s.Store.ApproveEnrollRequest(r.Context(), req.UserCode, store.EnrollApproval{
		OrgID: body.OrgID, Name: body.Name, Grants: grants, By: p.User.ID,
	}, now)
	switch {
	case errors.Is(err, store.ErrState):
		s.enrollConflict(w, r, req, p, now)
		return
	case errors.Is(err, store.ErrNotFound):
		writeCode(w, "not_found", msgGrantProject)
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	row := store.AuditRow{
		OrgID:  idPtr(body.OrgID),
		Action: audit.ActionEnrollApprove,
		Detail: map[string]any{"user_code": req.UserCode, "hostname": req.Hostname, "remote_addr": req.RemoteAddr},
	}
	if body.Name != nil {
		row.Detail["name"] = *body.Name
	}
	auditGrants(&row, grants)
	s.auditOK(r.Context(), p, row)
	writeOK(w, http.StatusOK, enrollView(done, now, true))
}

// enrollTakenText answers a person whose code someone else approved
// (DD cfv3): any signed-in user who learns the code can approve the host
// into an org they own, so the person setting up the host must learn it.
const enrollTakenText = "this enrol request was already approved by someone else. If you did not, run install.sh remove and enrol again."

// enrollConflict answers an approve or deny of a request that is no longer
// pending. req may be stale (a concurrent decision), so it is read again.
// The approver and the owners and admins of the org the host went to get
// the plain status; anyone else is told the host was taken.
func (s *Server) enrollConflict(w http.ResponseWriter, r *http.Request, req store.EnrollRequest, p principal, now time.Time) {
	if cur, err := s.Store.EnrollRequestByCode(r.Context(), req.UserCode); err == nil {
		req = cur
	}
	status := store.EnrollRequestStatus(req, now)
	mine := (req.DecidedBy != nil && *req.DecidedBy == p.User.ID) || s.orgAdminOf(r, req.OrgID, p.User.ID)
	if (status == store.EnrollApproved || status == store.EnrollConsumed) && !mine {
		writeCode(w, "conflict", enrollTakenText)
		return
	}
	writeCode(w, "conflict", "this enrol request is "+status)
}

func (s *Server) handleEnrollDeny(w http.ResponseWriter, r *http.Request) {
	p, ok := s.enrollCaller(w, r, audit.ActionEnrollDeny)
	if !ok {
		return
	}
	req, ok := s.enrollRequest(w, r, p)
	if !ok {
		return
	}
	now := s.now()
	err := s.Store.DenyEnrollRequest(r.Context(), req.UserCode, p.User.ID, now)
	if errors.Is(err, store.ErrState) {
		s.enrollConflict(w, r, req, p, now)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{
		Action: audit.ActionEnrollDeny,
		Detail: map[string]any{"user_code": req.UserCode, "hostname": req.Hostname, "remote_addr": req.RemoteAddr},
	})
	writeOK(w, http.StatusOK, nil)
}
