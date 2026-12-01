package api

// The console served by the API (api-v1 v1.65, docs/spec-console-embedded.md).
// With ConsoleEmbed on, requests whose Host is the console origin's get the
// embedded static console, the browser routes under /auth, and /v1 with the
// bot_session cookie as the credential. Other hosts are unchanged.

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"html"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	sessionCookie    = "bot_session"
	oauthCookie      = "bot_oauth"
	sessionMaxAge    = 604800
	oauthMaxAge      = 600
	consoleCSRFValue = "1"
	// ConsoleCSRFHeader must be "1" on every cookie-authenticated write and
	// on the /auth routes. A custom header makes a cross-site fetch preflight,
	// and the API answers no CORS.
	ConsoleCSRFHeader = "X-Deploybot-Console"
	defaultNext       = "/projects"
)

// onConsoleHost reports whether r is for the console origin's host while the
// embedded console is on.
func (s *Server) onConsoleHost(r *http.Request) bool {
	if !s.ConsoleEmbed {
		return false
	}
	u, err := url.Parse(strings.TrimRight(s.ConsoleOrigin, "/"))
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(r.Host, u.Host)
}

func (s *Server) consoleOrigin() string {
	return strings.ToLower(strings.TrimRight(s.ConsoleOrigin, "/"))
}

func (s *Server) consoleSecure() bool {
	return strings.HasPrefix(s.consoleOrigin(), "https://")
}

// credential is the Authorization value for r. The header wins. Without it,
// on the console host, the bot_session cookie is the bearer (fromCookie).
func (s *Server) credential(r *http.Request) (value string, fromCookie bool) {
	if h := r.Header.Get("Authorization"); h != "" {
		return h, false
	}
	if !s.onConsoleHost(r) {
		return "", false
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || !validCookieToken(c.Value) {
		return "", false
	}
	return "Bearer " + c.Value, true
}

// validCookieToken is the console's isSessionToken rule.
func validCookieToken(v string) bool {
	if len(v) < 16 || len(v) > 3500 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c < 0x21 || c > 0x7e || c == ';' || c == '\\' {
			return false
		}
	}
	return true
}

// consoleWriteAllowed is the CSRF rule (spec D4): the custom header, an
// Origin equal to the console origin, and no cross-site Sec-Fetch-Site.
func (s *Server) consoleWriteAllowed(r *http.Request) bool {
	if r.Header.Get(ConsoleCSRFHeader) != consoleCSRFValue {
		return false
	}
	origin := strings.ToLower(r.Header.Get("Origin"))
	if origin == "" || origin != s.consoleOrigin() {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	return true
}

// refuseCSRF answers 403. A refusal with a signed-in actor is audited; one
// without (the /auth routes) is not, so anonymous posts cannot fill the
// audit log.
func (s *Server) refuseCSRF(w http.ResponseWriter, r *http.Request, actor *store.User, pattern string) {
	if actor == nil {
		writeCode(w, "forbidden", "forbidden")
		return
	}
	code := "forbidden"
	row := store.AuditRow{
		Via:       audit.ViaConsole,
		Action:    audit.ActionConsoleCSRFDenied,
		Decision:  audit.DecisionDenied,
		ErrorCode: &code,
		Detail:    map[string]any{"route": pattern},
	}
	row.ActorUserID = idPtr(actor.ID)
	s.Audit.Record(r.Context(), row)
	writeCode(w, "forbidden", "forbidden")
}

// withConsole wraps the REST mux: console-host requests go to the console
// handler, all others to api.
func (s *Server) withConsole(api http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/signin", s.handleConsoleSignIn)
	mux.HandleFunc("GET /auth/google/callback", s.handleConsoleGoogleCallback)
	mux.HandleFunc("POST /auth/signout", s.handleConsoleSignOut)
	for _, p := range []string{"/v1/", "/oauth/", "/.well-known/", "/hooks/", "/health"} {
		mux.Handle(p, api)
	}
	// The MCP consent page is a console page: /oauth/authorize sends the browser
	// to <console origin>/oauth/consent (BOT_API_CONSOLE_ORIGIN). The rest of
	// /oauth/ stays the API.
	mux.HandleFunc("GET /oauth/consent", s.handleConsoleFile)
	mux.HandleFunc("/", s.handleConsoleFile)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.onConsoleHost(r) {
			api.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		// same-origin, not no-referrer: under no-referrer a fetch POST sends
		// Origin: null, which the CSRF rule refuses. No Referer leaves the site.
		h.Set("Referrer-Policy", "same-origin")
		mux.ServeHTTP(w, r)
	})
}

// consoleCSP is the header policy. Script hashes come from the build's own
// <meta> policy (SvelteKit kit.csp); both apply.
const consoleCSP = "base-uri 'self'; object-src 'none'; frame-ancestors 'none'"

// immutablePrefix holds SvelteKit's content-hashed files.
const immutablePrefix = "_app/immutable/"

func (s *Server) handleConsoleFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	files := s.ConsoleFiles
	if files == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && servableName(name) {
		if body, err := fs.ReadFile(files, name); err == nil {
			cache := "no-cache"
			if strings.HasPrefix(name, immutablePrefix) {
				cache = "public, max-age=31536000, immutable"
			}
			s.serveConsoleBytes(w, r, name, body, contentTypeFor(name), cache)
			return
		}
	}
	// A missing build file is a 404, never the page: a script tag must not get HTML.
	if strings.HasPrefix(name, "_app/") {
		http.NotFound(w, r)
		return
	}
	for _, page := range []string{"200.html", "index.html"} {
		if body, err := fs.ReadFile(files, page); err == nil {
			w.Header().Set("Content-Security-Policy", consoleCSP)
			s.serveConsoleBytes(w, r, page, body, "text/html; charset=utf-8", "no-store")
			return
		}
	}
	http.NotFound(w, r)
}

func (s *Server) serveConsoleBytes(w http.ResponseWriter, r *http.Request, name string, body []byte, ctype, cache string) {
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", cache)
	if strings.HasSuffix(name, ".html") {
		h.Set("Content-Security-Policy", consoleCSP)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

// servableName refuses dot files and anything fs.ValidPath refuses.
func servableName(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return false
		}
	}
	return true
}

var consoleTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".ico":         "image/x-icon",
	".webp":        "image/webp",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".woff2":       "font/woff2",
	".woff":        "font/woff",
	".txt":         "text/plain; charset=utf-8",
	".xml":         "application/xml",
	".map":         "application/json",
}

func contentTypeFor(name string) string {
	if t, ok := consoleTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}

// consoleRedirectURI is the Google redirect for the console's own callback.
func (s *Server) consoleRedirectURI() string {
	return strings.TrimRight(s.ConsoleOrigin, "/") + "/auth/google/callback"
}

func (s *Server) startGoogle(r *http.Request, redirect string) (auth.GoogleStart, error) {
	if s.googleStartTest != nil {
		return s.googleStartTest(redirect)
	}
	return s.Auth.StartGoogle(r.Context(), redirect)
}

func (s *Server) finishGoogle(r *http.Request, code, state, redirect string) (auth.SessionIssue, error) {
	if s.googleFinishTest != nil {
		return s.googleFinishTest(code, state, redirect)
	}
	return s.Auth.FinishGoogle(r.Context(), code, state, redirect)
}

// handleConsoleSignIn starts Google sign-in for the console: it binds the
// state and next to this browser in bot_oauth and answers authorize_url.
func (s *Server) handleConsoleSignIn(w http.ResponseWriter, r *http.Request) {
	if !s.consoleWriteAllowed(r) {
		s.refuseCSRF(w, r, nil, "POST /auth/signin")
		return
	}
	var body struct {
		Next string `json:"next"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &body) {
		return
	}
	if err := s.Auth.AllowGoogleIP(s.clientIP(r)); err != nil {
		writeCode(w, "unavailable", "Sign-in is temporarily unavailable.")
		return
	}
	out, err := s.startGoogle(r, s.consoleRedirectURI())
	if err != nil {
		if errors.Is(err, auth.ErrRedirect) {
			s.logger().Error("console sign-in: the console callback is not in BOT_API_OAUTH_REDIRECT_URIS")
		} else if !errors.Is(err, auth.ErrUnavailable) {
			s.logErr(err)
		}
		writeCode(w, "unavailable", "Sign-in could not start.")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     oauthCookie,
		Value:    out.State + "." + base64.RawURLEncoding.EncodeToString([]byte(safeNext(body.Next))),
		Path:     "/",
		MaxAge:   oauthMaxAge,
		HttpOnly: true,
		Secure:   s.consoleSecure(),
		SameSite: http.SameSiteLaxMode,
	})
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, http.StatusOK, map[string]string{"authorize_url": out.AuthorizeURL})
}

// validOAuthCode is printable ASCII, 1 to 2048 bytes (the console's rule).
func validOAuthCode(v string) bool {
	return len(v) >= 1 && len(v) <= 2048 && validPrintable(v)
}

func validPrintable(v string) bool {
	for i := 0; i < len(v); i++ {
		if v[i] < 0x21 || v[i] > 0x7e {
			return false
		}
	}
	return true
}

// parseOAuthCookie splits bot_oauth into state and next. Bad input is ok=false.
func parseOAuthCookie(v string) (state, next string, ok bool) {
	if v == "" || len(v) > 3000 {
		return "", "", false
	}
	st, enc, found := strings.Cut(v, ".")
	if !found || st == "" || len(st) > 512 {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", "", false
	}
	return st, safeNext(string(raw)), true
}

// handleConsoleGoogleCallback finishes sign-in: Google returns here, the
// state must match this browser's bot_oauth, and the session goes into the
// HttpOnly bot_session cookie. The token never reaches JavaScript.
func (s *Server) handleConsoleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var stored, next string
	ok := false
	if c, err := r.Cookie(oauthCookie); err == nil {
		stored, next, ok = parseOAuthCookie(c.Value)
	}
	s.clearCookie(w, oauthCookie)
	q := r.URL.Query()
	state, code := q.Get("state"), q.Get("code")
	if q.Get("error") != "" || !ok || state == "" ||
		subtle.ConstantTimeCompare([]byte(stored), []byte(state)) != 1 || !validOAuthCode(code) {
		consolePage(w, http.StatusBadRequest, "Sign-in could not be completed. Start again from the sign-in page.")
		return
	}
	out, err := s.finishGoogle(r, code, state, s.consoleRedirectURI())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrUnverified):
			consolePage(w, http.StatusForbidden, "This Google account's email is not verified.")
		case errors.Is(err, auth.ErrRedirect), errors.Is(err, store.ErrState):
			consolePage(w, http.StatusBadRequest, "Sign-in could not be completed. Start again from the sign-in page.")
		default:
			s.logErr(err)
			consolePage(w, http.StatusServiceUnavailable, "Sign-in could not be completed.")
		}
		return
	}
	s.Audit.Record(r.Context(), store.AuditRow{
		ActorUserID: idPtr(out.User.ID),
		Via:         audit.ViaConsole,
		Action:      audit.ActionSignIn,
		Decision:    audit.DecisionAllowed,
		Detail:      map[string]any{"provider": "google"},
	})
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    out.Token,
		Path:     "/",
		MaxAge:   sessionMaxAge,
		HttpOnly: true,
		Secure:   s.consoleSecure(),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// handleConsoleSignOut ends the cookie's session, when it still has one, and
// always clears the cookie, so sign-out works while /v1/me is down.
func (s *Server) handleConsoleSignOut(w http.ResponseWriter, r *http.Request) {
	if !s.consoleWriteAllowed(r) {
		s.refuseCSRF(w, r, nil, "POST /auth/signout")
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && validCookieToken(c.Value) {
		if sess, _, err := s.Auth.Authenticate(r.Context(), "Bearer "+c.Value); err == nil && sess.Kind == store.KindConsole {
			if err := s.Auth.SignOut(r.Context(), sess.ID); err != nil {
				s.logErr(err)
			}
		}
	}
	s.clearCookie(w, sessionCookie)
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, http.StatusOK, nil)
}

func (s *Server) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.consoleSecure(),
		SameSite: http.SameSiteLaxMode,
	})
}

// consolePage is a plain error page for the browser routes. msg is fixed text.
func consolePage(w http.ResponseWriter, status int, msg string) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; "+consoleCSP)
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`<!doctype html><html lang="en"><meta charset="utf-8"><title>Sign-in · Deploybot</title><p>` +
		html.EscapeString(msg) + `</p><p><a href="/signin">Sign in</a></p></html>`))
}

var inviteToken = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// safeNext is the console's safeNext (console/src/lib/server/session.ts): a
// same-origin path and query only, never the sign-in, sign-out or /auth
// routes; anything else is /projects.
func safeNext(value string) string {
	v := strings.TrimSpace(value)
	if v == "" || len(v) > 2048 || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || hasControl(v) {
		return defaultNext
	}
	decoded, ok := decodeNext(v)
	if !ok {
		return defaultNext
	}
	base := &url.URL{Scheme: "http", Host: "localhost", Path: "/"}
	u, err1 := url.Parse(decoded)
	raw, err2 := url.Parse(v)
	if err1 != nil || err2 != nil {
		return defaultNext
	}
	if u.Scheme != "" || u.Host != "" || u.User != nil || raw.Scheme != "" || raw.Host != "" || raw.User != nil {
		return defaultNext
	}
	u = base.ResolveReference(u)
	p := u.EscapedPath()
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.Contains(u.Path, `\`) {
		return defaultNext
	}
	if blockedNext(u.Path) {
		return defaultNext
	}
	if u.Path == "/invite" || strings.HasPrefix(u.Path, "/invite/") {
		if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !inviteToken.MatchString(strings.TrimPrefix(u.Path, "/invite/")) {
			return defaultNext
		}
	}
	if u.RawQuery != "" {
		return p + "?" + u.RawQuery
	}
	return p
}

var dangerousEncoding = regexp.MustCompile(`(?i)%2f|%5c|%00|%09|%0a|%0d`)

func decodeNext(v string) (string, bool) {
	d, err := url.PathUnescape(v)
	if err != nil {
		return "", false
	}
	if dangerousEncoding.MatchString(d) {
		if d, err = url.PathUnescape(d); err != nil {
			return "", false
		}
	}
	if !strings.HasPrefix(d, "/") || strings.HasPrefix(d, "//") || hasControl(d) {
		return "", false
	}
	return d, true
}

func hasControl(v string) bool {
	for _, r := range v {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return true
		}
	}
	return false
}

func blockedNext(p string) bool {
	return p == "/signin" || strings.HasPrefix(p, "/signin/") ||
		p == "/signout" || strings.HasPrefix(p, "/signout/") ||
		strings.HasPrefix(p, "/auth/")
}
