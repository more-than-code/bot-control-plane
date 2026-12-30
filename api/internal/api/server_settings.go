package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/passkey"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/product-kit/server/settings"
)

// The Server settings page (api-v1 v1.102, docs/spec-server-settings-page.md):
// what this server read at its start, for the account that owns it, behind one
// passkey check per read. The 5-minute check of v1.81 plays no part here.

type settingsFeature struct {
	ID string `json:"id"`
	On bool   `json:"on"`
}

// settingsFeatures says what this process runs, not what the settings suggest.
func (s *Server) settingsFeatures() []settingsFeature {
	return []settingsFeature{
		{"google_sign_in", s.Auth.ProviderOn("google")},
		{"email_sign_in", s.emailSignInOn()},
		{"github_sign_in", s.Auth.ProviderOn("github")},
		{"mail", s.Mail != nil},
		{"connect_github", s.GitHub != nil},
		{"stored_secrets", s.Secrets != nil},
		{"report_pictures", s.ReportCopies.on()},
	}
}

// settingsPasskeys is the passkey service and the owner's passkeys. It writes
// the refusal itself; the caller has checked the owner.
func (s *Server) settingsPasskeys(w http.ResponseWriter, r *http.Request, p principal) (*passkey.Service, passkey.User, bool) {
	svc := s.passkeys()
	if svc == nil {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return nil, passkey.User{}, false
	}
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return nil, passkey.User{}, false
	}
	return svc, passkeyUser(p.User, keys), true
}

// handleServerSettingsChallenge is POST /v1/server-settings/challenge: the
// passkey prompt for one read, save or clear (api-v1 v1.118).
func (s *Server) handleServerSettingsChallenge(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	var body struct {
		Purpose string `json:"purpose"`
		Group   string `json:"group"`
		// Section, in place of Group, is one with limits, and Changes what a
		// save would change (api-v1 v1.142).
		Section string            `json:"section"`
		Changes []settings.Change `json:"changes"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if body.Section != "" && body.Group == "" && body.Purpose == settingsPurposeSave {
		s.limitsChallenge(w, r, p, body.Section, body.Changes)
		return
	}
	if body.Purpose == settingsPurposeRecoveryKey && body.Section == "" && body.Group == "" && len(body.Changes) == 0 {
		s.recoveryKeyChallenge(w, r, p)
		return
	}
	purpose, group, ok := settingsPurpose(body.Purpose, body.Group)
	if !ok || body.Section != "" || len(body.Changes) > 0 {
		writeCode(w, "validation", "unknown purpose or group")
		return
	}
	if group.ID != "" {
		// Said before the prompt, so that nobody confirms for nothing.
		if code, msg := s.settingsRefusal(body.Purpose, group); code != "" {
			writeCode(w, code, msg)
			return
		}
	}
	payload, ok := s.settingsPrompt(w, r, p, purpose)
	if !ok {
		return
	}
	if group.ID == config.SavedSupportAgent {
		// What the form says before a save (api-v1 v1.120): whether an email
		// follows, and whether only the owner has the agent then.
		payload["mail"], payload["trial"] = s.Mail != nil, s.assistantTrial()
	}
	if group.ID == config.SavedReportPictures {
		// The account and the bucket saved now, so that the form can say whether
		// a link names another account (api-v1 v1.149). They are no secret.
		now, err := s.Store.ServerSettings(r.Context())
		if err != nil {
			s.fail(w, err)
			return
		}
		if values, reason, _ := openSaved(r.Context(), now, s.Secrets, group); reason == "" {
			payload["account"], payload["bucket"] = values[config.FilesAccountName], values[config.FilesBucketName]
		}
	}
	writeOK(w, http.StatusOK, payload)
}

// settingsPrompt is the answer with the passkey prompt for purpose. It writes the
// refusal itself.
func (s *Server) settingsPrompt(w http.ResponseWriter, r *http.Request, p principal, purpose string) (map[string]any, bool) {
	if !s.passkeyBeginAllowed(w, r, p) {
		return nil, false
	}
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return nil, false
	}
	if len(user.Passkeys) == 0 {
		writeCode(w, "conflict", msgPasskeyFirst)
		return nil, false
	}
	opts, err := svc.BeginSettings(p.Session.ID, user, purpose)
	if err != nil {
		s.passkeyBeginErr(w, err)
		return nil, false
	}
	return map[string]any{"options": opts}, true
}

// assistantTrial says whether only the server's owner has the support agent,
// now or once it has a key: BOT_ASSISTANT_TRIAL as this process read it.
func (s *Server) assistantTrial() bool {
	for _, v := range s.Settings {
		if v.Name == "BOT_ASSISTANT_TRIAL" {
			return v.Value != "off" && v.Default != "off"
		}
	}
	return false
}

// handleServerSettingsRead is POST /v1/server-settings/read.
func (s *Server) handleServerSettingsRead(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	if !s.requireServerOwner(w, r, p) {
		return
	}
	raw, ok := credentialBody(w, r)
	if !ok {
		return
	}
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return
	}
	used, err := svc.FinishSettings(p.Session.ID, user, settingsPurposeRead, raw)
	if err != nil {
		s.refusePasskeyCheck(w, r, p, err)
		return
	}
	s.touchPasskey(r.Context(), used)
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionServerSettingsRead})
	s.writeSettings(w, r)
}
