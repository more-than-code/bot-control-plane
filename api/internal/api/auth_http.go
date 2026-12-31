package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

// handleGoogleGone answers the two routes that returned a session token.
func (s *Server) handleGoogleGone(w http.ResponseWriter, _ *http.Request) {
	writeCode(w, "gone", "sign in on the console instead")
}

func (s *Server) handleSignOut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if err := s.Auth.SignOut(r.Context(), p.Session.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.forgetSessionChecks(p.Session.ID)
	s.endTerminalsOf(r.Context(), p.Session.ID)
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	idents, err := s.Store.ListIdentities(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	projects, err := s.visibleProjects(r.Context(), p.User.ID, nil)
	if err != nil {
		s.fail(w, err)
		return
	}
	orgs, err := s.Store.ListUserOrgs(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	view := make([]map[string]string, 0, len(idents))
	for _, idn := range idents {
		if idn.Provider == kit.EmailProvider {
			continue // a second email is on Sign-in methods only (api-v1 v1.112)
		}
		view = append(view, map[string]string{"provider": idn.Provider, "email": idn.Email, "label": idn.Label})
	}
	emailsOn, err := s.Store.ProblemEmailsOn(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	language, err := s.Store.UserLanguage(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	isOwner, err := s.serverOwner().Is(r.Context(), p.User.ID.String())
	if err != nil {
		s.fail(w, err)
		return
	}
	// Each project carries its org's name, also when the caller is not in
	// that org (api-v1 v1.37 item 4).
	type meProject struct {
		store.Project
		OrgName string `json:"org_name"`
	}
	projectView := make([]meProject, 0, len(projects))
	for _, pr := range projects {
		projectView = append(projectView, meProject{Project: pr, OrgName: pr.OrgName})
	}
	me := map[string]any{
		"user":       p.User,
		"identities": view,
		"projects":   projectView,
		"orgs":       nonNilSlice(orgs),
		// What the person's own account is called (api-v1 v1.131), null without one.
		"account": account.NameOf(p.User, idents, orgs),
		// The enrol server URL, as install_command uses it (api-v1 v1.71).
		"agent_server_url": s.AgentWSURL,
		// The address MCP clients connect to, "" when not set (api-v1 v1.108).
		"mcp_url": s.MCPURL,
		// The switch for emails about host problems (api-v1 v1.95).
		"problem_emails": problemEmailsView{Available: s.problemEmailsAvailable(), On: emailsOn},
		// The language of the emails to this person (api-v1 v1.106).
		"language": languageView(language),
	}
	if isOwner {
		// Only for the account that owns this server (api-v1 v1.98).
		me["owner"] = true
	}
	if s.Feedback.available(r.Context()) {
		// Help and feedback takes reports (api-v1 v1.115).
		reports := map[string]bool{"available": true}
		if s.ReportCopies.on() {
			// A small copy of each picture is kept for My reports (api-v1 v1.136).
			reports["pictures"] = true
		}
		me["reports"] = reports
	}
	if !p.agent() && s.assistantFor(r.Context(), p) {
		// The assistant button opens the support agent (api-v1 v1.116).
		assistant := map[string]bool{"available": true}
		if s.mayPrepare(r.Context(), p) {
			// It may prepare changes for this person (api-v1 v1.124).
			assistant["actions"] = true
		}
		me["assistant"] = assistant
	}
	writeOK(w, http.StatusOK, me)
}

// clientIP is the caller's address: the TCP peer, or behind TrustedProxy the
// nearest X-Forwarded-For hop that is not the proxy (the kit's clientip).
func (s *Server) clientIP(r *http.Request) string {
	return config.CallerAddr(r, s.TrustedProxy)
}

func (s *Server) handleDeviceCode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClientName string `json:"client_name"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.ClientName)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		writeCode(w, "bad_request", "invalid client_name")
		return
	}
	if err := s.Auth.AllowDeviceIP(s.clientIP(r)); err != nil {
		write(w, http.StatusTooManyRequests, "slow_down", "", nil)
		return
	}
	out, err := s.Auth.StartDevice(r.Context(), name)
	if err != nil {
		s.logErr(err)
		writeCode(w, "error", "internal error")
		return
	}
	writeOK(w, http.StatusOK, map[string]any{
		"device_code":               out.DeviceCode,
		"user_code":                 out.UserCode,
		"verification_uri":          out.VerificationURI,
		"verification_uri_complete": out.VerificationURIComplete,
		"expires_in":                out.ExpiresIn,
		"interval":                  out.Interval,
	})
}

func (s *Server) handleDeviceToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DeviceCode string `json:"device_code"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.DeviceCode == "" {
		writeCode(w, "bad_request", "device_code is required")
		return
	}
	if err := s.Auth.AllowDeviceTokenIP(s.clientIP(r)); err != nil {
		write(w, http.StatusTooManyRequests, "slow_down", "", nil)
		return
	}
	out, err := s.Auth.PollDevice(r.Context(), body.DeviceCode)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrPending):
			writeCode(w, "authorization_pending", "")
		case errors.Is(err, auth.ErrSlowDown):
			writeCode(w, "slow_down", "")
		case errors.Is(err, auth.ErrExpiredToken):
			writeCode(w, "expired_token", "")
		case errors.Is(err, auth.ErrAccessDenied):
			writeCode(w, "access_denied", "")
		default:
			s.logErr(err)
			writeCode(w, "error", "internal error")
		}
		return
	}
	sess, user, err := s.Auth.Authenticate(r.Context(), out.Token)
	if err != nil {
		s.logErr(err)
		writeCode(w, "error", "internal error")
		return
	}
	s.Audit.Record(r.Context(), store.AuditRow{
		ActorUserID: idPtr(user.ID),
		Via:         audit.ViaMCP,
		Action:      audit.ActionSignIn,
		Decision:    audit.DecisionAllowed,
	})
	_ = sess
	writeOK(w, http.StatusOK, map[string]any{
		"token":      out.Token,
		"expires_at": out.ExpiresAt.UTC(),
	})
}

func (s *Server) handleDeviceGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.consoleUser(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	st, err := s.Auth.DeviceStatus(r.Context(), r.PathValue("user_code"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{
		"user_code":   st.UserCode,
		"client_name": st.ClientName,
		"expires_at":  st.ExpiresAt.UTC(),
		"status":      st.Status,
	})
}

func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.consoleUser(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, audit.ActionDeviceApprove, err)
		return
	}
	s.finishDevice(w, r, p, true)
}

func (s *Server) handleDeviceDeny(w http.ResponseWriter, r *http.Request) {
	p, ok := s.consoleUser(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, audit.ActionDeviceDeny, err)
		return
	}
	s.finishDevice(w, r, p, false)
}

func (s *Server) finishDevice(w http.ResponseWriter, r *http.Request, p principal, approve bool) {
	code := r.PathValue("user_code")
	var err error
	action := audit.ActionDeviceDeny
	if approve {
		action = audit.ActionDeviceApprove
		err = s.Auth.ApproveDevice(r.Context(), code, p.User.ID)
	} else {
		err = s.Auth.DenyDevice(r.Context(), code, p.User.ID)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{Action: action})
	writeOK(w, http.StatusOK, nil)
}
