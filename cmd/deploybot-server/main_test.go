package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestDispatch(t *testing.T) {
	tests := []struct {
		name      string
		argv      []string
		mode      string
		args      []string
		code      int
		wantUsage bool
	}{
		{name: "api", argv: []string{"deploybot-server", "api"}, mode: "api", args: []string{}},
		{name: "api migrate", argv: []string{"/usr/local/bin/deploybot-server", "api", "--migrate"}, mode: "api", args: []string{"--migrate"}},
		{name: "mcp", argv: []string{"deploybot-server", "mcp"}, mode: "mcp", args: []string{}},
		{name: "demo", argv: []string{"deploybot-server", "demo"}, mode: "demo", args: []string{}},
		{name: "health", argv: []string{"deploybot-server", "health", "http://127.0.0.1:8090/healthz"}, mode: "health", args: []string{"http://127.0.0.1:8090/healthz"}},
		{name: "unprotect", argv: []string{"deploybot-server", "unprotect", "acme/shop"}, mode: "unprotect", args: []string{"acme/shop"}},
		{name: "lock-settings", argv: []string{"deploybot-server", "lock-settings", "--remove-old-keys", "a.env"}, mode: "lock-settings", args: []string{"--remove-old-keys", "a.env"}},
		{name: "relock", argv: []string{"deploybot-server", "relock", "a.env", "b.env"}, mode: "relock", args: []string{"a.env", "b.env"}},
		{name: "check-secrets", argv: []string{"deploybot-server", "check-secrets"}, mode: "check-secrets", args: []string{}},
		{name: "argv0 unprotect is the API's", argv: []string{"bot-api-server", "unprotect", "acme/shop"}, mode: "api", args: []string{"unprotect", "acme/shop"}},
		{name: "argv0 api", argv: []string{"/opt/deploybot/bin/bot-api-server", "--migrate"}, mode: "api", args: []string{"--migrate"}},
		{name: "argv0 api no args", argv: []string{"bot-api-server"}, mode: "api", args: []string{}},
		{name: "argv0 mcp", argv: []string{"./bot-mcp-server"}, mode: "mcp", args: []string{}},
		{name: "argv0 api keeps api word", argv: []string{"bot-api-server", "mcp"}, mode: "api", args: []string{"mcp"}},
		{name: "missing", argv: []string{"deploybot-server"}, code: 2, wantUsage: true},
		{name: "empty argv", argv: nil, code: 2, wantUsage: true},
		{name: "unknown", argv: []string{"deploybot-server", "web"}, code: 2, wantUsage: true},
		{name: "flag first", argv: []string{"deploybot-server", "--migrate"}, code: 2, wantUsage: true},
		{name: "help", argv: []string{"deploybot-server", "--help"}, code: 0, wantUsage: true},
		{name: "short help", argv: []string{"deploybot-server", "-h"}, code: 0, wantUsage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			mode, args, code := dispatch(tt.argv, &stderr)
			if mode != tt.mode || code != tt.code {
				t.Fatalf("mode=%q code=%d, want mode=%q code=%d", mode, code, tt.mode, tt.code)
			}
			if tt.mode != "" && !slices.Equal(args, tt.args) {
				t.Fatalf("args=%q, want %q", args, tt.args)
			}
			gotUsage := strings.Contains(stderr.String(), "usage: deploybot-server")
			if gotUsage != tt.wantUsage {
				t.Fatalf("usage printed=%v, want %v (stderr %q)", gotUsage, tt.wantUsage, stderr.String())
			}
		})
	}
}
