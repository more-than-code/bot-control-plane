package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/handle"
)

// Unique organization names (api-v1 v1.85, docs/spec-org-names.md). The
// rules are the kit's server/handle; the storage is store.OrgHandles.

// orgHandles takes one of the caller's name slots and returns the kit's
// service. It writes the refusal itself.
func (s *Server) orgHandles(w http.ResponseWriter, r *http.Request, p principal) (*handle.Service, bool) {
	if ok, wait := s.handleLimits.allow(r.Context(), s.now, handle.CheckRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return nil, false
	}
	// GitHub is never asked: first come, first served (Joe, 2026-12-24).
	svc, err := handle.New(handle.Config{Store: s.Store.OrgHandles(), SkipGitHub: true})
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	return svc, true
}

// failHandle writes a refusal of the kit with its code, and any other error
// as fail does.
func (s *Server) failHandle(w http.ResponseWriter, err error) {
	_, code, ok := handle.Status(err)
	if !ok {
		s.fail(w, err)
		return
	}
	var soon *handle.TooSoon
	switch {
	case errors.As(err, &soon):
		write(w, statusFor(code), code, "the unique name changed less than 30 days ago",
			map[string]string{"rename_after": soon.After.UTC().Format(time.RFC3339)})
	case errors.Is(err, handle.ErrInvalid):
		writeCode(w, code, "a unique name is 1 to 39 lower-case letters, digits and single hyphens")
	case errors.Is(err, handle.ErrUnavailable):
		writeCode(w, code, "this unique name is not available")
	default:
		writeCode(w, code, "")
	}
}

func (s *Server) handleOrgHandlePut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	var body struct {
		Handle string `json:"handle"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	orgID, role, ok := s.orgGate(w, r, p, orgNeedOwner, audit.ActionOrgHandle)
	if !ok {
		return
	}
	handles, ok := s.orgHandles(w, r, p)
	if !ok {
		return
	}
	before, err := s.Store.GetOrg(r.Context(), orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	name, err := handles.Rename(r.Context(), handle.Ask{PersonID: p.User.ID.String(), OrgID: orgID.String(), Name: body.Handle})
	if errors.Is(err, handle.ErrNotOwner) {
		// The role ended after the check above: refuse and audit it as that check does.
		if _, _, ok := s.orgGate(w, r, p, orgNeedOwner, audit.ActionOrgHandle); !ok {
			return
		}
	}
	if err != nil {
		s.failHandle(w, err)
		return
	}
	if before.Handle == nil || *before.Handle != name {
		s.auditOK(r.Context(), p, store.AuditRow{
			OrgID:  idPtr(orgID),
			Action: audit.ActionOrgHandle,
			Detail: map[string]any{"from": before.Handle, "to": name},
		})
	}
	org, err := s.Store.GetOrg(r.Context(), orgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	org.Role = role
	if org, err = s.withACMEEmail(r, org, role); err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, org)
}
