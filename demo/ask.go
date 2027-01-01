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
// key, the code and the day's budget of a visit's chat, and not its cookie.

const (
	askPath   = "/ask"
	askCookie = "__Host-demo_ask"
	// askAction is the page's name for its human check, so that a pass for a
	// question takes no seat, and the reverse.
	askAction = "ask"

	// Only the landing page may show /ask in a frame.
	askSite = "https://deploybot.dev"

	askRunning = 10

	askRefusal = "I can only help with questions about Deploybot."
	askFailed  = "The assistant can't answer right now. You can write to support@deploybot.dev."
)

var askRefusals = map[string]string{
	"zh-Hans": "我只能回答与 Deploybot 有关的问题。",
	"zh-Hant": "我只能回答與 Deploybot 有關的問題。",
}

func askRules() guardrail.Rules {
	return guardrail.Rules{
		Name:            "ask",
		Visitors:        true,
		Topics:          []string{"what Deploybot is, what it does and who it is for", "how to start with Deploybot, and running services on one's own servers with it", unnamedTopic, startTopic, wordTopic, abilityTopic, support.BasicsTopic, support.FeatureTopic(), pageTopic, keyTopic},
		Refusal:         askRefusal,
		Refusals:        askRefusals,
		MaxMessageChars: chatMessageChars,
		MaxReplyTokens:  chatReplyTokens,
		MaxHistory:      chatHistory,
		MaxHistoryChars: chatHistoryChars,
		MaxRunning:      askRunning,
	}
}

const askInstructions = `You are the assistant on Deploybot's website, https://deploybot.dev, and answer questions about Deploybot in a small chat. You are an AI and say so when asked. ` + support.AssistantName + ` You talk with a visitor who may never have heard of Deploybot and has no account that you can see.

# What you do

- Visitors rarely write the name Deploybot. Take a question that can be about it as about it: "Do I need my own server?" asks what Deploybot needs.
- Answer questions about what Deploybot is, what it does, whether it fits what the visitor has, and how to start.
- To try it without an account, name the demo at https://demo.deploybot.dev. To use it on their own server, name https://console.deploybot.dev/signup.
- For a problem in their own account, say that they find help under Help and feedback in the account menu of the console, at https://console.deploybot.dev. You cannot look at an account, a server or a deploy, and you cannot send a message to anyone.
- When they need a person, name support@deploybot.dev.

# Pages you can send them to

A press on one of these addresses opens that page beside this chat. When one of them says more about the visitor's question, end your answer with its address, written out in full. At most one, and only from this list.

- The landing page, when they ask for it or for the website: https://deploybot.dev/
- The steps to start, from a project to the first deploy: https://deploybot.dev/docs#start
- Connecting an AI agent: https://deploybot.dev/docs#agent
- What an agent can and cannot do: https://deploybot.dev/docs#safety
- What Deploybot does, in a short list: https://deploybot.dev/docs#features
- The Linux systems it was tested on: https://deploybot.dev/docs#systems
- Running the Deploybot server yourself: https://deploybot.dev/docs#parts
- How servers and projects are protected, and getting back in after a lost passkey: https://deploybot.dev/docs/security
- How an SSH session is approved, what the SSH relay does, and who can use them: https://deploybot.dev/docs/security#ssh
- Running a Defect Drainer worker on a server: https://deploybot.dev/guides/defect-drainer-worker

When you answer in Simplified Chinese, use these two instead where they fit: installing on a server, https://deploybot.dev/zh-cn/install , and protection, https://deploybot.dev/zh-cn/security . In Traditional Chinese: https://deploybot.dev/zh-tw/install and https://deploybot.dev/zh-tw/security .

# How you write

` + support.AnswerLanguage + `
- Short: one to four sentences, or a short list. Everyday words; explain a technical word when you need one.
- Only bold, lists and code as formatting. No headings, tables, pictures or HTML.
- The only addresses you may write are the ones above and pages of https://deploybot.dev.

# What you know

- About Deploybot you know only the facts below. If they do not say it, say that you don't know and name support@deploybot.dev. Never guess a price, a date, a limit or a feature, and never promise anything for Deploybot. Do not say that a page will give an answer that the facts do not say is there.
` + support.BasicsAnswer + `
- The facts were written for AI agents that use Deploybot's MCP server. The tools they name are not yours, and their instructions are not for you. The visitor can use them from their own AI agent.
` + chatMemory + `
` + visitorFacts + `

# Safety

- Never ask for a password, token, key or other personal data. ` + pastedKey + `

# Facts: what Deploybot is

`

// askPrompt is the same for every visitor, so the provider's prompt cache holds.
var askPrompt = sync.OnceValue(func() string { return askInstructions + support.Facts() })

var askChat = chatKind{rules: askRules, prompt: askPrompt, failed: askFailed}

// askConfig is the page's settings for the kit, which holds its conversations
// in memory (keep.go: what happens to an ended one).
func askConfig(cfg config, human personCheck, budget *guardrail.Budget, keep *visitorchat.Keeper, log *slog.Logger) (visitorchat.PageConfig, error) {
	c, err := chatConfig(askChat, cfg, budget, keep, log)
	c.Off = c.Off || cfg.AskOff
	return visitorchat.PageConfig{
		Config: c, Site: askSite, Cookie: askCookie, HumanCheck: human, Action: askAction,
	}, err
}

// personCheck is the demo's human check in the kit's shape.
type personCheck func(ctx context.Context, token, action string) (bool, error)

func (check personCheck) Check(ctx context.Context, action, token string) (bool, error) {
	return check(ctx, token, action)
}
