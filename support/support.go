// Package support is what the support agent's chats share: the console's (api)
// and the public demo's (demo). Each brings its own rules, tools, prompt and key.
package support

import (
	"context"
	_ "embed"
	"errors"
	"strings"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
)

//go:embed llms.txt
var facts string

// Facts is deploybot.dev's llms.txt, what Deploybot tells other AI agents about
// itself: a copy of static/llms.txt in the repository deploybot-site. Copy it
// again when that file changes.
func Facts() string { return strings.TrimSpace(facts) }

// Client calls Anthropic's own address with this key, whatever the environment
// says.
func Client(key string) sdk.Client {
	return sdk.NewClient(option.WithoutEnvironmentDefaults(), option.WithAPIKey(key))
}

// ErrorKind is what may be logged of a failed model call: the provider's
// status, never its message, which can hold what the person wrote.
func ErrorKind(err error) any {
	if status := anthropic.ErrorStatus(err); status != 0 {
		return status
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	return "other"
}
