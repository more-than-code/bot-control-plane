// Command deploybot-server runs the Deploybot API or MCP server, or the
// public demo (docs/spec-public-demo.md):
//
//	deploybot-server api [--migrate]
//	deploybot-server mcp
//	deploybot-server demo
//	deploybot-server health <url>
//	deploybot-server unprotect <organization-name>/<project-slug>
//	deploybot-server lock-settings [--remove-old-keys] <settings-file>...
//	deploybot-server relock <settings-file>...
//	deploybot-server check-secrets
//
// unprotect turns off one project's protection for an owner who lost every
// passkey (docs/spec-protected-projects.md, "Ways back in").
//
// The last three are about the server's keys (docs/spec-keys-in-kms.md): they
// lock the secrets of its settings files, lock every saved secret again with the
// recovery key, and check that the recovery key opens them all.
//
// Called as bot-api-server or bot-mcp-server (for example through a
// symlink), it runs that server with all its arguments.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/more-than-code/bot-control-plane/api"
	"github.com/more-than-code/bot-control-plane/demo"
	"github.com/more-than-code/bot-control-plane/mcp"
)

const usage = `usage: deploybot-server api [--migrate]
       deploybot-server mcp
       deploybot-server demo
       deploybot-server health http://127.0.0.1:<port>/<path>
       deploybot-server unprotect <organization-name>/<project-slug>
       deploybot-server lock-settings [--remove-old-keys] <settings-file>...
       deploybot-server relock <settings-file>...
       deploybot-server check-secrets
`

func main() {
	mode, args, code := dispatch(os.Args, os.Stderr)
	switch mode {
	case "api":
		code = api.Run(context.Background(), args)
	case "mcp":
		code = mcp.Run(context.Background(), args)
	case "demo":
		code = demo.Run(context.Background(), args, api.ConsoleFiles())
	case "health":
		code = health(args, os.Stderr)
	case "unprotect":
		code = api.Unprotect(context.Background(), args)
	case "lock-settings":
		code = api.LockSettings(context.Background(), args)
	case "relock":
		code = api.Relock(context.Background(), args)
	case "check-secrets":
		code = api.CheckSecrets(context.Background(), args)
	}
	os.Exit(code)
}

// dispatch picks the server mode from the program name or the first
// argument. An empty mode means usage was printed and code is the exit code.
func dispatch(argv []string, stderr io.Writer) (mode string, args []string, code int) {
	if len(argv) > 0 {
		switch filepath.Base(argv[0]) {
		case "bot-api-server":
			return "api", argv[1:], 0
		case "bot-mcp-server":
			return "mcp", argv[1:], 0
		}
	}
	if len(argv) < 2 {
		fmt.Fprint(stderr, usage)
		return "", nil, 2
	}
	switch argv[1] {
	case "api", "mcp", "demo", "health", "unprotect", "lock-settings", "relock", "check-secrets":
		return argv[1], argv[2:], 0
	case "-h", "--help":
		fmt.Fprint(stderr, usage)
		return "", nil, 0
	default:
		fmt.Fprint(stderr, usage)
		return "", nil, 2
	}
}
