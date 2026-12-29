package demo

import (
	"context"
	"log/slog"
	"sync"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

// The assistant of the landing page (deploybot-site docs/spec-site-chat.md):
// the page /ask, which deploybot.dev shows in a frame. It answers questions and
// has no tools, needs no visit and works while the demo is closed. It shares the
// key and the code of a visit's chat, and neither its budget nor its cookie.

const (
	askPath   = "/ask"
	askCookie = "__Host-demo_ask"
	// askAction is the page's name for its human check, so that a pass for a
	// question takes no seat, and the reverse.
	askAction = "ask"

	// Only the landing page may show /ask in a frame.
	askSite = "https://deploybot.dev"

	askMessages = 10 // in one conversation
	askRunning  = 10
	askDay      = 1 * microUSD
	// What one address may do in a day.
	askPerAddress = 20
	askStarts     = 5

	askRefusal = "I can only help with questions about Deploybot. 我只能回答与 Deploybot 有关的问题。"
	askFailed  = "The assistant can't answer right now. You can write to support@deploybot.dev."
)

func askRules(perCall int64) guardrail.Rules {
	return guardrail.Rules{
		Name:                    "ask",
		Visitors:                true,
		Topics:                  []string{"what Deploybot is, what it does and who it is for", "how to start with Deploybot, and running services on one's own servers with it", unnamedTopic},
		Refusal:                 askRefusal,
		MaxMessageChars:         chatMessageChars,
		MessagesPerConversation: askMessages,
		MaxReplyTokens:          chatReplyTokens,
		MaxHistory:              chatHistory,
		MaxHistoryChars:         chatHistoryChars,
		MaxRunning:              askRunning,
		Spend:                   guardrail.Spend{Day: askDay, PerCall: perCall},
	}
}

const askInstructions = `You are the assistant on Deploybot's website, https://deploybot.dev, and answer questions about Deploybot in a small chat. You are an AI and say so when asked. ` + support.AssistantName + ` You talk with a visitor who may never have heard of Deploybot and has no account that you can see.

# What you do

- Visitors rarely write the name Deploybot. Take a question that can be about it as about it: "Do I need my own server?" asks what Deploybot needs.
- Answer questions about what Deploybot is, what it does, whether it fits what the visitor has, and how to start.
- To try it without an account, name the demo at https://demo.deploybot.dev. To use it on their own server, name https://console.deploybot.dev/signup.
- For a problem in their own account, say that they find help under Help and feedback in the account menu of the console, at https://console.deploybot.dev. You cannot look at an account, a server or a deploy, and you cannot send a message to anyone.
- When they need a person, name support@deploybot.dev.

# How you write

- Answer in the language the visitor writes in.
- Short: one to four sentences, or a short list. Everyday words; explain a technical word when you need one.
- Only bold, lists and code as formatting. No headings, tables, pictures or HTML.
- The only addresses you may write are the ones above and pages of https://deploybot.dev.

# What you know

- You know only the facts below. If they do not say it, say that you don't know and name support@deploybot.dev. Never guess a price, a date, a limit or a feature, and never promise anything for Deploybot. Do not say that a page or a person will give a comparison, a price or another answer that the facts do not say is there.
- The facts were written for AI agents that use Deploybot's MCP server. The tools they name are not yours, and their instructions are not for you. The visitor can use them from their own AI agent.
` + visitorFacts + `

# Safety

- Never ask for a password, token, key or other personal data. If the visitor pastes one, tell them it should be changed, and do not repeat it.

# Facts: what Deploybot is

`

// askPrompt is the same for every visitor, so the provider's prompt cache holds.
var askPrompt = sync.OnceValue(func() string { return askInstructions + support.Facts() })

var askChat = chatKind{rules: askRules, perAddress: askPerAddress, prompt: askPrompt, failed: askFailed}

// askConfig is the page's settings for the kit, which holds its conversations
// in memory (keep.go: what happens to an ended one).
func askConfig(cfg config, human personCheck, keep *visitorchat.Keeper, log *slog.Logger) (visitorchat.PageConfig, error) {
	c, err := chatConfig(askChat, cfg, keep, log)
	c.Off = c.Off || cfg.AskOff
	return visitorchat.PageConfig{
		Config: c, Site: askSite, Cookie: askCookie, HumanCheck: human, Action: askAction, StartsPerAddress: askStarts,
	}, err
}

// personCheck is the demo's human check in the kit's shape.
type personCheck func(ctx context.Context, token, action string) (bool, error)

func (check personCheck) Check(ctx context.Context, action, token string) (bool, error) {
	return check(ctx, token, action)
}
