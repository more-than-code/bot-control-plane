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
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/guardrail"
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

// Model makes the model of each turn from what passed the guardrail. refusal is
// the chat's own line for a question the model declines.
func Model(client sdk.Client, id, refusal string) func(context.Context, guardrail.Prepared) (agent.Model, error) {
	return func(_ context.Context, p guardrail.Prepared) (agent.Model, error) {
		m := &anthropic.Model{
			Client: client, ModelID: id, System: p.System, Effort: sdk.OutputConfigEffortLow, MaxTokens: p.MaxTokens, RefusalText: refusal,
		}
		for _, h := range p.History {
			block := sdk.NewTextBlock(h.Text)
			if h.Role == guardrail.RoleAssistant {
				m.Messages = append(m.Messages, sdk.NewAssistantMessage(block))
			} else {
				m.Messages = append(m.Messages, sdk.NewUserMessage(block))
			}
		}
		m.Messages = append(m.Messages, sdk.NewUserMessage(sdk.NewTextBlock(p.Text)))
		return m, nil
	}
}

// Ask makes the topic check's model call (guardrail.Config.Ask) with model id.
func Ask(client sdk.Client, id string) func(context.Context, guardrail.Question) (guardrail.Answer, error) {
	return func(ctx context.Context, q guardrail.Question) (guardrail.Answer, error) {
		m := &anthropic.Model{
			Client: client, ModelID: id, System: q.System, Effort: sdk.OutputConfigEffortLow, MaxTokens: q.MaxTokens,
			Messages: []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock(q.Text))},
		}
		r, err := m.Call(ctx, nil)
		return guardrail.Answer{Text: r.Text, Model: r.Model, Usage: r.Usage, Refused: r.Refused, CutOff: r.CutOff, Bytes: r.Bytes}, err
	}
}

// ErrorKind is what may be logged of a failed model call: the provider's
// status, never its message, which can hold what the person wrote.
func ErrorKind(err error) any {
	var api *sdk.Error
	if errors.As(err, &api) {
		return api.StatusCode
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline"
	}
	return "other"
}
