package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/api"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/auth"
	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/testuser"
)

func TestDeviceHTTPStatuses(t *testing.T) {
	mem := memstore.New()
	apiSrv := deviceServer(t, mem, "https://accounts.google.com")
	srv := httptest.NewServer(apiSrv.Handler())
	defer srv.Close()
	start := func(name string) (string, string) {
		t.Helper()
		res, err := http.Post(srv.URL+"/v1/auth/device/code", "application/json", bytes.NewReader([]byte(`{"client_name":"`+name+`"}`)))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body struct {
			Code    string `json:"code"`
			Payload struct {
				DeviceCode string `json:"device_code"`
				UserCode   string `json:"user_code"`
			} `json:"payload"`
		}
		if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusOK || body.Code != "ok" || body.Payload.DeviceCode == "" {
			t.Fatalf("start %s: %d %#v", name, res.StatusCode, body)
		}
		return body.Payload.DeviceCode, body.Payload.UserCode
	}
	postToken := func(device string) (int, string) {
		t.Helper()
		res, err := http.Post(srv.URL+"/v1/auth/device/token", "application/json", bytes.NewReader([]byte(`{"device_code":"`+device+`"}`)))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var env struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, env.Code
	}
	device, _ := start("cli")
	status, kind := postToken(device)
	if status != http.StatusBadRequest || kind != "authorization_pending" {
		t.Fatalf("pending %d %s", status, kind)
	}
	status, kind = postToken(device)
	if status != http.StatusBadRequest || kind != "slow_down" {
		t.Fatalf("slow_down %d %s", status, kind)
	}
	status, kind = postToken("missing-device-code")
	if status != http.StatusBadRequest || kind != "expired_token" {
		t.Fatalf("expired %d %s", status, kind)
	}
	deniedCode, userCode := start("cli-denied")
	user, err := testuser.Google(context.Background(), mem, testuser.Person{
		Subject: "sub", Email: "a@b.c", Name: "A", At: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := apiSrv.Auth.DenyDevice(context.Background(), userCode, user.ID); err != nil {
		t.Fatal(err)
	}
	status, kind = postToken(deniedCode)
	if status != http.StatusBadRequest || kind != "access_denied" {
		t.Fatalf("denied %d %s", status, kind)
	}
}

func TestDeviceIPLimit(t *testing.T) {
	mem := memstore.New()
	h := deviceServer(t, mem, "https://accounts.google.com").Handler()
	for i := 0; i < 10; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/device/code", bytes.NewReader([]byte(`{"client_name":"cli"}`)))
		req.RemoteAddr = "203.0.113.8:1234"
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/device/code", bytes.NewReader([]byte(`{"client_name":"cli"}`)))
	req.RemoteAddr = "203.0.113.8:9999"
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || !bytes.Contains(rec.Body.Bytes(), []byte(`"code":"slow_down"`)) {
		t.Fatalf("limit %d %s", rec.Code, rec.Body.String())
	}
	if mem.DeviceCount() != 10 {
		t.Fatalf("devices %d", mem.DeviceCount())
	}
}

func TestDeviceTokenIPLimit(t *testing.T) {
	h := deviceServer(t, memstore.New(), "https://accounts.google.com").Handler()
	post := func(addr, forwarded, code string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/device/token", bytes.NewReader([]byte(`{"device_code":"`+code+`"}`)))
		req.RemoteAddr = addr
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		h.ServeHTTP(rec, req)
		var env struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return rec.Code, env.Code
	}
	for i := 0; i < 30; i++ {
		status, kind := post("203.0.113.8:1000", fmt.Sprintf("198.51.100.%d", i%20), "unknown-code")
		if status != http.StatusBadRequest || kind != "expired_token" {
			t.Fatalf("poll %d: %d %s", i, status, kind)
		}
	}
	status, kind := post("203.0.113.8:1001", "198.51.100.99", "unknown-code")
	if status != http.StatusTooManyRequests || kind != "slow_down" {
		t.Fatalf("over limit: %d %s", status, kind)
	}
	status, kind = post("203.0.113.9:1000", "203.0.113.8", "unknown-code")
	if status != http.StatusBadRequest || kind != "expired_token" {
		t.Fatalf("other peer: %d %s", status, kind)
	}
}

func TestDeviceTokenTrustedProxy(t *testing.T) {
	srv := deviceServer(t, memstore.New(), "https://accounts.google.com")
	srv.TrustedProxy = "203.0.113.8"
	h := srv.Handler()
	post := func(addr, forwarded string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/device/token", bytes.NewReader([]byte(`{"device_code":"unknown-code"}`)))
		req.RemoteAddr = addr
		req.Header.Set("X-Forwarded-For", forwarded)
		h.ServeHTTP(rec, req)
		var env struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		return rec.Code, env.Code
	}
	for i := 0; i < 30; i++ {
		status, kind := post("203.0.113.8:1000", "1.2.3.4, 198.51.100.9")
		if status != http.StatusBadRequest || kind != "expired_token" {
			t.Fatalf("client %d: %d %s", i, status, kind)
		}
	}
	status, kind := post("203.0.113.8:1000", "198.51.100.9")
	if status != http.StatusTooManyRequests || kind != "slow_down" {
		t.Fatalf("same client: %d %s", status, kind)
	}
	status, kind = post("203.0.113.8:1000", "1.2.3.4, 198.51.100.10")
	if status != http.StatusBadRequest || kind != "expired_token" {
		t.Fatalf("other client: %d %s", status, kind)
	}
	status, kind = post("198.51.100.50:9", "198.51.100.9")
	if status != http.StatusBadRequest || kind != "expired_token" {
		t.Fatalf("untrusted peer: %d %s", status, kind)
	}
}

type httpEnv struct {
	Code    string `json:"code"`
	Payload any    `json:"payload"`
}

func apiCall(t *testing.T, h http.Handler, method, path, body string) (int, httpEnv) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = bytes.NewReader([]byte(body))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, rdr)
	h.ServeHTTP(rec, req)
	var env httpEnv
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %d %s: %v", rec.Code, rec.Body.String(), err)
	}
	return rec.Code, env
}

func newAPI(t *testing.T, mem *memstore.Mem, cfg config.Config, now func() time.Time) *api.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &api.Server{
		Store:      mem,
		Auth:       auth.New(mem, cfg, now),
		Audit:      audit.Writer{Store: mem, Log: log, Now: now},
		AgentWSURL: cfg.AgentWSURL,
		Log:        log,
		Now:        now,
	}
}

func deviceServer(t *testing.T, mem *memstore.Mem, issuer string) *api.Server {
	t.Helper()
	return newAPI(t, mem, config.Config{
		GoogleClientID:        "dummy-google-client-id",
		GoogleClientSecret:    "dummy-google-client-secret",
		GoogleIssuer:          issuer,
		OAuthRedirectURIs:     []string{"http://127.0.0.1/callback"},
		DeviceVerificationURI: "http://127.0.0.1/device",
		AgentWSURL:            "ws://127.0.0.1/agent/v1/ws",
	}, nil)
}
