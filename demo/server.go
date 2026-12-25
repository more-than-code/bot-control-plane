package demo

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/more-than-code/product-kit/server/clientip"
	"github.com/more-than-code/product-kit/server/httpx"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/webui"
	"github.com/more-than-code/product-kit/server/writecheck"

	page "github.com/more-than-code/bot-control-plane/demo/webui"
)

const (
	// The __Host- prefix lets only this exact host set these cookies, so an app
	// on a seat's address (a subdomain) cannot plant one.
	sessionCookie = "__Host-demo_session"
	connectCookie = "__Host-demo_connect"
	csrfHeader    = "X-Deploybot-Demo"
	maxBody       = 4 << 10
)

// The limits of docs/spec-public-demo.md. Windows are fixed to the clock.
var (
	requestRule = ratelimit.Rule{Kind: "request", Window: time.Minute, Limit: 120}
	dailyRule   = ratelimit.Rule{Kind: "session-day", Window: 24 * time.Hour, Limit: 5}
	hourlyRule  = ratelimit.Rule{Kind: "session-all", Window: time.Hour, Limit: 60}
)

type server struct {
	cfg    config
	pool   *pool
	grant  *grant
	human  func(ctx context.Context, token string) (bool, error)
	joined func() // called after a sign-in finished
	limits *ratelimit.Limiter
	who    clientip.Resolver
	log    *slog.Logger
}

func newServer(cfg config, p *pool, g *grant, human func(context.Context, string) (bool, error), joined func(), log *slog.Logger) (*server, error) {
	limits, err := ratelimit.New(ratelimit.NewMemStore(0), nil)
	if err != nil {
		return nil, err
	}
	return &server{cfg: cfg, pool: p, grant: g, human: human, joined: joined, limits: limits, who: clientip.Resolver{Trusted: cfg.Proxies}, log: log}, nil
}

// headerCSP adds to the page's own <meta> policy, which holds the script
// hashes; both apply.
const headerCSP = "base-uri 'self'; object-src 'none'; frame-ancestors 'none'"

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /demo/state", s.state)
	mux.HandleFunc("POST /demo/session", s.write(s.newSession))
	mux.HandleFunc("POST /demo/action", s.write(s.action))
	mux.HandleFunc("POST /demo/end", s.write(s.end))
	mux.HandleFunc("GET /demo/connect", s.connect)
	mux.HandleFunc("GET /demo/callback", s.callback)
	mux.Handle("/demo/", http.NotFoundHandler())
	limited := ratelimit.PerIP(s.limits, requestRule, s.who, func(w http.ResponseWriter, _ *http.Request, _ time.Duration) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", nil)
	})(httpx.AccessLog(s.log, httpx.LogOptions{})(mux))

	outer := http.NewServeMux()
	outer.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	outer.Handle("/demo/", limited)
	outer.Handle("/", webui.Handler(page.Files(), webui.Options{
		Header: http.Header{"Content-Security-Policy": {headerCSP}},
		Pages:  []string{"200.html", "index.html"},
	}))
	// same-origin, not no-referrer: under no-referrer a fetch POST sends
	// Origin: null, which the write check refuses.
	return httpx.Headers{Referrer: "same-origin", NoStore: []string{"/demo/"}}.Wrap(outer)
}

// write lets only the page itself change anything.
func (s *server) write(next http.HandlerFunc) http.HandlerFunc {
	policy := writecheck.Policy{Header: csrfHeader, Origins: []string{s.cfg.PublicOrigin}, SameOriginOnly: true}
	return func(w http.ResponseWriter, r *http.Request) {
		if !policy.Allowed(r) {
			httpx.WriteError(w, http.StatusForbidden, "forbidden", nil)
			return
		}
		next(w, r)
	}
}

// readBody reads the one small JSON object a route takes and refuses any
// field it does not know, such as a project, a seat or a host.
func readBody(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if dec.Decode(into) != nil || dec.Decode(&struct{}{}) != io.EOF {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return false
	}
	return true
}

func cookie(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil || len(c.Value) > 512 {
		return ""
	}
	return c.Value
}

func setCookie(w http.ResponseWriter, name, value string, life time.Duration, same http.SameSite) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: same, MaxAge: int(life.Seconds())}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

type stateAnswer struct {
	Open    bool   `json:"open"`
	Free    bool   `json:"free"`
	SiteKey string `json:"site_key"`
	Seat    *panel `json:"seat"`
}

func (s *server) state(w http.ResponseWriter, r *http.Request) {
	out := stateAnswer{SiteKey: s.cfg.TurnstileSite, Seat: s.pool.panel(cookie(r, sessionCookie))}
	out.Open, out.Free = s.pool.open()
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *server) newSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Turnstile string `json:"turnstile"`
	}
	if !readBody(w, r, &body) {
		return
	}
	// A second tab, or a page opened again, keeps its seat.
	if seat := s.pool.panel(cookie(r, sessionCookie)); seat != nil {
		httpx.WriteJSON(w, http.StatusOK, seat)
		return
	}
	address := clientip.Key(s.who.Addr(r))
	open, anyFree := s.pool.open()
	switch {
	case !open:
		s.refuse(w, errClosed, 0)
		return
	case address == "":
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return
	case s.pool.holds(address):
		s.refuse(w, errHasSeat, 0)
		return
	}
	// Look at the counts before the human check and take from them after it,
	// so a failed check costs nobody a session.
	counts := []struct {
		rule ratelimit.Rule
		key  string
	}{{dailyRule, address}, {hourlyRule, "all"}}
	for _, l := range counts {
		if full, retry, err := s.limits.Blocked(r.Context(), l.rule, l.key); err != nil || full {
			s.tooMany(w, retry, err)
			return
		}
	}
	if !anyFree {
		s.refuse(w, errNoSeat, 0)
		return
	}
	ok, err := s.human(r.Context(), body.Turnstile)
	if err != nil {
		s.log.Error("the human check could not be made", "err", err)
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", nil)
		return
	}
	if !ok {
		httpx.WriteError(w, http.StatusForbidden, "check_failed", nil)
		return
	}
	token, err := s.pool.take(address)
	if err != nil {
		s.refuse(w, err, 0)
		return
	}
	for _, l := range counts {
		if ok, retry, err := s.limits.Allow(r.Context(), l.rule, l.key); err != nil || !ok {
			_ = s.pool.end(token)
			s.tooMany(w, retry, err)
			return
		}
	}
	setCookie(w, sessionCookie, token, s.pool.time.session, http.SameSiteStrictMode)
	httpx.WriteJSON(w, http.StatusOK, s.pool.panel(token))
}

func (s *server) tooMany(w http.ResponseWriter, retry time.Duration, err error) {
	if err != nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "unavailable", nil)
		return
	}
	s.refuse(w, errTooSoon, retry)
}

func (s *server) action(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action  string  `json:"action"`
		Version version `json:"version"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !validAction(body.Action, body.Version) {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return
	}
	token := cookie(r, sessionCookie)
	if retry, err := s.pool.start(token, body.Action, body.Version); err != nil {
		s.refuse(w, err, retry)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, s.pool.panel(token))
}

func validAction(name string, v version) bool {
	switch name {
	case "deploy":
		return v == v1 || v == v2 || v == broken
	case "restart", "rollback", "stop", "remove":
		return v == ""
	}
	return false
}

func (s *server) end(w http.ResponseWriter, r *http.Request) {
	err := s.pool.end(cookie(r, sessionCookie))
	setCookie(w, sessionCookie, "", 0, http.SameSiteStrictMode)
	if err != nil {
		s.refuse(w, err, 0)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct{}{})
}

// refuse answers a refusal of the pool in its own words.
func (s *server) refuse(w http.ResponseWriter, err error, retry time.Duration) {
	status, code := http.StatusConflict, err.Error()
	switch {
	case errors.Is(err, errClosed), errors.Is(err, errNoSeat):
		status = http.StatusServiceUnavailable
	case errors.Is(err, errNoAccess):
		status = http.StatusUnauthorized
	case errors.Is(err, errTooSoon):
		status, code = http.StatusTooManyRequests, "rate_limited"
		w.Header().Set("Retry-After", ratelimit.RetryAfter(retry))
	}
	httpx.WriteError(w, status, code, nil)
}

// connect sends the browser to Deploybot's consent page, to sign the demo
// account in. It exists only while there is no grant. Anybody may open it, but
// only the account that holds the seat projects is kept (deploybot.checkAccount).
func (s *server) connect(w http.ResponseWriter, r *http.Request) {
	if s.grant.signedIn() {
		http.NotFound(w, r)
		return
	}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	to, err := s.grant.authorizeURL(r.Context(), state, verifier)
	if err != nil {
		s.log.Error("the demo account's sign-in could not start", "err", err)
		plain(w, http.StatusServiceUnavailable, "Sign-in could not start. Try again in a minute.")
		return
	}
	// Lax: the way back from the consent page is a navigation from another site.
	setCookie(w, connectCookie, state+"."+verifier, 10*time.Minute, http.SameSiteLaxMode)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

func (s *server) callback(w http.ResponseWriter, r *http.Request) {
	state, verifier, ok := strings.Cut(cookie(r, connectCookie), ".")
	setCookie(w, connectCookie, "", 0, http.SameSiteLaxMode)
	q := r.URL.Query()
	code := q.Get("code")
	if !ok || state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(q.Get("state"))) != 1 || code == "" || len(code) > 2048 {
		plain(w, http.StatusBadRequest, "Sign-in could not be completed. Start again at /demo/connect.")
		return
	}
	if err := s.grant.finish(r.Context(), code, verifier); err != nil {
		s.log.Error("the demo account's sign-in failed", "err", err)
		plain(w, http.StatusBadGateway, "Sign-in could not be completed. Start again at /demo/connect.")
		return
	}
	s.joined()
	plain(w, http.StatusOK, "Signed in. The demo opens once the account is checked and every seat is reset; the server's log says so. An account without exactly the seat projects is signed out again.")
}

// plain answers a fixed line of text.
func plain(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}
