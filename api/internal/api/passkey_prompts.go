package api

import (
	"encoding/hex"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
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
	purposeSQLKeep      = "sql change:"
	purposePasskeyAdd   = "passkey add"
	purposePasskeyDrop  = "passkey remove:"
	purposeMethodAdd    = "sign-in method add:"
	purposeMethodRemove = "sign-in method remove:"
	purposeHostCommand  = "host command send:"
)

func purposeProtection(projectID uuid.UUID, on bool) string {
	if on {
		return purposeProtect + projectID.String()
	}
	return purposeUnprotect + projectID.String()
}

// purposeSQLChange is for running statements on one database and keeping them.
func purposeSQLChange(projectID uuid.UUID, database string) string {
	return purposeSQLKeep + projectID.String() + "/" + database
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
// the caller's own account, or of a change to a database (sql_change, with
// "<project id>/<database>" as its target), or of sending a command's output
// to the agent (send_host_command, "<command id>/<output hash>"). The route that carries out the step takes the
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
	if slices.Contains(ownerPurposes, purpose) && !s.requireServerOwner(w, r, p) {
		return
	}
	s.startPrompt(w, r, p, purpose, nil)
}

// ownerPurposes are the steps that only the server's owner has.
var ownerPurposes = []string{purposeFeedbackConnect, purposeFeedbackDisconnect, purposeVisitorKeyMake, purposeVisitorKeyRemove, purposeVisitorChatsDelete}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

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
	case "sql_change":
		project, database, _ := strings.Cut(target, "/")
		id, err := uuid.Parse(project)
		return purposeSQLChange(id, database), err == nil && store.ValidDatabaseName(database)
	case "send_host_command":
		// One command and the SHA-256 of the result that the page showed.
		command, hash, _ := strings.Cut(target, "/")
		id, err := uuid.Parse(command)
		return purposeOwnCommandSend(id, hash), err == nil && sha256Hex.MatchString(hash)
	case "connect_feedback":
		return purposeFeedbackConnect, target == ""
	case "disconnect_feedback":
		return purposeFeedbackDisconnect, target == ""
	case "make_visitor_key":
		return purposeVisitorKeyMake, target == ""
	case "remove_visitor_key":
		return purposeVisitorKeyRemove, target == ""
	case "delete_visitor_chats":
		return purposeVisitorChatsDelete, target == ""
	}
	return "", false
}
