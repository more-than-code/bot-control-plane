// Package googletest is a fake Google for tests: discovery, keys and a token
// endpoint that checks PKCE and signs ID tokens. Only tests import it.
package googletest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

const (
	// ClientID is the client the ID tokens are for.
	ClientID = "dummy-google-client-id"
	keyID    = "test-key"
)

// Person is who signs in at the fake Google.
type Person struct {
	Subject, Email, Name, Picture string
	// Unverified says Google does not vouch for the address.
	Unverified bool
	// Workspace is the hosted domain of a Google Workspace account.
	Workspace string
}

// signingKey is one key for the whole test run: making one is slow.
var signingKey = sync.OnceValues(func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(rand.Reader, 2048) })

// Google is a running fake.
type Google struct {
	*httptest.Server
	t   testing.TB
	key *rsa.PrivateKey
	now func() time.Time

	mu    sync.Mutex
	codes map[string]grant
}

type grant struct {
	challenge, redirect string
	claims              map[string]any
}

// New starts a fake Google whose tokens are issued at now.
func New(t testing.TB, now func() time.Time) *Google {
	t.Helper()
	key, err := signingKey()
	if err != nil {
		t.Fatal(err)
	}
	g := &Google{t: t, key: key, now: now, codes: map[string]grant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		g.json(w, map[string]any{
			"issuer": g.URL, "authorization_endpoint": g.URL + "/auth", "token_endpoint": g.URL + "/token", "jwks_uri": g.URL + "/keys",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		g.json(w, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": keyID,
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", g.token)
	g.Server = httptest.NewServer(mux)
	t.Cleanup(g.Close)
	return g
}

// Approve is p choosing their account at authorizeURL. It returns the query
// Google adds to the redirect back.
func (g *Google) Approve(authorizeURL string, p Person) string {
	g.t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil {
		g.t.Fatal(err)
	}
	q := u.Query()
	if q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		g.t.Fatalf("authorize query %v", q)
	}
	now := g.now()
	claims := map[string]any{
		"iss": g.URL, "aud": ClientID, "sub": p.Subject, "nonce": q.Get("nonce"),
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"email": p.Email, "email_verified": !p.Unverified, "name": p.Name, "picture": p.Picture,
	}
	if p.Workspace != "" {
		claims["hd"] = p.Workspace
	}
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	code := b64(raw)
	g.mu.Lock()
	g.codes[code] = grant{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), claims: claims}
	g.mu.Unlock()
	return url.Values{"state": {q.Get("state")}, "code": {code}}.Encode()
}

// token exchanges a code once, for the verifier and redirect it was made for.
func (g *Google) token(w http.ResponseWriter, r *http.Request) {
	code := r.FormValue("code")
	g.mu.Lock()
	c, ok := g.codes[code]
	delete(g.codes, code)
	g.mu.Unlock()
	sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	if !ok || b64(sum[:]) != c.challenge || r.FormValue("redirect_uri") != c.redirect {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}
	g.json(w, map[string]any{"access_token": "test-access", "token_type": "Bearer", "expires_in": 3600, "id_token": g.sign(c.claims)})
}

func (g *Google) sign(claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": keyID, "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	signing := b64(header) + "." + b64(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, g.key, crypto.SHA256, sum[:])
	if err != nil {
		g.t.Errorf("sign: %v", err)
	}
	return signing + "." + b64(sig)
}

func (g *Google) json(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		g.t.Errorf("encode: %v", err)
	}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
