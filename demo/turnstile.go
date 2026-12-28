package demo

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	turnstileURL    = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	turnstileAction = "demo"
	maxHumanToken   = 2048
)

// turnstile asks Cloudflare whether a visitor's check passed.
type turnstile struct {
	url    string
	secret string
	host   string
	client *http.Client
}

func newTurnstile(cfg config) *turnstile {
	u, _ := url.Parse(cfg.PublicOrigin)
	return &turnstile{url: turnstileURL, secret: cfg.turnstileKey, host: u.Hostname(), client: &http.Client{Timeout: 10 * time.Second}}
}

// human reports whether token is a fresh pass of this page's own widget for action. An
// error means Cloudflare could not be asked; nobody gets in then. The
// visitor's address is not sent.
func (t *turnstile) human(ctx context.Context, token, action string) (bool, error) {
	if token == "" || len(token) > maxHumanToken {
		return false, nil
	}
	form := url.Values{"secret": {t.secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("turnstile request failed")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := t.client.Do(req)
	if err != nil {
		return false, errors.New("turnstile did not answer")
	}
	defer res.Body.Close()
	var out struct {
		Success  bool   `json:"success"`
		Hostname string `json:"hostname"`
		Action   string `json:"action"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out) != nil {
		return false, errors.New("turnstile answer was not usable")
	}
	return out.Success && strings.EqualFold(out.Hostname, t.host) && out.Action == action, nil
}
