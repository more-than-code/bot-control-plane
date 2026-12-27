package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func TestInstallCommandExact(t *testing.T) {
	const (
		token = "known-token-value"
		url   = "wss://api.example/agent/v1/ws"
		want  = "printf '%s' 'known-token-value' | sudo -u bot-agent bot-agent init --server 'wss://api.example/agent/v1/ws' --join-token-stdin"
	)
	if got := installCommand(url, token); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestJoinCreateInstallCommand(t *testing.T) {
	w := newWorld(t)
	const url = "wss://api.example/agent/v1/ws"
	w.srv.AgentWSURL = url
	owner := w.user("owner@ex.com", "Owner")
	project, err := w.mem.CreateProject(context.Background(), w.mem.PersonalOrg(owner.ID), owner.ID, "Proj", "proj", w.now)
	if err != nil {
		t.Fatal(err)
	}
	code, env := w.do(w.token(owner.ID), http.MethodPost, "/v1/projects/"+project.ID.String()+"/join-tokens", `{}`)
	if code != http.StatusCreated {
		t.Fatalf("status %d %#v", code, env)
	}
	payload, ok := env.Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload %T", env.Payload)
	}
	token, _ := payload["token"].(string)
	got, _ := payload["install_command"].(string)
	if token == "" || got != installCommand(url, token) {
		t.Fatalf("token %q command %q", token, got)
	}
	if got != "printf '%s' '"+token+"' | sudo -u bot-agent bot-agent init --server '"+url+"' --join-token-stdin" {
		t.Fatalf("command %q", got)
	}
}

// api-v1 v1.71: GET /v1/me carries the enrol server URL for console and
// delegated (MCP) sessions alike.
func TestMeAgentServerURL(t *testing.T) {
	w := newWorld(t)
	const url = "wss://api.example/agent/v1/ws"
	w.srv.AgentWSURL = url
	owner := w.user("owner@ex.com", "Owner")
	plain, hash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.CreateSession(context.Background(), owner.ID, hash, store.KindDelegated, w.now.Add(time.Hour), w.now); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{w.token(owner.ID), plain} {
		code, env := w.do(tok, http.MethodGet, "/v1/me", "")
		if code != http.StatusOK {
			t.Fatalf("status %d %#v", code, env)
		}
		payload, _ := env.Payload.(map[string]any)
		if got, _ := payload["agent_server_url"].(string); got != url {
			t.Fatalf("agent_server_url %q", got)
		}
	}
}

// api-v1 v1.108: GET /v1/me always carries the MCP address, empty when the
// server has none, for console and delegated (MCP) sessions alike.
func TestMeMCPURL(t *testing.T) {
	w := newWorld(t)
	owner := w.user("owner@ex.com", "Owner")
	plain, hash, err := secret.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mem.CreateSession(context.Background(), owner.ID, hash, store.KindDelegated, w.now.Add(time.Hour), w.now); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"https://mcp.example/mcp", ""} {
		w.srv.MCPURL = url
		for _, tok := range []string{w.token(owner.ID), plain} {
			code, env := w.do(tok, http.MethodGet, "/v1/me", "")
			if code != http.StatusOK {
				t.Fatalf("status %d %#v", code, env)
			}
			payload, _ := env.Payload.(map[string]any)
			if got, ok := payload["mcp_url"].(string); !ok || got != url {
				t.Fatalf("mcp_url %#v, want %q", payload["mcp_url"], url)
			}
		}
	}
}
