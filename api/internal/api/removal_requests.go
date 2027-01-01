package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Removal requests (api-v1 v1.101, spec docs/spec-removal-requests.md): an
// agent names hosts that are gone for good, and the person who asked removes
// the ticked ones on the console page /remove/<id>. The agent only proposes.
// Approve checks each host again and revokes and archives it as the
// approver, with the authorization and audit rows of the two host routes.

const (
	// hostSettle is how long a host still counts as connected after its last
	// ping or the API's start, whichever is later. The API knows connections
	// only in memory: right after a restart every host looks offline until
	// its agent dials in again (its backoff is at most 36 s).
	hostSettle = 2 * time.Minute
	// maxRemovalServices is the most service names per host on the page.
	maxRemovalServices = 20

	msgRemovalItems   = `items must list 1 to 20 hosts, each {"kind":"host","id"} once`
	msgRemovalTicked  = "items must name one or more hosts of this request"
	msgRemovalRunning = "this request is being answered right now; reload in a minute"
)

// Why a host cannot be removed here: error_code of a refused item and
// reason_code on the page.
const (
	removalOnline   = "online"
	removalRecent   = "recently_connected"
	removalDatabase = "has_database"
	removalGone     = "not_found"
	removalRemoved  = "already_removed"
)

// removalBlock is why a host cannot be removed here; the zero value is that
// it can. text reads after the host's name.
type removalBlock struct{ code, text string }

var removalDatabaseBlock = removalBlock{removalDatabase, "has database backups; remove it on its own page"}

// removalBlocked checks a host that is not archived against the rules of the
// spec: no agent connected, and no database in backups.
func (s *Server) removalBlocked(h store.Host, hasDatabase bool) removalBlock {
	if h.RevokedAt == nil {
		if s.hostStatus(h) == "online" {
			return removalBlock{removalOnline, "is online; remove it on its own page"}
		}
		since := time.Time{}
		if s.Hub != nil {
			since = s.Hub.Started()
		}
		if h.LastSeenAt != nil && h.LastSeenAt.After(since) {
			since = *h.LastSeenAt
		}
		if s.now().Sub(since) < hostSettle {
			return removalBlock{removalRecent, "was connected a moment ago; try again in two minutes"}
		}
	}
	if hasDatabase {
		return removalDatabaseBlock
	}
	return removalBlock{}
}

// removalItemView is one item of the RemovalRequest object.
type removalItemView struct {
	Kind      string    `json:"kind"`
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	State     string    `json:"state"`
	ErrorCode *string   `json:"error_code"`
	Message   *string   `json:"message"`
	// Now is the host right now, on the page data only.
	Now *removalNow `json:"now,omitempty"`
}

// removalRequestView is the RemovalRequest object.
type removalRequestView struct {
	State     string            `json:"state"`
	OrgID     uuid.UUID         `json:"org_id"`
	Reason    string            `json:"reason"`
	CreatedAt time.Time         `json:"created_at"`
	ExpiresAt time.Time         `json:"expires_at"`
	DoneAt    *time.Time        `json:"done_at"`
	Items     []removalItemView `json:"items"`
}

func (s *Server) viewRemovalRequest(req store.RemovalRequest) removalRequestView {
	v := removalRequestView{
		State: req.StateAt(s.now()), OrgID: req.OrgID, Reason: req.Reason,
		CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), Items: removalItemViews(req.Items),
	}
	if req.DoneAt != nil {
		t := req.DoneAt.UTC()
		v.DoneAt = &t
	}
	return v
}

func removalItemViews(items []store.RemovalItem) []removalItemView {
	out := make([]removalItemView, 0, len(items))
	for _, it := range items {
		out = append(out, removalItemView{
			Kind: it.Kind, ID: it.ID, Name: it.Name, State: it.State,
			ErrorCode: nilIfEmpty(it.ErrorCode), Message: nilIfEmpty(it.Message),
		})
	}
	return out
}

// handleRemovalRequestCreate is POST /v1/orgs/{id}/removal-requests. It
// decides in its handler: a delegated session may call it, since it only
// stores a proposal and changes nothing else.
func (s *Server) handleRemovalRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	orgID, _, ok := s.orgGate(w, r, p, orgNeedAdmin, audit.ActionRemovalRequestCreate)
	if !ok {
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/remove/")
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a removal link cannot be made")
		return
	}
	var body struct {
		Items []struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		} `json:"items"`
		Reason *string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ids := make([]uuid.UUID, 0, len(body.Items))
	for _, it := range body.Items {
		id, err := uuid.Parse(it.ID)
		if err != nil || it.Kind != store.RemovalHost || slices.Contains(ids, id) {
			writeCode(w, "bad_request", msgRemovalItems)
			return
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > store.MaxRemovalItems {
		writeCode(w, "bad_request", msgRemovalItems)
		return
	}
	req := store.RemovalRequest{OrgID: orgID}
	if body.Reason != nil {
		req.Reason = *body.Reason
	}
	if !reasonOK(req.Reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	if req.Items, ok = s.removalItems(w, r, orgID, ids); !ok {
		return
	}
	names := []string{}
	for _, it := range req.Items {
		if it.State == store.RemovalProposed {
			names = append(names, it.Name)
		}
	}
	if len(names) == 0 {
		writeOK(w, http.StatusOK, map[string]any{
			"request_id": nil, "url": nil, "expires_at": nil, "items": removalItemViews(req.Items),
		})
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("removal request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	req.UserID, req.CreatedAt, req.ExpiresAt, req.Via = p.User.ID, now, now.Add(store.RemovalRequestTTL), viaKind(p.Session.Kind)
	switch err := s.Store.CreateRemovalRequest(r.Context(), hash, req); {
	case errors.Is(err, store.ErrTooManyRemovalRequests):
		writeCode(w, "conflict", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		OrgID:  idPtr(orgID),
		Action: audit.ActionRemovalRequestCreate,
		Detail: map[string]any{"request": auditRequestRef(hash), "hosts": names, "via": viaKind(p.Session.Kind)},
	})
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": req.ExpiresAt.UTC(),
		"items":      removalItemViews(req.Items),
	})
}

// removalItems checks the hosts against the org and the rules and builds
// the items. One host that cannot be removed refuses the whole request, by
// name. ok is false when it has answered.
func (s *Server) removalItems(w http.ResponseWriter, r *http.Request, orgID uuid.UUID, ids []uuid.UUID) ([]store.RemovalItem, bool) {
	databases, err := s.Store.HostsWithDatabases(r.Context(), ids)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	items := make([]store.RemovalItem, 0, len(ids))
	for _, id := range ids {
		h, err := s.Store.GetHost(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && h.OrgID != orgID) {
			writeCode(w, "not_found", "no host "+id.String()+" in this organization")
			return nil, false
		}
		if err != nil {
			s.fail(w, err)
			return nil, false
		}
		item := store.RemovalItem{Kind: store.RemovalHost, ID: h.ID, Name: h.Name, State: store.RemovalProposed}
		if h.ArchivedAt != nil {
			item.State = store.RemovalAlready
		} else if block := s.removalBlocked(h, databases[h.ID]); block.code != "" {
			writeCode(w, "conflict", h.Name+" "+block.text)
			return nil, false
		}
		items = append(items, item)
	}
	return items, true
}

// ownRemoval is the caller's own removal request.
type ownRemoval struct {
	p    principal
	hash []byte
	req  store.RemovalRequest
}

// loadOwnRemoval reads the caller's own request ({request_id} route), while
// the caller is still owner or admin of its org. consoleOnly routes also
// take a handle. An unknown or malformed id, another user's request, or a
// creator who lost the role all get not_found.
func (s *Server) loadOwnRemoval(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownRemoval, bool) {
	var out ownRemoval
	p, ok := s.require(w, r)
	if !ok || (consoleOnly && !requireConsole(w, p)) {
		return out, false
	}
	hash, ok := requestHash(r.PathValue("request_id"), consoleOnly)
	if !ok {
		writeCode(w, "not_found", "not found")
		return out, false
	}
	req, err := s.Store.GetRemovalRequest(r.Context(), hash)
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
	return ownRemoval{p: p, hash: hash, req: req}, true
}

// handleRemovalRequestGet is GET /v1/removal-requests/{request_id}: the
// stored request, console or delegated. It contacts no host.
func (s *Server) handleRemovalRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnRemoval(w, r, false)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, s.viewRemovalRequest(own.req))
}

// removalProject is a project with access to the host.
type removalProject struct {
	Name  string `json:"name"`
	Level string `json:"level"`
}

// removalNow is what is true of a host right now. Services are the catalog
// entries it last reported as deployed, at most maxRemovalServices of
// ServicesTotal. ReasonCode and Reason say why it cannot be removed here.
type removalNow struct {
	Status        string           `json:"status"`
	LastSeenAt    *time.Time       `json:"last_seen_at"`
	EnrolledAt    *time.Time       `json:"enrolled_at"`
	AgentVersion  string           `json:"agent_version"`
	AlwaysOn      bool             `json:"always_on"`
	Projects      []removalProject `json:"projects"`
	Services      []string         `json:"services"`
	ServicesTotal int              `json:"services_total"`
	CanRun        bool             `json:"can_run"`
	ReasonCode    *string          `json:"reason_code"`
	Reason        *string          `json:"reason"`
}

// handleRemovalRequestPage is GET /v1/removal-requests/{request_id}/page:
// the request with each host as it is right now. Console only.
func (s *Server) handleRemovalRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnRemoval(w, r, true)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	org, err := s.Store.GetOrg(ctx, req.OrgID)
	if err != nil {
		s.fail(w, err)
		return
	}
	ids := make([]uuid.UUID, len(req.Items))
	for i, it := range req.Items {
		ids[i] = it.ID
	}
	databases, err := s.Store.HostsWithDatabases(ctx, ids)
	if err != nil {
		s.fail(w, err)
		return
	}
	view := s.viewRemovalRequest(req)
	for i, it := range req.Items {
		now, err := s.removalNow(ctx, req.OrgID, it, databases[it.ID])
		if err != nil {
			s.fail(w, err)
			return
		}
		view.Items[i].Now = &now
	}
	writeOK(w, http.StatusOK, struct {
		removalRequestView
		OrgName string `json:"org_name"`
		requestVia
	}{view, org.Name, viaOf(req.RequestMeta)})
}

func (s *Server) removalNow(ctx context.Context, orgID uuid.UUID, it store.RemovalItem, hasDatabase bool) (removalNow, error) {
	now := removalNow{Projects: []removalProject{}, Services: []string{}}
	block := func(b removalBlock) {
		now.CanRun = b.code == ""
		now.ReasonCode, now.Reason = nilIfEmpty(b.code), nilIfEmpty(b.text)
	}
	h, err := s.Store.GetHost(ctx, it.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && h.OrgID != orgID) {
		block(removalBlock{removalGone, "is no longer in this organization"})
		return now, nil
	}
	if err != nil {
		return now, err
	}
	enrolled := h.EnrolledAt.UTC()
	now.Status, now.LastSeenAt, now.EnrolledAt = s.hostStatus(h), h.LastSeenAt, &enrolled
	now.AgentVersion, now.AlwaysOn = h.AgentVersion, h.AlwaysOn
	access, err := s.Store.ListHostAccess(ctx, h.ID)
	if err != nil {
		return now, err
	}
	for _, a := range access {
		now.Projects = append(now.Projects, removalProject{Name: a.ProjectName, Level: a.Level})
	}
	services, err := s.Store.ListServices(ctx, h.ID, nil, s.now())
	if err != nil {
		return now, err
	}
	type entry struct {
		project uuid.UUID
		name    string
	}
	seen := map[entry]bool{}
	for _, svc := range services {
		// Revoking a host marks its services gone, so for a revoked host the
		// last report is what went with the revoke.
		last := svc.GoneAt == nil || (h.RevokedAt != nil && svc.GoneAt.Equal(*h.RevokedAt))
		if !last || svc.CatalogEntry == nil || svc.ProjectID == nil || seen[entry{*svc.ProjectID, *svc.CatalogEntry}] {
			continue
		}
		seen[entry{*svc.ProjectID, *svc.CatalogEntry}] = true
		now.ServicesTotal++
		if len(now.Services) < maxRemovalServices {
			now.Services = append(now.Services, *svc.CatalogEntry)
		}
	}
	if h.ArchivedAt != nil {
		block(removalBlock{removalRemoved, "is already removed"})
	} else {
		block(s.removalBlocked(h, hasDatabase))
	}
	return now, nil
}

// handleRemovalRequestApprove is POST /v1/removal-requests/{request_id}/approve
// {"items":[host ids]}: remove the ticked hosts, one by one, as the caller.
// It ends the request, also when some hosts were refused. Console only.
func (s *Server) handleRemovalRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnRemoval(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	var body struct {
		Items []string `json:"items"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	ticked := map[uuid.UUID]bool{}
	for _, raw := range body.Items {
		id, err := uuid.Parse(raw)
		if err != nil || !slices.ContainsFunc(own.req.Items, func(it store.RemovalItem) bool { return it.ID == id }) {
			writeCode(w, "bad_request", msgRemovalTicked)
			return
		}
		ticked[id] = true
	}
	if len(ticked) == 0 {
		writeCode(w, "bad_request", msgRemovalTicked)
		return
	}
	for _, it := range own.req.Items {
		if !ticked[it.ID] || it.State != store.RemovalProposed {
			continue
		}
		if err := s.guardHost(r.Context(), own.p, it.ID); err != nil {
			s.denyRow(w, r, own.p, idPtr(own.req.OrgID), nil, idPtr(it.ID), nil, audit.ActionRemovalRequestApprove, nil, err)
			return
		}
	}
	if !s.removalRuns.begin(own.hash) {
		writeCode(w, "conflict", msgRemovalRunning)
		return
	}
	defer s.removalRuns.end(own.hash)
	// Read again under the run guard: an approval that just finished may
	// have ended it.
	req, err := s.Store.GetRemovalRequest(r.Context(), own.hash)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if !s.requestOpen(w, req.RequestMeta) {
		return
	}
	ref := auditRequestRef(own.hash)
	ctx := context.WithoutCancel(r.Context())
	results := make([]map[string]string, 0, len(req.Items))
	for i := range req.Items {
		it := &req.Items[i]
		if it.State == store.RemovalProposed {
			if ticked[it.ID] {
				s.removeRequested(audit.WithRemovalRequest(ctx, ref), own.p, req.OrgID, it)
			} else {
				it.State = store.RemovalSkipped
			}
		}
		result := map[string]string{"host": it.Name, "host_id": it.ID.String(), "state": it.State}
		if it.ErrorCode != "" {
			result["error_code"] = it.ErrorCode
		}
		results = append(results, result)
	}
	// The hosts are gone whatever happens next, so the approval is audited
	// before its result is stored.
	s.auditOK(ctx, own.p, store.AuditRow{
		OrgID:  idPtr(req.OrgID),
		Action: audit.ActionRemovalRequestApprove,
		Detail: map[string]any{"request": ref, "hosts": results},
	})
	at := s.now()
	if err := s.Store.ApproveRemovalRequest(ctx, own.hash, own.p.User.ID, req.Items, at); err != nil {
		s.writeErr(w, err, false)
		return
	}
	req.State, req.DoneAt = store.RequestApproved, &at
	writeOK(w, http.StatusOK, s.viewRemovalRequest(req))
}

// removeRequested removes one ticked host as p and records the result on
// it. Nothing is trusted because it was stored: the org, the rules and the
// caller's right are checked again.
func (s *Server) removeRequested(ctx context.Context, p principal, orgID uuid.UUID, it *store.RemovalItem) {
	refuse := func(code, msg string) { it.State, it.ErrorCode, it.Message = store.RemovalRefused, code, msg }
	failed := func(err error) {
		s.logErr(err)
		refuse("error", "internal error")
	}
	h, err := s.Store.GetHost(ctx, it.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && h.OrgID != orgID) {
		refuse(removalGone, "the host is no longer in this organization")
		return
	}
	if err != nil {
		failed(err)
		return
	}
	if h.ArchivedAt != nil {
		it.State = store.RemovalAlready
		return
	}
	rel, err := authz.HostRelation(ctx, p.User.ID, h.ID)
	if err == nil {
		err = authz.AuthorizeHost(rel, authz.CapHostAdmin, nil)
	}
	if denied := (*authz.Denied)(nil); errors.As(err, &denied) {
		refuse("forbidden", "you may not remove this host")
		return
	}
	if err != nil {
		failed(err)
		return
	}
	// The database rule is the store's, under the host's row lock.
	if block := s.removalBlocked(h, false); block.code != "" {
		refuse(block.code, h.Name+" "+block.text)
		return
	}
	revoked, archived, err := s.Store.RemoveHost(ctx, h.ID, s.now())
	if errors.Is(err, store.ErrHostHasDatabase) {
		refuse(removalDatabase, h.Name+" "+removalDatabaseBlock.text)
		return
	}
	if err != nil {
		failed(err)
		return
	}
	if revoked {
		if s.Hub != nil {
			s.Hub.CloseHost(h.ID)
		}
		s.auditOK(ctx, p, hostAuditRow(h, nil, audit.ActionHostRevoke))
	}
	if !archived {
		it.State = store.RemovalAlready
		return
	}
	s.auditOK(ctx, p, hostAuditRow(h, nil, audit.ActionHostArchive))
	it.State = store.RemovalDone
}

// handleRemovalRequestDecline is POST /v1/removal-requests/{request_id}/decline.
// Console only.
func (s *Server) handleRemovalRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnRemoval(w, r, true)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	// Not while an approval of this request runs: its hosts would still go,
	// and the request would read declined.
	if !s.removalRuns.begin(own.hash) {
		writeCode(w, "conflict", msgRemovalRunning)
		return
	}
	defer s.removalRuns.end(own.hash)
	err := s.Store.DeclineRemovalRequest(r.Context(), own.hash, own.p.User.ID, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, store.AuditRow{
		OrgID:  idPtr(own.req.OrgID),
		Action: audit.ActionRemovalRequestDecline,
		Detail: map[string]any{"request": auditRequestRef(own.hash)},
	})
	writeOK(w, http.StatusOK, nil)
}
