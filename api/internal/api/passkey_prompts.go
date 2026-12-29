package api

import (
	"encoding/hex"
	"net/http"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
)

// Prompts for one step (api-v1 v1.103, docs/spec-protected-projects.md D13
// and D14). The five-minute check of a session does not count for these: a
// stolen cookie used inside it could make itself permanent. A prompt is bound
// to the session, the action and its target, and is used once.

// Purposes of a prompt: the action and its target.
const (
	purposeProtect      = "protection on:"
	purposeUnprotect    = "protection off:"
	purposeUnlock       = "unlock:"
	purposeSQL          = "sql access:"
	purposePasskeyAdd   = "passkey add"
	purposePasskeyDrop  = "passkey remove:"
	purposeMethodAdd    = "sign-in method add:"
	purposeMethodRemove = "sign-in method remove:"
)

func purposeProtection(projectID uuid.UUID, on bool) string {
	if on {
		return purposeProtect + projectID.String()
	}
	return purposeUnprotect + projectID.String()
}

func purposeUnlockRequest(hash []byte) string { return purposeUnlock + hex.EncodeToString(hash) }

// startPrompt answers the options of a prompt for purpose, with extra beside
// them.
func (s *Server) startPrompt(w http.ResponseWriter, r *http.Request, p principal, purpose string, extra map[string]any) {
	if !s.passkeyBeginAllowed(w, r, p) {
		return
	}
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return
	}
	if len(user.Passkeys) == 0 {
		writeCode(w, "conflict", msgPasskeyFirst)
		return
	}
	opts, err := svc.BeginPrompt(p.Session.ID, user, purpose)
	if err != nil {
		s.passkeyBeginErr(w, err)
		return
	}
	out := map[string]any{"options": opts}
	for k, v := range extra {
		out[k] = v
	}
	writeOK(w, http.StatusOK, out)
}

const msgPasskeyFirst = "add a passkey first"

// finishPrompt verifies the answer to the prompt for purpose. An absent
// answer is step_up_required with stepUp. It writes the refusal itself.
func (s *Server) finishPrompt(w http.ResponseWriter, r *http.Request, p principal, purpose string, credential []byte, stepUp string) bool {
	svc, user, ok := s.settingsPasskeys(w, r, p)
	if !ok {
		return false
	}
	if len(credential) == 0 || string(credential) == "null" {
		writeCode(w, "step_up_required", stepUp)
		return false
	}
	used, err := svc.FinishPrompt(p.Session.ID, user, purpose, credential)
	if err != nil {
		s.refusePasskeyCheck(w, r, p, err)
		return false
	}
	s.touchPasskey(r.Context(), used)
	return true
}

// handlePasskeyPrompt is POST /v1/me/passkey-prompt: the prompt of a step on
// the caller's own account. The route that carries out the step takes the
// answer as "credential".
func (s *Server) handlePasskeyPrompt(w http.ResponseWriter, r *http.Request) {
	p, _, ok := s.passkeyCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		Action string `json:"action"`
		Target string `json:"target"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	purpose, ok := accountPurpose(body.Action, body.Target)
	if !ok {
		writeCode(w, "bad_request", "unknown action or target")
		return
	}
	if (purpose == purposeFeedbackConnect || purpose == purposeFeedbackDisconnect) && !s.requireServerOwner(w, r, p) {
		return
	}
	s.startPrompt(w, r, p, purpose, nil)
}

// accountPurpose is the purpose of a step on the caller's own account.
func accountPurpose(action, target string) (string, bool) {
	switch action {
	case "add_passkey":
		return purposePasskeyAdd, target == ""
	case "remove_passkey":
		id, err := uuid.Parse(target)
		return purposePasskeyDrop + id.String(), err == nil
	case "add_sign_in_method":
		return purposeMethodAdd + target, knownProvider(target)
	case "remove_sign_in_method":
		return purposeMethodRemove + target, knownProvider(target)
	case "connect_feedback":
		return purposeFeedbackConnect, target == ""
	case "disconnect_feedback":
		return purposeFeedbackDisconnect, target == ""
	}
	return "", false
}
