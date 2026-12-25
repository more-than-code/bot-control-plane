package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
)

const (
	clientName = "Deploybot demo"
	// tokenSlack renews an access token this long before it ends, so a long
	// confirm never starts with one about to expire.
	tokenSlack   = 2 * time.Minute
	oauthTimeout = 30 * time.Second
)

var (
	errNoGrant = errors.New("the demo account is not signed in")
	errNotKept = errors.New("the demo account's refresh token could not be saved")
)

// savedGrant is the one file the demo keeps.
type savedGrant struct {
	ClientID     string `json:"client_id"`
	RefreshToken string `json:"refresh_token"`
}

// grant holds the demo account's OAuth grant. The refresh token changes on
// every use, and using an old one revokes the whole grant (oauth-v1 §4.2), so
// a new one is on disk before the access token that came with it is used.
type grant struct {
	api      string
	resource string
	redirect string
	path     string
	client   *http.Client
	log      *slog.Logger
	now      func() time.Time

	mu      sync.Mutex
	saved   savedGrant
	signIns int  // how many sign-ins this process has kept or started with
	onDisk  bool // saved is what the file holds
	access  string
	expires time.Time
	// clientID is a registration made for a sign-in that is not finished.
	clientID string
}

// openGrant reads the token file. A missing file is a demo that nobody has
// signed in yet; a folder it cannot write to is an error, found now and not
// after the first rotation.
func openGrant(cfg config, log *slog.Logger) (*grant, error) {
	g := &grant{
		api: cfg.APIOrigin, resource: cfg.MCPResource, redirect: cfg.PublicOrigin + "/demo/callback",
		path: cfg.TokenFile, client: &http.Client{Timeout: oauthTimeout}, log: log, now: time.Now,
	}
	probe, err := os.CreateTemp(filepath.Dir(g.path), ".probe-*")
	if err != nil {
		return nil, errors.New("the folder of DEMO_TOKEN_FILE cannot be written")
	}
	probe.Close()
	os.Remove(probe.Name())
	raw, err := os.ReadFile(g.path)
	if errors.Is(err, fs.ErrNotExist) {
		return g, nil
	}
	if err != nil || json.Unmarshal(raw, &g.saved) != nil || g.saved.ClientID == "" || g.saved.RefreshToken == "" {
		return nil, errors.New("DEMO_TOKEN_FILE cannot be read")
	}
	g.onDisk, g.signIns = true, 1
	return g, nil
}

func (g *grant) config(clientID string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:    clientID,
		RedirectURL: g.redirect,
		Scopes:      []string{"deploybot"},
		Endpoint: oauth2.Endpoint{
			AuthURL: g.api + "/oauth/authorize", TokenURL: g.api + "/oauth/token", AuthStyle: oauth2.AuthStyleInParams,
		},
	}
}

// signedIn reports whether there is a grant to use.
func (g *grant) signedIn() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.saved.RefreshToken != ""
}

// signIn numbers the sign-in whose grant is held, so that a new account is
// told apart from the one that was checked. It is 0 when there is no grant.
func (g *grant) signIn() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.saved.RefreshToken == "" {
		return 0
	}
	return g.signIns
}

// token returns an access token that is good for a while yet.
func (g *grant) token(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.saved.RefreshToken == "" {
		return "", errNoGrant
	}
	if !g.onDisk {
		if err := g.save(); err != nil {
			return "", err
		}
	}
	if g.access != "" && g.now().Add(tokenSlack).Before(g.expires) {
		return g.access, nil
	}
	// The server spends the old token whether or not we hear the answer, so a
	// caller that goes away does not end the request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, g.client)
	tok, err := g.config(g.saved.ClientID).TokenSource(ctx, &oauth2.Token{RefreshToken: g.saved.RefreshToken}).Token()
	if err != nil {
		var refused *oauth2.RetrieveError
		if errors.As(err, &refused) && refused.ErrorCode == "invalid_grant" {
			g.log.Error("the demo account's sign-in was revoked; the demo is closed until it signs in again at /demo/connect")
			g.forget()
			return "", errNoGrant
		}
		return "", errors.New("the demo account's token could not be renewed")
	}
	if err := g.keep(g.saved.ClientID, tok); err != nil {
		return "", err
	}
	return g.access, nil
}

// rejected drops an access token the MCP server refused, so the next call
// renews it and finds out whether the grant still stands.
func (g *grant) rejected(access string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.access == access {
		g.access = ""
	}
}

// keep stores a new pair, in memory first: when the disk is full the only good
// refresh token still lives here and the next call tries to write it again.
func (g *grant) keep(clientID string, tok *oauth2.Token) error {
	if tok.AccessToken == "" || tok.RefreshToken == "" {
		return errors.New("the token answer was not usable")
	}
	g.saved = savedGrant{ClientID: clientID, RefreshToken: tok.RefreshToken}
	g.access, g.expires, g.onDisk = tok.AccessToken, tok.Expiry, false
	return g.save()
}

func (g *grant) save() error {
	raw, err := json.Marshal(g.saved)
	if err == nil {
		err = writeAtomic(g.path, raw)
	}
	if err != nil {
		g.log.Error("the demo account's token file could not be written")
		return errNotKept
	}
	g.onDisk = true
	return nil
}

func (g *grant) forget() {
	g.saved, g.access, g.onDisk, g.clientID = savedGrant{}, "", false, ""
	if err := os.Remove(g.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		g.log.Error("the demo account's old token file could not be removed")
	}
}

// writeAtomic replaces path so that a crash leaves the old file or the new
// one, never half of one. CreateTemp makes the file 0600.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// authorizeURL starts a sign-in: where to send the browser, registering this
// app with the authorization server first when it has no registration yet.
func (g *grant) authorizeURL(ctx context.Context, state, verifier string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clientID == "" {
		id, err := g.register(ctx)
		if err != nil {
			return "", err
		}
		g.clientID = id
	}
	return g.config(g.clientID).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("resource", g.resource)), nil
}

func (g *grant) register(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]any{"client_name": clientName, "redirect_uris": []string{g.redirect}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.api+"/oauth/register", bytes.NewReader(body))
	if err != nil {
		return "", errors.New("the registration request could not be made")
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := g.client.Do(req)
	if err != nil {
		return "", errors.New("the authorization server did not answer")
	}
	defer res.Body.Close()
	var out struct {
		ClientID string `json:"client_id"`
	}
	if res.StatusCode != http.StatusCreated || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out) != nil || out.ClientID == "" {
		return "", errors.New("the authorization server refused the registration")
	}
	return out.ClientID, nil
}

// finish trades the code of a sign-in for the grant.
func (g *grant) finish(ctx context.Context, code, verifier string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.clientID == "" || g.saved.RefreshToken != "" {
		return errors.New("no sign-in is waiting")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oauthTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, oauth2.HTTPClient, g.client)
	tok, err := g.config(g.clientID).Exchange(ctx, code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", g.resource))
	if err != nil {
		return errors.New("the sign-in code was refused")
	}
	g.signIns++
	return g.keep(g.clientID, tok)
}

// revoke gives the grant back: the account that signed in is not the demo's.
func (g *grant) revoke(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	form := url.Values{"token": {g.saved.RefreshToken}, "token_type_hint": {"refresh_token"}, "client_id": {g.saved.ClientID}}
	g.forget()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.api+"/oauth/revoke", strings.NewReader(form.Encode()))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := g.client.Do(req)
	if err != nil {
		g.log.Error("the refused account's sign-in could not be revoked; remove it under Connected apps in the console")
		return
	}
	res.Body.Close()
}
