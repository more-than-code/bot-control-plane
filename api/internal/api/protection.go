package api

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// Turning a project's protection on and off, and the unlock an agent asks
// for (api-v1 v1.103, docs/spec-protected-projects.md). The guard itself is
// in protected.go.

const (
	unlockPage = "/unlock/"
	// newConnection is the age under which the page warns about a connection.
	newConnection = 24 * time.Hour

	msgProtectStepUp   = "confirm with your passkey to change a project's protection"
	msgUnlockStepUp    = "confirm with your passkey to unlock this project"
	msgUnlockReason    = "reason must be 1 to 200 characters of plain text"
	msgUnlockGrant     = "only an agent connected to your account can ask for an unlock"
	msgAlreadyOn       = "this project is already protected"
	msgAlreadyOff      = "this project is not protected"
	msgNotProtectedNow = "this project is no longer protected"
)

var unlockRequestRule = ratelimit.Rule{Kind: "unlock-request", Window: time.Hour, Limit: 20}

// protectionCaller is a console session that may change the project's
// protection: its owner or its organization's owner. It writes the refusal.
func (s *Server) protectionCaller(w http.ResponseWriter, r *http.Request) (principal, store.Project, bool) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return p, store.Project{}, false
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return p, store.Project{}, false
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapProjectWrite); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionProjectProtect, err)
		return p, store.Project{}, false
	}
	project, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return p, store.Project{}, false
	}
	return p, project, true
}

// protectionOpen refuses a switch to what the project already is.
func protectionOpen(w http.ResponseWriter, project store.Project, on *bool) bool {
	switch {
	case on == nil:
		writeCode(w, "bad_request", "protected is required")
	case *on && project.Protected:
		writeCode(w, "conflict", msgAlreadyOn)
	case !*on && !project.Protected:
		writeCode(w, "conflict", msgAlreadyOff)
	default:
		return true
	}
	return false
}

// handleProtectionChallenge is POST /v1/projects/{id}/protection/challenge
// {"protected"}: the prompt for this one switch and, for turning it on, what
// it will revoke (D15).
func (s *Server) handleProtectionChallenge(w http.ResponseWriter, r *http.Request) {
	p, project, ok := s.protectionCaller(w, r)
	if !ok {
		return
	}
	var body struct {
		Protected *bool `json:"protected"`
	}
	if !decodeJSON(w, r, &body) || !protectionOpen(w, project, body.Protected) {
		return
	}
	extra := map[string]any{}
	if *body.Protected {
		revokes, err := s.Store.CountProtectionRevokes(r.Context(), project.ID, s.now())
		if err != nil {
			s.fail(w, err)
			return
		}
		extra["revokes"] = revokes
	}
	s.startPrompt(w, r, p, purposeProtection(project.ID, *body.Protected), extra)
}

// handleProtectionPut is PUT /v1/projects/{id}/protection {"protected",
// "credential"}.
func (s *Server) handleProtectionPut(w http.ResponseWriter, r *http.Request) {
	p, project, ok := s.protectionCaller(w, r)
	if !ok {
		return
	}
	var body struct {
		Protected  *bool           `json:"protected"`
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeJSON(w, r, &body) || !protectionOpen(w, project, body.Protected) {
		return
	}
	on := *body.Protected
	if !s.finishPrompt(w, r, p, purposeProtection(project.ID, on), body.Credential, msgProtectStepUp) {
		return
	}
	change, err := s.Store.SetProjectProtected(r.Context(), project.ID, on, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	// The switch is stored: a client disconnect must not drop its row.
	ctx := context.WithoutCancel(r.Context())
	if change.Changed {
		s.protectionChanged(ctx, p, project, on, change)
	}
	project.Protected = on
	project, err = s.withCallerRole(r, project, p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var revoked *store.ProtectionRevokes
	if on {
		revoked = &change.Revoked
	}
	writeOK(w, http.StatusOK, struct {
		store.Project
		Revoked *store.ProtectionRevokes `json:"revoked,omitempty"`
	}{project, revoked})
}

// protectionChanged audits a switch made in the console and tells the owners.
func (s *Server) protectionChanged(ctx context.Context, p principal, project store.Project, on bool, change store.ProtectionChange) {
	row := store.AuditRow{OrgID: idPtr(project.OrgID), ProjectID: idPtr(project.ID), Action: audit.ActionProjectUnprotect, Detail: map[string]any{"project": project.Name}}
	kind := account.MailProtectionOff
	if on {
		row.Action, kind = audit.ActionProjectProtect, account.MailProtectionOn
		row.Detail["invites"], row.Detail["join_tokens"] = change.Revoked.Invites, change.Revoked.JoinTokens
	}
	s.auditOK(ctx, p, row)
	if change.Ended != nil {
		s.unlockEnded(ctx, p, *change.Ended, "protection")
	}
	s.mailOwners(ctx, project, account.ProtectionMail{Kind: kind, Person: p.User.Email})
}

// --- unlock requests --------------------------------------------------------

// unlockCode is the short code the tool prints and the page shows, so the
// person can tell that both speak of the same request. It says nothing about
// the id, which is the token in the link.
func unlockCode(hash []byte) string {
	sum := sha256.Sum256(append([]byte("deploybot unlock code\x00"), hash...))
	code := base32.StdEncoding.EncodeToString(sum[:5])
	return code[:4] + "-" + code[4:]
}

// canChangeProtected reports whether the user may change this project, which
// is protected.
func (s *Server) canChangeProtected(ctx context.Context, userID, projectID uuid.UUID) (bool, error) {
	projects, err := s.Store.ListChangeableProtected(ctx, userID)
	return slices.ContainsFunc(projects, func(p store.Project) bool { return p.ID == projectID }), err
}

// handleUnlockRequestCreate is POST /v1/projects/{id}/unlock-requests
// {"reason"}: an agent session asks for its own connection. It changes
// nothing until the person approves it.
func (s *Server) handleUnlockRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionUnlockRequest, err)
		return
	}
	if p.Session.Kind != store.KindDelegated || p.Session.GrantID == nil {
		writeCode(w, "forbidden", msgUnlockGrant)
		return
	}
	project, err := s.Store.GetProject(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !project.Protected {
		writeCode(w, "conflict", msgAlreadyOff)
		return
	}
	may, err := s.canChangeProtected(r.Context(), p.User.ID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if !may {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionUnlockRequest, &authz.Denied{Code: "forbidden"})
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, unlockPage)
	if !ok {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" || !reasonOK(reason) {
		writeCode(w, "bad_request", msgUnlockReason)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.unlockLimits, unlockRequestRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("unlock request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	expires := now.Add(store.UnlockRequestTTL)
	err = s.Store.CreateUnlockRequest(r.Context(), hash, store.UnlockRequest{
		RequestMeta: store.RequestMeta{UserID: p.User.ID, ProjectID: id, Reason: reason, CreatedAt: now, ExpiresAt: expires},
		GrantID:     *p.Session.GrantID,
	})
	switch {
	case errors.Is(err, store.ErrTooManyUnlockRequests):
		writeCode(w, "conflict", err.Error())
		return
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgAlreadyOff)
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		ProjectID: idPtr(id), Action: audit.ActionUnlockRequest,
		Detail: map[string]any{"unlock": auditRequestRef(hash), "project": project.Name},
	})
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain, "url": prefix + plain, "code": unlockCode(hash), "expires_at": expires.UTC(),
	})
}

type unlockRequestView struct {
	RequestID string    `json:"request_id"`
	ProjectID uuid.UUID `json:"project_id"`
	State     string    `json:"state"`
	Code      string    `json:"code"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Until is when an approved unlock ends, and EndedAt when it ended early.
	Until   *time.Time `json:"until"`
	EndedAt *time.Time `json:"ended_at"`
}

func (s *Server) viewUnlockRequest(id string, req store.UnlockRequest) unlockRequestView {
	return unlockRequestView{
		RequestID: id, ProjectID: req.ProjectID, State: req.StateAt(s.now()), Code: unlockCode(req.Hash), Reason: req.Reason,
		CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), Until: req.UnlockUntil, EndedAt: req.EndedAt,
	}
}

// loadOwnUnlock is the caller's own request, by the id in its link only.
func (s *Server) loadOwnUnlock(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownedRequest[store.UnlockRequest], bool) {
	if !requestIDPattern.MatchString(r.PathValue("request_id")) {
		if p, ok := s.require(w, r); ok && (!consoleOnly || requireConsole(w, p)) {
			writeCode(w, "not_found", "not found")
		}
		return ownedRequest[store.UnlockRequest]{}, false
	}
	return loadOwnRequest(s, w, r, s.Store.GetUnlockRequest, authz.CapRead, consoleOnly)
}

// openUnlockRequest is loadOwnUnlock for the answer to a request that is still
// open, by someone who may change the project. It writes the refusal.
func (s *Server) openUnlockRequest(w http.ResponseWriter, r *http.Request, action string) (ownedRequest[store.UnlockRequest], store.Project, bool) {
	own, ok := s.loadOwnUnlock(w, r, true)
	if !ok {
		return own, store.Project{}, false
	}
	if err := own.req.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return own, store.Project{}, false
	}
	project, err := s.Store.GetProject(r.Context(), own.req.ProjectID)
	if err != nil {
		s.fail(w, err)
		return own, project, false
	}
	if !project.Protected {
		writeCode(w, "conflict", msgNotProtectedNow)
		return own, project, false
	}
	may, err := s.canChangeProtected(r.Context(), own.p.User.ID, project.ID)
	if err != nil {
		s.fail(w, err)
		return own, project, false
	}
	if !may {
		s.deny(w, r, own.p, idPtr(project.ID), nil, nil, action, &authz.Denied{Code: "forbidden"})
		return own, project, false
	}
	return own, project, true
}

// handleUnlockRequestGet is GET /v1/unlock-requests/{request_id}, for the
// asking person's sessions, agents included.
func (s *Server) handleUnlockRequestGet(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnUnlock(w, r, false)
	if !ok {
		return
	}
	writeOK(w, http.StatusOK, s.viewUnlockRequest(own.id, own.req))
}

// handleUnlockRequestPage is GET /v1/unlock-requests/{request_id}/page. The
// connection's name and the reason are its own words.
func (s *Server) handleUnlockRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnUnlock(w, r, true)
	if !ok {
		return
	}
	project, err := s.Store.GetProject(r.Context(), own.req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	org, err := s.Store.GetOrg(r.Context(), project.OrgID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	may, err := s.canChangeProtected(r.Context(), own.p.User.ID, project.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	req := own.req
	writeOK(w, http.StatusOK, struct {
		unlockRequestView
		ProjectName string `json:"project_name"`
		OrgName     string `json:"org_name"`
		Protected   bool   `json:"protected"`
		CanApprove  bool   `json:"can_approve"`
		Minutes     int    `json:"minutes"`
		Client      struct {
			Name        string     `json:"name"`
			ConnectedAt time.Time  `json:"connected_at"`
			LastUsedAt  *time.Time `json:"last_used_at"`
			// New is a connection younger than a day.
			New bool `json:"new"`
		} `json:"client"`
	}{
		unlockRequestView: s.viewUnlockRequest(own.id, req),
		ProjectName:       project.Name, OrgName: org.Name, Protected: project.Protected, CanApprove: may && project.Protected,
		Minutes: int(store.UnlockFor / time.Minute),
		Client: struct {
			Name        string     `json:"name"`
			ConnectedAt time.Time  `json:"connected_at"`
			LastUsedAt  *time.Time `json:"last_used_at"`
			New         bool       `json:"new"`
		}{req.ClientName, req.ConnectedAt.UTC(), req.LastUsedAt, s.now().Sub(req.ConnectedAt) < newConnection},
	})
}

// handleUnlockRequestChallenge is POST /v1/unlock-requests/{request_id}/challenge.
func (s *Server) handleUnlockRequestChallenge(w http.ResponseWriter, r *http.Request) {
	own, _, ok := s.openUnlockRequest(w, r, audit.ActionUnlockApprove)
	if !ok {
		return
	}
	s.startPrompt(w, r, own.p, purposeUnlockRequest(own.hash), nil)
}

// handleUnlockRequestApprove is POST /v1/unlock-requests/{request_id}/approve
// {"credential"}: the connection may change the project from now for
// store.UnlockFor.
func (s *Server) handleUnlockRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, project, ok := s.openUnlockRequest(w, r, audit.ActionUnlockApprove)
	if !ok {
		return
	}
	var body struct {
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if !s.finishPrompt(w, r, own.p, purposeUnlockRequest(own.hash), body.Credential, msgUnlockStepUp) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	now := s.now()
	replaced, err := s.Store.OpenUnlock(ctx, project.ID, now)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	had := err == nil
	req, err := s.Store.ApproveUnlockRequest(ctx, own.hash, own.p.User.ID, now)
	if errors.Is(err, store.ErrConflict) {
		writeCode(w, "conflict", msgNotProtectedNow)
		return
	}
	if !s.requestWriteErr(w, err, "") {
		return
	}
	if had {
		s.unlockEnded(ctx, own.p, replaced, "replaced")
	}
	until := req.UnlockUntil.UTC()
	s.auditOK(ctx, own.p, store.AuditRow{
		OrgID: idPtr(project.OrgID), ProjectID: idPtr(project.ID), Action: audit.ActionUnlockApprove,
		Detail: map[string]any{"unlock": auditRequestRef(own.hash), "project": project.Name, "client": req.ClientName, "until": until.Format(time.RFC3339)},
	})
	s.mailOwners(ctx, project, account.ProtectionMail{Kind: account.MailUnlocked, Person: own.p.User.Email, At: until})
	writeOK(w, http.StatusOK, s.viewUnlockRequest(own.id, req))
}

// handleUnlockRequestDecline is POST /v1/unlock-requests/{request_id}/decline.
// It needs no passkey: it changes nothing.
func (s *Server) handleUnlockRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnUnlock(w, r, true)
	if !ok {
		return
	}
	if err := own.req.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineUnlockRequest(r.Context(), own.hash, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, store.AuditRow{
		ProjectID: idPtr(own.req.ProjectID), Action: audit.ActionUnlockDecline,
		Detail: map[string]any{"unlock": auditRequestRef(own.hash)},
	})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// handleUnlockEnd is DELETE /v1/projects/{id}/unlock, "Lock now": anyone who
// may change the project, in the console, without a passkey, because it only
// closes.
func (s *Server) handleUnlockEnd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok || !requireConsole(w, p) {
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapRead); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionUnlockEnd, err)
		return
	}
	may := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers) == nil
	if !may {
		var err error
		if may, err = s.canChangeProtected(r.Context(), p.User.ID, id); err != nil {
			s.fail(w, err)
			return
		}
	}
	if !may {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionUnlockEnd, &authz.Denied{Code: "forbidden"})
		return
	}
	ended, err := s.Store.EndUnlock(r.Context(), id, s.now())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if err == nil {
		s.unlockEnded(context.WithoutCancel(r.Context()), p, ended, "lock_now")
	}
	w.WriteHeader(http.StatusNoContent)
}

// unlockEnded audits an unlock that ended before its time. One that runs out
// has no row of its own: the row of its approval names the time.
func (s *Server) unlockEnded(ctx context.Context, p principal, ended store.UnlockRequest, reason string) {
	s.auditOK(ctx, p, store.AuditRow{
		ProjectID: idPtr(ended.ProjectID), Action: audit.ActionUnlockEnd,
		Detail: map[string]any{"unlock": auditRequestRef(ended.Hash), "reason": reason},
	})
}

// endUserUnlocks ends every open unlock the person approved. A failure is
// logged: the change that asked for it has already happened.
func (s *Server) endUserUnlocks(ctx context.Context, p principal, reason string) {
	ended, err := s.Store.EndUserUnlocks(ctx, p.User.ID, s.now())
	if err != nil {
		s.logger().Error("open unlocks not ended")
		return
	}
	for _, u := range ended {
		s.unlockEnded(ctx, p, u, reason)
	}
}

// endGrantUnlock ends the open unlock of a connection that is being removed.
func (s *Server) endGrantUnlock(ctx context.Context, p principal, grantID uuid.UUID) error {
	projects, err := s.Store.ListChangeableProtected(ctx, p.User.ID)
	if err != nil {
		return err
	}
	for _, project := range projects {
		open, err := s.Store.OpenUnlock(ctx, project.ID, s.now())
		if errors.Is(err, store.ErrNotFound) || (err == nil && open.GrantID != grantID) {
			continue
		}
		if err == nil {
			open, err = s.Store.EndUnlock(ctx, project.ID, s.now())
		}
		if err != nil {
			return err
		}
		s.unlockEnded(ctx, p, open, "connection_removed")
	}
	return nil
}

// projectUnlock is the open unlock on GET /v1/projects/{id}, or nil.
type projectUnlock struct {
	Until      time.Time `json:"until"`
	ClientName string    `json:"client_name"`
}

func (s *Server) projectUnlock(ctx context.Context, project store.Project) (*projectUnlock, error) {
	if !project.Protected {
		return nil, nil
	}
	open, err := s.Store.OpenUnlock(ctx, project.ID, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &projectUnlock{open.UnlockUntil.UTC(), open.ClientName}, nil
}

// --- who can change a project (D10) -----------------------------------------

type memberPasskeyView struct {
	store.Member
	// HasPasskey and CanChange are for the project's owners.
	HasPasskey bool `json:"has_passkey"`
	CanChange  bool `json:"can_change"`
}

type orgAdminView struct {
	UserID     uuid.UUID `json:"user_id"`
	Email      string    `json:"email"`
	Name       string    `json:"name"`
	OrgRole    string    `json:"org_role"`
	HasPasskey bool      `json:"has_passkey"`
}

// membersWithPasskeys adds to a page of members whether each has a passkey
// and can change the project, and the organization's owner and admins.
func (s *Server) membersWithPasskeys(ctx context.Context, projectID uuid.UUID, members []store.Member) ([]memberPasskeyView, []orgAdminView, error) {
	changers, err := s.Store.ListProjectChangers(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}
	byID := map[uuid.UUID]store.ProjectChanger{}
	admins := []orgAdminView{}
	for _, c := range changers {
		byID[c.UserID] = c
		if c.OrgRole != "" {
			admins = append(admins, orgAdminView{c.UserID, c.Email, c.Name, c.OrgRole, c.HasPasskey})
		}
	}
	views := make([]memberPasskeyView, 0, len(members))
	for _, m := range members {
		c, can := byID[m.UserID]
		if !can {
			keys, err := s.Store.ListPasskeys(ctx, m.UserID)
			if err != nil {
				return nil, nil, err
			}
			c.HasPasskey = len(keys) > 0
		}
		views = append(views, memberPasskeyView{m, c.HasPasskey, can})
	}
	return views, admins, nil
}

// UnprotectFromHost turns the project's protection off for `deploybot-server
// unprotect`, which runs on the server's own host with no one signed in. It
// audits the change as the system's, detail "via" "host", and sends the
// owners' emails before it returns.
func (s *Server) UnprotectFromHost(ctx context.Context, orgName, slug string) error {
	project, err := s.Store.FindProject(ctx, orgName, slug)
	if err != nil {
		return err
	}
	change, err := s.Store.SetProjectProtected(ctx, project.ID, false, s.now())
	if err != nil || !change.Changed {
		return err
	}
	record := func(action string, detail map[string]any) {
		detail["via"] = audit.ViaHost
		s.Audit.Record(ctx, store.AuditRow{
			Via: audit.ViaSystem, OrgID: idPtr(project.OrgID), ProjectID: idPtr(project.ID),
			Action: action, Decision: audit.DecisionAllowed, Detail: detail,
		})
	}
	record(audit.ActionProjectUnprotect, map[string]any{"project": project.Name})
	if change.Ended != nil {
		record(audit.ActionUnlockEnd, map[string]any{"unlock": auditRequestRef(change.Ended.Hash), "reason": "protection"})
	}
	s.mailOwners(ctx, project, account.ProtectionMail{Kind: account.MailProtectionOffHost})
	s.protectionMails.runs.Wait()
	return nil
}
