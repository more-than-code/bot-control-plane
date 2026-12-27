package api

// A second email with a password, as one more way to sign in to the caller's
// own account (api-v1 v1.112, docs/spec-second-sign-in-email.md). Console
// sessions only, and only while email sign-in is on. The request needs the
// proof of every change to the ways in (sign_in_methods.go). The link it
// mails reaches only the new address and works only in this account.

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	kit "github.com/more-than-code/product-kit/server/account"
)

// secondEmailBody reads the body, while email sign-in is on. It writes the
// refusal itself.
func (s *Server) secondEmailBody(w http.ResponseWriter, r *http.Request, body any) bool {
	if !s.Auth.Accounts().EmailOn() {
		writeCode(w, "not_found", "not found")
		return false
	}
	return decodeJSON(w, r, body)
}

// handleSecondEmailAdd is POST /v1/me/sign-in-methods/email. It answers the
// same for every address: only the mail to a taken one says so.
func (s *Server) handleSecondEmailAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body struct {
		Email string `json:"email"`
		methodProofBody
	}
	if !s.secondEmailBody(w, r, &body) {
		return
	}
	// Before the prompt, so a typo does not use its answer up.
	if _, ok := kit.NormalEmail(body.Email); !ok {
		writeCode(w, "bad_request", "invalid email")
		return
	}
	proof, ok := s.checkMethodProof(w, r, p, purposeMethodAdd+kit.EmailProvider, body.methodProofBody)
	if !ok {
		return
	}
	s.answerSecondEmail(w, s.Auth.Accounts().AddEmailSignIn(r.Context(), p.User.ID, body.Email, proof))
}

// handleSecondEmailInspect is POST /v1/me/sign-in-methods/email/inspect: the
// address a link is for.
func (s *Server) handleSecondEmailInspect(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body accountTokenBody
	if !s.secondEmailBody(w, r, &body) {
		return
	}
	email, err := s.Auth.Accounts().InspectEmailSignIn(r.Context(), p.User.ID, body.Token, s.clientIP(r))
	if err != nil {
		s.failMethods(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]string{"email": email})
}

// handleSecondEmailConfirm is POST /v1/me/sign-in-methods/email/confirm. Every
// other session of the caller ends, MCP and CLI access included.
func (s *Server) handleSecondEmailConfirm(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	var body accountPasswordBody
	if !s.secondEmailBody(w, r, &body) {
		return
	}
	err := s.Auth.Accounts().ConfirmEmailSignIn(r.Context(), p.User.ID, p.Session.ID, body.Token, body.Password, s.clientIP(r))
	if pk := s.passkeys(); err == nil && pk != nil {
		pk.ForgetUser(p.User.ID)
	}
	s.answerSecondEmail(w, err)
}

func (s *Server) answerSecondEmail(w http.ResponseWriter, err error) {
	if err != nil {
		s.failMethods(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{})
}
