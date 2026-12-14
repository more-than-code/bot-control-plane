package changelog

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// agentSecretRE is a copy of bot-agent internal/agent/redact secretRE, which
// the agent applies to every container log line it returns (entry logs and
// the deploy log tail). The server runs as a Deploybot container, so a log
// message where a secret-looking word is followed by a space and another
// word loses that word to [REDACTED], and in JSON output the closing quote
// with it (DD k2h2).
var agentSecretRE = regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*(?:authorization|api[_-]?key|password|passwd|token|secret|credential)[A-Za-z0-9_.-]*)(\s*[=:]\s*|\s+)(bearer\s+)?("[^"]*"|'[^']*'|\S+)`)

// logCallRE finds a log call whose message is a string literal.
var logCallRE = regexp.MustCompile(`\.(?:Info|Warn|Error|Debug)\("([^"\\]*)"`)

// TestLogMessagesSurviveAgentRedaction keeps the server's fixed log messages
// readable after the agent's redaction: only values are redacted, never a
// status message that names a token, secret or credential.
func TestLogMessagesSurviveAgentRedaction(t *testing.T) {
	for _, dir := range []string{"api", "mcp", "cmd"} {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, m := range logCallRE.FindAllStringSubmatch(string(src), -1) {
				// JSON output closes the message with a quote; text output with a space.
				for _, line := range []string{`"msg":"` + m[1] + `","k":"v"}`, `msg="` + m[1] + `" k=v`} {
					if agentSecretRE.MatchString(line) {
						t.Errorf("%s: log message %q is cut by the agent's redaction", path, m[1])
						break
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
