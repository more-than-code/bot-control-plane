package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// Copy requests (api-v1 v1.90, spec docs/spec-secret-copy.md): an agent asks
// to copy named keys of one project's env set to another project's, and the
// person who asked approves on the console page /copy/<id> with a passkey
// check. The plain value exists only in resealCopy, inside the approval's
// transaction. No route here returns a value, and no audit row, log line or
// error holds one.

// maxCopyKeys is the most keys one request may name.
const maxCopyKeys = 16

const (
	msgCopySameProject = "choose another project to copy from"
	msgCopyKeys        = "keys must list 1 to 16 keys, each {\"from\", \"to\"}"
	msgCopyTicked      = "keys must name one or more target keys of this request, each once"
	msgCopyStepUp      = "confirm with your passkey to copy these values"
)

// copyPlace is a project's env set in the CopyRequest object.
type copyPlace struct {
	ProjectID uuid.UUID `json:"project_id"`
	Set       string    `json:"set"`
}

// copyRequestView is the CopyRequest object. It has no value and no reason.
type copyRequestView struct {
	RequestID string          `json:"request_id"`
	State     string          `json:"state"`
	From      copyPlace       `json:"from"`
	To        copyPlace       `json:"to"`
	Keys      []store.CopyKey `json:"keys"`
	CreatedAt time.Time       `json:"created_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	DoneAt    *time.Time      `json:"done_at"`
}

func viewCopyRequest(id string, req store.CopyRequest, at time.Time) copyRequestView {
	v := copyRequestView{
		RequestID: id,
		State:     req.StateAt(at),
		From:      copyPlace{ProjectID: req.FromProjectID, Set: req.FromSet},
		To:        copyPlace{ProjectID: req.ProjectID, Set: req.Set},
		Keys:      req.Keys,
		CreatedAt: req.CreatedAt.UTC(),
		ExpiresAt: req.ExpiresAt.UTC(),
	}
	if req.DoneAt != nil {
		t := req.DoneAt.UTC()
		v.DoneAt = &t
	}
	return v
}

// copyKeyPageView is one key of the page data: whether it can be copied now.
type copyKeyPageView struct {
	store.CopyKey
	IsSecret bool   `json:"is_secret"`
	CanCopy  bool   `json:"can_copy"`
	Why      string `json:"why,omitempty"`
}

type copyRequestBody struct {
	From struct {
		ProjectID string `json:"project_id"`
		Set       string `json:"set"`
	} `json:"from"`
	Keys []struct {
		From string  `json:"from"`
		To   *string `json:"to"`
	} `json:"keys"`
	Reason *string `json:"reason"`
}

// handleCopyRequestCreate is POST /v1/projects/{id}/env-sets/{set}/copy-requests.
// It decides in its handler: a delegated session may call it, since it only
// stores names. The caller's rights on both projects are checked before any
// set or key of the source is read.
func (s *Server) handleCopyRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if err := authz.Authorize(ctx, p.User.ID, id, authz.CapMembers); err != nil {
		s.writeAuth(w, err)
		return
	}
	name, ok := envSetName(w, r)
	if !ok {
		return
	}
	var body copyRequestBody
	if !decodeJSON(w, r, &body) {
		return
	}
	fromID, err := uuid.Parse(body.From.ProjectID)
	if err != nil {
		writeCode(w, "bad_request", "invalid from.project_id")
		return
	}
	// A private set name ("@<entry>") is refused here too.
	if !catalog.ValidName(body.From.Set) {
		writeCode(w, "bad_request", "invalid from.set")
		return
	}
	target, ok := s.copyMaterial(w, ctx, id, name)
	if !ok {
		return
	}
	if err := authz.Authorize(ctx, p.User.ID, fromID, authz.CapRead); err != nil {
		s.writeAuth(w, err)
		return
	}
	if fromID == id {
		writeCode(w, "bad_request", msgCopySameProject)
		return
	}
	req := store.CopyRequest{RequestMeta: store.RequestMeta{UserID: p.User.ID, ProjectID: id}, Set: name, FromProjectID: fromID, FromSet: body.From.Set}
	source, dest, ok := s.copyProjects(w, ctx, req)
	if !ok {
		return
	}
	if err := authz.Authorize(ctx, p.User.ID, fromID, authz.CapSecretReveal); err != nil {
		var denied *authz.Denied
		if errors.As(err, &denied) && denied.Code == "forbidden" {
			writeCode(w, "forbidden", fmt.Sprintf("you must be an owner or admin member of %s to copy its secrets", source.Name))
			return
		}
		s.writeAuth(w, err)
		return
	}
	sourceMat, ok := s.copyMaterial(w, ctx, fromID, req.FromSet)
	if !ok {
		return
	}
	if req.Keys, ok = copyKeys(w, body); !ok {
		return
	}
	if !copyKeysFree(w, store.CheckCopy(req.Keys, sourceMat, target)) {
		return
	}
	if body.Reason != nil {
		req.Reason = *body.Reason
	}
	if !reasonOK(req.Reason) {
		writeCode(w, "bad_request", msgReason)
		return
	}
	// A request that could never be approved is not handed out.
	if s.Secrets == nil {
		s.secretWriteErr(w, errSecretsKey)
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, "/copy/")
	if !ok {
		writeCode(w, "unavailable", "the console address is not configured, so a copy link cannot be made")
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("copy request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	req.CreatedAt = s.now()
	req.ExpiresAt = req.CreatedAt.Add(store.CopyRequestTTL)
	switch err := s.Store.CreateCopyRequest(ctx, hash, req); {
	case errors.Is(err, store.ErrTooManyCopyRequests):
		writeCode(w, "conflict", err.Error())
		return
	case errors.Is(err, store.ErrCopyOrgs):
		writeCode(w, "bad_request", err.Error())
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	names := make([]map[string]string, len(req.Keys))
	for i, k := range req.Keys {
		names[i] = map[string]string{"from": k.From, "to": k.To}
	}
	s.auditCopyBoth(ctx, p, req, audit.ActionEnvSetCopyRequested, map[string]any{
		"from":    map[string]any{"project": source.Slug, "set": req.FromSet},
		"to":      map[string]any{"project": dest.Slug, "set": req.Set},
		"keys":    names,
		"via":     viaKind(p.Session.Kind),
		"request": auditRequestRef(hash),
	})
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain,
		"url":        prefix + plain,
		"expires_at": req.ExpiresAt.UTC(),
	})
}

// copyKeys is the keys of a create body: 1 to 16, valid names, each target
// name once. A missing to is the source name.
func copyKeys(w http.ResponseWriter, body copyRequestBody) ([]store.CopyKey, bool) {
	if len(body.Keys) == 0 || len(body.Keys) > maxCopyKeys {
		writeCode(w, "bad_request", msgCopyKeys)
		return nil, false
	}
	seen := make(map[string]bool, len(body.Keys))
	out := make([]store.CopyKey, 0, len(body.Keys))
	for _, k := range body.Keys {
		to := k.From
		if k.To != nil {
			to = *k.To
		}
		if !envKeyOK(w, k.From) || !envKeyOK(w, to) {
			return nil, false
		}
		if seen[to] {
			writeCode(w, "bad_request", "duplicate key "+to)
			return nil, false
		}
		seen[to] = true
		out = append(out, store.CopyKey{From: k.From, To: to, State: store.CopyProposed})
	}
	return out, true
}

// copyKeysFree refuses a create whose keys cannot all be copied now: source
// keys without a value first, then target keys that have one.
func copyKeysFree(w http.ResponseWriter, checks []store.CopyCheck) bool {
	var gone []string
	for _, c := range checks {
		if c.Why == store.CopySourceMissing {
			gone = append(gone, c.From)
		}
	}
	if len(gone) > 0 {
		writeCode(w, "bad_request", "no value to copy in the source set for "+strings.Join(gone, ", "))
		return false
	}
	for _, c := range checks {
		if c.Why == store.CopyTargetHasValue {
			writeCode(w, "conflict", keyHasValueMsg(c.To))
			return false
		}
	}
	return true
}

// copyMaterial is one set's stored values, for the key checks. Nothing is
// opened. A missing set is not_found.
func (s *Server) copyMaterial(w http.ResponseWriter, ctx context.Context, projectID uuid.UUID, set string) ([]store.EnvMaterial, bool) {
	mats, err := s.Store.ListEnvMaterial(ctx, projectID, set)
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, "not_found", fmt.Sprintf("no env set %s", set))
		return nil, false
	}
	if err != nil {
		s.writeErr(w, err, false)
		return nil, false
	}
	return mats, true
}

// copyProjects reads both projects and refuses two organizations (D3).
func (s *Server) copyProjects(w http.ResponseWriter, ctx context.Context, req store.CopyRequest) (source, target store.Project, ok bool) {
	source, err := s.Store.GetProject(ctx, req.FromProjectID)
	if err == nil {
		target, err = s.Store.GetProject(ctx, req.ProjectID)
	}
	if err != nil {
		s.writeErr(w, err, false)
		return source, target, false
	}
	if source.OrgID != target.OrgID {
		writeCode(w, "bad_request", store.ErrCopyOrgs.Error())
		return source, target, false
	}
	return source, target, true
}

// loadOwnCopy is the caller's own request, while they still hold both
// rights: the reveal right on the source (CapSecretReveal) and CapMembers on
// the target. Anyone else, a deleted project on either side and a lost right
// all get not_found. lostRole, when set, runs before the answer to a lost
// right on a request that is still open.
func (s *Server) loadOwnCopy(w http.ResponseWriter, r *http.Request, consoleOnly bool, lostRole func(ownedRequest[store.CopyRequest])) (ownedRequest[store.CopyRequest], bool) {
	own, ok := loadOwnRequest(s, w, r, s.Store.GetCopyRequest, authz.CapSession, consoleOnly)
	if !ok {
		return own, false
	}
	err := authz.Authorize(r.Context(), own.p.User.ID, own.req.FromProjectID, authz.CapSecretReveal)
	if err == nil {
		err = authz.Authorize(r.Context(), own.p.User.ID, own.req.ProjectID, authz.CapMembers)
	}
	if err == nil {
		return own, true
	}
	var denied *authz.Denied
	if !errors.As(err, &denied) {
		s.fail(w, err)
		return own, false
	}
	if lostRole != nil && own.req.OpenErr(s.now()) == nil {
		lostRole(own)
	}
	writeCode(w, "not_found", "not found")
	return own, false
}

// handleCopyRequestGet is GET /v1/copy-requests/{request_id}: names and
// states, console or delegated.
func (s *Server) handleCopyRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCopy(w, r, false, nil)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, viewCopyRequest(own.id, own.req, s.now()))
}

// handleCopyRequestPage is GET /v1/copy-requests/{request_id}/page: the
// request with, per key, whether it can be copied now. Console only.
func (s *Server) handleCopyRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCopy(w, r, true, nil)
	if !ok {
		return
	}
	ctx, req := r.Context(), own.req
	source, target, ok := s.copyProjects(w, ctx, req)
	if !ok {
		return
	}
	org, err := s.Store.GetOrg(ctx, target.OrgID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	consumers, err := s.envSetConsumers(ctx, req.ProjectID)
	if err != nil {
		s.fail(w, err)
		return
	}
	checks, ok := s.checkCopyNow(w, ctx, req, req.Keys)
	if !ok {
		return
	}
	keys := make([]copyKeyPageView, len(checks))
	for i, c := range checks {
		keys[i] = copyKeyPageView{CopyKey: c.CopyKey, IsSecret: c.Secret, CanCopy: c.Why == "", Why: c.Why}
	}
	writeOK(w, http.StatusOK, struct {
		copyRequestView
		// Keys replaces the CopyRequest rows with the page's.
		Keys            []copyKeyPageView `json:"keys"`
		FromProjectName string            `json:"from_project_name"`
		ToProjectName   string            `json:"to_project_name"`
		OrgName         string            `json:"org_name"`
		Reason          string            `json:"reason"`
		UsedBy          []string          `json:"used_by"`
	}{viewCopyRequest(own.id, req, s.now()), keys, source.Name, target.Name, org.Name, req.Reason, nonNilStrings(consumers[req.Set])})
}

// checkCopyNow checks keys against both sets as they are now.
func (s *Server) checkCopyNow(w http.ResponseWriter, ctx context.Context, req store.CopyRequest, keys []store.CopyKey) ([]store.CopyCheck, bool) {
	source, ok := s.copyMaterial(w, ctx, req.FromProjectID, req.FromSet)
	if !ok {
		return nil, false
	}
	target, ok := s.copyMaterial(w, ctx, req.ProjectID, req.Set)
	if !ok {
		return nil, false
	}
	return store.CheckCopy(keys, source, target), true
}

// handleCopyRequestApprove is POST /v1/copy-requests/{request_id}/approve
// (rule 5): the rights and the live state again, then the passkey check,
// then the reveal limit, then one transaction. The route refuses delegated
// sessions.
func (s *Server) handleCopyRequestApprove(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithoutCancel(r.Context())
	refused := func(own ownedRequest[store.CopyRequest], reason, code string) {
		s.auditOK(ctx, own.p, store.AuditRow{
			ProjectID: idPtr(own.req.FromProjectID),
			Action:    audit.ActionEnvSetCopyRefused,
			Decision:  audit.DecisionDenied,
			ErrorCode: &code,
			Detail:    map[string]any{"set": own.req.FromSet, "reason": reason, "request": auditRequestRef(own.hash)},
		})
	}
	own, ok := s.loadOwnCopy(w, r, true, func(own ownedRequest[store.CopyRequest]) { refused(own, "role", "not_found") })
	if !ok {
		return
	}
	p, req := own.p, own.req
	if !s.requestOpen(w, req.RequestMeta) {
		return
	}
	var body struct {
		Keys []string `json:"keys"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	_, ticked, err := store.TickedCopies(req.Keys, body.Keys)
	if err != nil {
		writeCode(w, "bad_request", msgCopyTicked)
		return
	}
	source, target, ok := s.copyProjects(w, r.Context(), req)
	if !ok {
		return
	}
	checks, ok := s.checkCopyNow(w, r.Context(), req, ticked)
	if !ok {
		return
	}
	if err := store.BlockedCopies(checks); err != nil {
		writeCode(w, "conflict", err.Error())
		return
	}
	if s.Secrets == nil {
		s.secretWriteErr(w, errSecretsKey)
		return
	}
	svc := s.passkeys()
	if svc == nil {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return
	}
	until, passkeyID := svc.Checked(p.Session.ID, p.User.ID)
	if until.IsZero() {
		refused(own, "passkey", "step_up_required")
		writeCode(w, "step_up_required", msgCopyStepUp)
		return
	}
	if ok, wait := s.takeReveals(r.Context(), p.User.ID, len(ticked)); !ok {
		refused(own, "rate", "rate_limited")
		writeRetryLimited(w, wait)
		return
	}
	sealCtx, cancel := context.WithTimeout(r.Context(), sealLocked)
	defer cancel()
	done, err := s.Store.ApproveCopyRequest(r.Context(), own.hash, p.User.ID, s.now(), body.Keys, s.resealCopy(sealCtx, req))
	var blocked *store.CopyBlockedError
	var failed sealFailure
	switch {
	case errors.As(err, &blocked):
		writeCode(w, "conflict", blocked.Error())
		return
	case errors.As(err, &failed):
		s.secretWriteErr(w, failed.err)
		return
	case errors.Is(err, store.ErrCopyOrgs):
		writeCode(w, "bad_request", err.Error())
		return
	case err != nil:
		s.requestWriteErr(w, err, "")
		return
	}
	// The values are committed: a client disconnect must not drop the rows.
	ref := auditRequestRef(own.hash)
	for _, k := range ticked {
		s.auditOK(ctx, p, store.AuditRow{
			ProjectID: idPtr(req.FromProjectID),
			Action:    audit.ActionEnvSetKeyCopyOut,
			Detail: map[string]any{
				"set": req.FromSet, "key": k.From, "passkey": passkeyID.String(), "request": ref,
				"to": map[string]any{"project": target.Slug, "set": req.Set, "key": k.To},
			},
		})
		s.auditOK(ctx, p, store.AuditRow{
			ProjectID: idPtr(req.ProjectID),
			Action:    audit.ActionEnvSetKeyPut,
			Detail: map[string]any{
				"set": req.Set, "key": k.To, "via": "copy_request", "request": ref,
				"from": map[string]any{"project": source.Slug, "set": req.FromSet, "key": k.From},
			},
		})
	}
	writeOK(w, http.StatusOK, viewCopyRequest(own.id, done, s.now()))
}

// resealCopy opens one source value with the source's associated data and,
// for a secret copy, seals it again for the target with a fresh nonce. It is
// the only place the plain value exists.
func (s *Server) resealCopy(ctx context.Context, req store.CopyRequest) store.EnvCopySealer {
	return func(c store.CopyCheck) (store.EnvSecret, error) {
		plain, err := s.openEnv(ctx, req.FromProjectID, req.FromSet, c.Source)
		if err != nil {
			return store.EnvSecret{}, sealFailure{err}
		}
		if !c.Secret {
			return store.EnvSecret{Key: c.To, Plain: plain}, nil
		}
		sealed, err := s.sealValue(ctx, req.ProjectID, req.Set, c.To, plain)
		if err != nil {
			return store.EnvSecret{}, sealFailure{err}
		}
		return sealed, nil
	}
}

// handleCopyRequestDecline is POST /v1/copy-requests/{request_id}/decline.
// The route refuses delegated sessions.
func (s *Server) handleCopyRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnCopy(w, r, true, nil)
	if !ok {
		return
	}
	if !s.requestOpen(w, own.req.RequestMeta) {
		return
	}
	err := s.Store.DeclineCopyRequest(r.Context(), own.hash, own.p.User.ID, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditCopyBoth(r.Context(), own.p, own.req, audit.ActionEnvSetCopyDeclined, map[string]any{"request": auditRequestRef(own.hash)})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// auditCopyBoth writes one row in the source project and one in the target.
func (s *Server) auditCopyBoth(ctx context.Context, p principal, req store.CopyRequest, action string, detail map[string]any) {
	for _, id := range []uuid.UUID{req.FromProjectID, req.ProjectID} {
		s.auditOK(context.WithoutCancel(ctx), p, store.AuditRow{ProjectID: idPtr(id), Action: action, Detail: detail})
	}
}
