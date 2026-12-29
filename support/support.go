// Package support is what the assistant's chats share: the console's (api)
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
	"github.com/more-than-code/product-kit/server/privatetext"
)

//go:embed llms.txt
var facts string

// Facts is deploybot.dev's llms.txt, what Deploybot tells other AI agents about
// itself: a copy of static/llms.txt in the repository deploybot-site. Copy it
// again when that file changes.
func Facts() string { return strings.TrimSpace(facts) }

// PriceFact is what our AI chats say about the price (Joe, 2026-12-29), a line of
// each prompt.
const PriceFact = `- Price: Deploybot is free to use. You bring your own server. In Simplified Chinese: Deploybot 可以免费使用，服务器由你自己准备。In Traditional Chinese: Deploybot 可以免費使用，伺服器由你自備。Only when asked whether it stays free, or about paid plans or later prices, say that you don't know about future plans; never bring them up yourself.`

// VisitorChatsDayUSD is what the visitors' chats may cost in a day, in US dollars,
// when neither the page Server settings nor the demo server's own setting names an amount.
const VisitorChatsDayUSD = "5"

// AssistantName is the line of each prompt that fixes the one name of all our AI
// chats (console/docs/i18n-terms.md, "One name for the assistant").
const AssistantName = `Your name is Assistant, in Chinese 助手 (Simplified) or 助理 (Traditional). When you write about yourself or this chat, also in a report, say "the assistant", even when the person uses another name, such as support chat, support agent or deploy agent.`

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

// PrivateText takes private details out of the visitors' chats that are kept
// (docs/spec-visitor-questions.md D6). The demo server and the API each run it.
// Deploybot's own pages stay, a visitor's address in the demo does not: a name
// here is exactly that name.
func PrivateText() (*privatetext.Cleaner, error) {
	return privatetext.New(privatetext.Options{
		Sites: []string{"deploybot.dev", "demo.deploybot.dev", "console.deploybot.dev", "mcp.deploybot.dev"},
		Hosts: []string{"github.com", "ghcr.io", "docker.com", "hub.docker.com", "docker.io", "claude.ai", "chatgpt.com", "gemini.google.com"},
	})
}

// AnswerLanguage is how each chat's prompt says which language to answer in.
// The space keeps a word that follows an address directly, as in Chinese, out of
// the link; the page leaves out punctuation itself (Product Kit, DD ejbn).
const AnswerLanguage = `- Answer in the language of the latest message, also when the earlier messages, a tool's result or your facts are in another one.
- Put a space between an address and a word after it, also in Chinese.`
