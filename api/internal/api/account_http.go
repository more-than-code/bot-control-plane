package api

// Email sign-up and sign-in (api-v1 v1.84, docs/spec-email-sign-in.md):
// browser routes on the console host, beside POST /auth/signin. They take no
// credential, so a delegated token reaches nothing here.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/account"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	kit "github.com/more-than-code/product-kit/server/account"
)

const accountNoticeWindow = 7 * 24 * time.Hour

// handleAuthMethods is GET /auth/methods: what the sign-in page offers.
func (s *Server) handleAuthMethods(w http.ResponseWriter, _ *http.Request) {
	out := authMethods{
		Google: s.Auth.ProviderOn("google"),
		GitHub: s.Auth.ProviderOn("github"),
		Email:  s.Auth.Accounts().EmailOn(),
	}
	if key := s.Auth.Accounts().HumanSiteKey(); key != "" {
		out.HumanCheck = &humanCheckInfo{SiteKey: key}
	}
	writeOK(w, http.StatusOK, out)
}

type authMethods struct {
	Google bool `json:"google"`
	GitHub bool `json:"github"`
	Email  bool `json:"email"`
	// HumanCheck is null while no busy day asks for a person (api-v1 v1.107).
	HumanCheck *humanCheckInfo `json:"human_check"`
}

type humanCheckInfo struct {
	SiteKey string `json:"site_key"`
}

// accountRequest is the common start of the email routes: the console write
// check, email sign-in on, and the body. It writes the refusal itself.
func (s *Server) accountRequest(w http.ResponseWriter, r *http.Request, body any) (*account.Service, bool) {
	if !s.consoleWriteAllowed(r) {
		s.refuseCSRF(w, r, nil, r.Pattern)
		return nil, false
	}
	svc := s.Auth.Accounts()
	if !svc.EmailOn() {
		writeCode(w, "not_found", "not found")
		return nil, false
	}
	return svc, decodeJSON(w, r, body)
}

// failAccount answers a refusal of the kit with its own code. Any other
// error is logged and hidden.
func (s *Server) failAccount(w http.ResponseWriter, err error) {
	var limited *kit.RateLimited
	switch {
	case errors.As(err, &limited):
		writeRetryLimited(w, limited.RetryAfter)
	case errors.Is(err, kit.ErrInvalid):
		writeCode(w, "bad_request", "invalid email or password")
	case errors.Is(err, kit.ErrWeakPassword):
		writeCode(w, "weak_password", "use a password of 10 to 1024 characters")
	case errors.Is(err, kit.ErrInvalidCredentials):
		writeCode(w, "invalid_credentials", "wrong email or password")
	case errors.Is(err, kit.ErrEmailUnverified):
		writeCode(w, "email_unverified", "confirm your email first")
	case errors.Is(err, kit.ErrInvalidToken):
		writeCode(w, "invalid_token", "this link has expired or was already used")
	case errors.Is(err, kit.ErrHumanCheckNeeded):
		writeCode(w, "human_check_needed", "confirm that you are a person, then try again")
	case errors.Is(err, kit.ErrHumanCheckFailed):
		writeCode(w, "human_check_failed", "the check did not pass, try again")
	case errors.Is(err, kit.ErrHumanCheckUnavailable):
		writeCode(w, "human_check_unavailable", "could not check that you are a person")
	default:
		s.logErr(err)
		writeCode(w, "error", "internal error")
	}
}

// answerAccount answers {} or the refusal.
func (s *Server) answerAccount(w http.ResponseWriter, err error) {
	if err != nil {
		s.failAccount(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]any{})
}

// answerSignUp is answerAccount for the two requests that count as sign-ups.
// When the whole server's sign-ups are used up it says so, and not that this
// person tried too often.
func (s *Server) answerSignUp(w http.ResponseWriter, err error) {
	var limited *kit.RateLimited
	if errors.As(err, &limited) && limited.Everyone {
		setRetryAfter(w, limited.RetryAfter)
		writeCode(w, "sign_ups_full", "too many sign-ups right now")
		return
	}
	s.answerAccount(w, err)
}

func (s *Server) answerEmail(w http.ResponseWriter, email string, err error) {
	if err != nil {
		s.failAccount(w, err)
		return
	}
	writeOK(w, http.StatusOK, map[string]string{"email": email})
}

// openPasswordSession signs user in on this browser and answers next.
func (s *Server) openPasswordSession(w http.ResponseWriter, r *http.Request, user store.User, next string) {
	out, err := s.Auth.OpenConsoleSession(r.Context(), user)
	if err != nil {
		s.failAccount(w, err)
		return
	}
	s.signedIn(w, r, out.User.ID, out.Token, "password")
	writeOK(w, http.StatusOK, map[string]string{"next": safeNext(next)})
}

// signedIn audits a console sign-in and sets the session cookie.
func (s *Server) signedIn(w http.ResponseWriter, r *http.Request, userID uuid.UUID, token, provider string) {
	s.Audit.Record(r.Context(), store.AuditRow{
		ActorUserID: idPtr(userID),
		Via:         audit.ViaConsole,
		Action:      audit.ActionSignIn,
		Decision:    audit.DecisionAllowed,
		Detail:      map[string]any{"provider": provider},
	})
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		Secure:   s.consoleSecure(),
		SameSite: http.SameSiteLaxMode,
	})
}

// handleAccountRegister is POST /auth/register. A taken address answers as a
// new one does.
func (s *Server) handleAccountRegister(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
		accountLanguage
		accountHuman
	}
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	if strings.IndexFunc(body.Name, unicode.IsControl) >= 0 {
		writeCode(w, "bad_request", "invalid name")
		return
	}
	s.answerSignUp(w, svc.Register(body.context(r), body.Email, body.Name, s.clientIP(r), body.Language))
}

// accountLanguage is the language of the page that asks for a mail (api-v1
// v1.106). Any other value only means English: it never refuses the request.
type accountLanguage struct {
	Language string `json:"language"`
}

// accountHuman is the token of a passed check that a person is there (api-v1
// v1.107), which a busy day asks for.
type accountHuman struct {
	HumanToken string `json:"human_token"`
}

// context is the request's context with the token, for the kit.
func (h accountHuman) context(r *http.Request) context.Context {
	return kit.WithHumanToken(r.Context(), h.HumanToken)
}

type accountEmailBody struct {
	Email string `json:"email"`
	accountLanguage
	accountHuman
}

type accountTokenBody struct {
	Token string `json:"token"`
}

type accountPasswordBody struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// handleAccountVerifyInspect is POST /auth/verify/inspect.
func (s *Server) handleAccountVerifyInspect(w http.ResponseWriter, r *http.Request) {
	var body accountTokenBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	email, err := svc.InspectVerify(r.Context(), body.Token, s.clientIP(r))
	s.answerEmail(w, email, err)
}

// handleAccountVerify is POST /auth/verify: the person chooses the password.
func (s *Server) handleAccountVerify(w http.ResponseWriter, r *http.Request) {
	var body accountPasswordBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	user, err := svc.Verify(r.Context(), body.Token, body.Password, s.clientIP(r))
	if err != nil {
		s.failAccount(w, err)
		return
	}
	s.openPasswordSession(w, r, user, "")
}

// handleAccountResend is POST /auth/verify/resend.
func (s *Server) handleAccountResend(w http.ResponseWriter, r *http.Request) {
	var body accountEmailBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	s.answerSignUp(w, svc.Resend(body.context(r), body.Email, s.clientIP(r), body.Language))
}

// handleAccountSignIn is POST /auth/signin/password.
func (s *Server) handleAccountSignIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Next     string `json:"next"`
	}
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	user, err := svc.SignIn(r.Context(), body.Email, body.Password, s.clientIP(r))
	if err != nil {
		s.failAccount(w, err)
		return
	}
	s.openPasswordSession(w, r, user, body.Next)
}

// handleAccountForgot is POST /auth/forgot.
func (s *Server) handleAccountForgot(w http.ResponseWriter, r *http.Request) {
	var body accountEmailBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	s.answerAccount(w, svc.Forgot(body.context(r), body.Email, s.clientIP(r), body.Language))
}

// handleAccountResetInspect is POST /auth/reset/inspect.
func (s *Server) handleAccountResetInspect(w http.ResponseWriter, r *http.Request) {
	var body accountTokenBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	email, err := svc.InspectReset(r.Context(), body.Token, s.clientIP(r))
	s.answerEmail(w, email, err)
}

// handleAccountReset is POST /auth/reset. It opens no session: every one of
// the user's is gone, with its passkey checks.
func (s *Server) handleAccountReset(w http.ResponseWriter, r *http.Request) {
	var body accountPasswordBody
	svc, ok := s.accountRequest(w, r, &body)
	if !ok {
		return
	}
	userID, err := svc.Reset(r.Context(), body.Token, body.Password, s.clientIP(r))
	if err == nil {
		if pk := s.passkeys(); pk != nil {
			pk.ForgetUser(userID)
		}
	}
	s.answerAccount(w, err)
}

// accountNotices are the bell items of the last 7 days: a password reset, and
// a way to sign in that was added or removed (api-v1 v1.97).
func (s *Server) accountNotices(ctx context.Context, userID uuid.UUID) ([]notification, error) {
	rows, err := s.Store.ListAccountAudit(ctx, userID, s.now().Add(-accountNoticeWindow), 200)
	if err != nil {
		return nil, err
	}
	var out []notification
	for _, row := range rows {
		n := notification{Key: "account:" + row.ID, Href: "/account/passkeys", At: row.At.UTC()}
		switch row.Action {
		case audit.ActionAccountPasswordReset:
			n.Kind = "password_reset"
			n.Title = "Password was reset"
			n.Detail = "You were signed out everywhere. If this was not you, reset it again and check who can read your email."
		case audit.ActionAccountIdentityLinked:
			d := identityNotice(row.Detail)
			if !d.Notice {
				continue
			}
			n.Kind, n.Href = "sign_in_method_added", signInMethodsPage
			n.Provider, n.Label = d.Provider, d.Label
			n.Title = d.named() + " can now sign in to your account"
			n.Detail = "If this was not you, remove it, reset your password if you have one, and sign out everywhere."
		case audit.ActionAccountIdentityRemoved:
			d := identityNotice(row.Detail)
			n.Kind, n.Href = "sign_in_method_removed", signInMethodsPage
			n.Provider, n.Label = d.Provider, d.Label
			n.Title = d.named() + " can no longer sign in to your account"
			n.Detail = "Your other sessions were signed out. If this was not you, add it again, reset your password if you have one, and sign out everywhere."
			if d.Provider == kit.EmailProvider {
				n.Detail = "Your other sessions were signed out. Your password stays. If this was not you, reset it."
			}
		default:
			continue
		}
		out = append(out, n)
	}
	return out, nil
}

// identityDetail is what a bell item reads of an audit row about an identity.
type identityDetail struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Notice   bool   `json:"notice"`
	// Email and HadPassword are in rows from before api-v1 v1.97.
	Email       string `json:"email"`
	HadPassword bool   `json:"had_password"`
}

func identityNotice(detail json.RawMessage) identityDetail {
	var d identityDetail
	if json.Unmarshal(detail, &d) != nil {
		return identityDetail{}
	}
	if d.Label == "" {
		d.Label = d.Email
	}
	d.Notice = d.Notice || d.HadPassword
	return d
}

// named is "Google account ann@example.com" or "Second email ann@example.com".
func (d identityDetail) named() string {
	if d.Provider == kit.EmailProvider {
		return strings.TrimSpace("Second email " + d.Label)
	}
	return strings.TrimSpace(account.ProviderName(d.Provider) + " account " + d.Label)
}
