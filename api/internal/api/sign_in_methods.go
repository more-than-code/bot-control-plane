package api

// The ways to sign in to the caller's own account (api-v1 v1.97,
// docs/spec-github-sign-in.md): list, add and remove. Console sessions only.
// A change needs the kit's proof: the password, or a session at most ten
// minutes old. For an account with a passkey it needs the passkey prompt of
// that step instead (api-v1 v1.103, D14): a stolen sign-in always has a young
// session.

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

// signInMethodsPage is the console page of these routes.
const signInMethodsPage = "/account/sign-in"

// knownProvider also takes a second email (second_email.go).
func knownProvider(provider string) bool {
	return provider == "google" || provider == "github" || provider == kit.EmailProvider
}

// identityRefusal is the code of a refusal the console has a sentence for,
// or "" for any other error.
func identityRefusal(err error) string {
	var limited *kit.RateLimited
	if errors.As(err, &limited) {
		return "rate_limited"
	}
	for _, r := range []kit.Refusal{kit.ErrSignInFirst, kit.ErrIdentityUnverified, kit.ErrIdentityConflict,
		kit.ErrIdentityTaken, kit.ErrWrongAccount, kit.ErrEmailUnverified} {
		if errors.Is(err, r) {
			return string(r)
		}
	}
	return ""
}

// failMethods answers a refusal about the caller's own sign-in methods.
func (s *Server) failMethods(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, kit.ErrProofNeeded), errors.Is(err, kit.ErrWrongPassword), errors.Is(err, kit.ErrLastMethod),
		errors.Is(err, kit.ErrHasPassword), errors.Is(err, kit.ErrEmailTaken), errors.Is(err, kit.ErrIdentityConflict), errors.Is(err, kit.ErrWrongAccount):
		var refusal kit.Refusal
		errors.As(err, &refusal)
		writeCode(w, string(refusal), "")
	case errors.Is(err, kit.ErrInvalid):
		writeCode(w, "bad_request", "invalid password")
	case errors.Is(err, kit.ErrNoAccount):
		writeCode(w, "unauthorized", "unauthorized")
	default:
		s.failAccount(w, err)
	}
}

// methodsCaller is the common start of these routes: a console session. Each
// handler then calls authz.Authorize with CapSession, as every route does.
func (s *Server) methodsCaller(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.require(w, r)
	return p, ok && requireConsole(w, p)
}

// methodProofBody is what a request to change the ways in may prove itself by.
type methodProofBody struct {
	Password   string          `json:"password"`
	Credential json.RawMessage `json:"credential"`
}

// methodProof reads the optional body and checks it, as checkMethodProof.
func (s *Server) methodProof(w http.ResponseWriter, r *http.Request, p principal, purpose string) (kit.Proof, bool) {
	var body methodProofBody
	if !decodeOptionalJSON(w, r, &body) {
		return kit.Proof{}, false
	}
	return s.checkMethodProof(w, r, p, purpose, body)
}

// checkMethodProof checks the prompt for purpose when the account has a
// passkey: its answer is then the proof. Without a passkey a session is itself
// the proof for ten minutes after the sign-in that opened it. It writes the
// refusal itself.
func (s *Server) checkMethodProof(w http.ResponseWriter, r *http.Request, p principal, purpose string, body methodProofBody) (kit.Proof, bool) {
	keys, err := s.userPasskeys(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return kit.Proof{}, false
	}
	if len(keys) == 0 {
		return kit.Proof{SignedInAt: p.Session.CreatedAt, Password: body.Password}, true
	}
	if !s.finishPrompt(w, r, p, purpose, body.Credential, "confirm with your passkey to change how you sign in") {
		return kit.Proof{}, false
	}
	return kit.Proof{SignedInAt: s.now()}, true
}

// handleSignInMethods is GET /v1/me/sign-in-methods.
func (s *Server) handleSignInMethods(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	m, err := s.Auth.Accounts().Methods(r.Context(), p.User.ID, p.Session.CreatedAt)
	if err != nil {
		s.failMethods(w, err)
		return
	}
	writeOK(w, http.StatusOK, m)
}

// handleSignInMethodAdd is POST /v1/me/sign-in-methods/{provider}: after the
// proof it starts the handshake whose callback adds the identity (finishAdd).
func (s *Server) handleSignInMethodAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	provider := r.PathValue("provider")
	if !s.Auth.ProviderOn(provider) {
		writeCode(w, "not_found", "not found")
		return
	}
	proof, ok := s.methodProof(w, r, p, purposeMethodAdd+provider)
	if !ok {
		return
	}
	if err := s.Auth.Accounts().ProveOwner(r.Context(), p.User.ID, proof); err != nil {
		s.failMethods(w, err)
		return
	}
	to, err := s.Auth.StartProvider(r.Context(), w, provider, signInMethodsPage, kit.AddData(p.User.ID.String()))
	if err != nil {
		s.failStart(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]string{"url": to})
}

// browserUser is the user of the console session on this browser, or uuid.Nil.
func (s *Server) browserUser(r *http.Request) uuid.UUID {
	if c, err := r.Cookie(sessionCookie); err == nil && validCookieToken(c.Value) {
		sess, user, err := s.Auth.Authenticate(r.Context(), "Bearer "+c.Value)
		if err == nil && sess.Kind == store.KindConsole {
			return user.ID
		}
	}
	return uuid.Nil
}

// finishAdd puts the identity of a finished handshake on the account signed in
// on this browser, which must be the one that started it. It opens no session.
func (s *Server) finishAdd(w http.ResponseWriter, r *http.Request, out auth.Handshake) {
	to := signInMethodsPage
	if err := s.Auth.Accounts().AddIdentity(r.Context(), s.browserUser(r), out.Data, out.Identity); err != nil {
		code := identityRefusal(err)
		if code == "" {
			s.logErr(err)
			methodsFailedPage(w, http.StatusServiceUnavailable)
			return
		}
		to += "?error=" + code
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// handleSignInMethodRemove is DELETE /v1/me/sign-in-methods/{provider}. Every
// other session of the caller ends, MCP and CLI access included. A provider
// the account does not have changes nothing.
func (s *Server) handleSignInMethodRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.methodsCaller(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	provider := r.PathValue("provider")
	if !knownProvider(provider) {
		writeCode(w, "not_found", "not found")
		return
	}
	proof, ok := s.methodProof(w, r, p, purposeMethodRemove+provider)
	if !ok {
		return
	}
	removed, err := s.Auth.Accounts().RemoveIdentity(r.Context(), p.User.ID, provider, p.Session.ID, proof)
	if err != nil {
		s.failMethods(w, err)
		return
	}
	if pk := s.passkeys(); removed && pk != nil {
		pk.ForgetUser(p.User.ID)
	}
	writeOK(w, http.StatusOK, map[string]any{})
}
