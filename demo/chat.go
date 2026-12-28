package demo

import (
	"fmt"
	"log/slog"
	"net/http"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/clientip"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

// The chat of a visit (docs/spec-public-demo.md, "The chat"): the visitor asks
// about Deploybot or tells it what to do with their own seat. Product Kit's
// visitorchat runs it, under the rules below. Nothing of it is stored: a
// conversation lives in memory with the seat and goes with it.

const (
	microUSD = 1_000_000

	chatMessages     = 20 // in one visit
	chatMessageChars = 500
	chatReplyTokens  = 600
	chatToolCalls    = 6
	chatToolChars    = 4000
	chatHistory      = 20
	chatHistoryChars = 12_000
	chatRunning      = seatCount
	chatDay          = 2 * microUSD
	// chatPerAddress bounds one address over all its visits of a day, so that
	// nobody uses up the day's budget alone.
	chatPerAddress = 60
	// chatCallTokens is more than the longest input of one call: the prompt
	// with its facts, the history, the message and six tool results.
	chatCallTokens = 60_000

	chatRefusal = "I can only help with this demo and with Deploybot."
	chatFailed  = "The chat can't answer right now. The buttons still work."
)

// chatRules are Deploybot's rules for the kit's guardrail. perCall is the price
// of the dearest model call.
func chatRules(perCall int64) guardrail.Rules {
	return guardrail.Rules{
		Name:                    "demo",
		Visitors:                true,
		Topics:                  []string{"deploying and running services with Deploybot, and what Deploybot is", "what the visitor sees and does in this demo of Deploybot: its app, versions, buttons, status and log"},
		Refusal:                 chatRefusal,
		Tools:                   chatToolNames(),
		MaxToolCalls:            chatToolCalls,
		MaxToolChars:            chatToolChars,
		MaxMessageChars:         chatMessageChars,
		MessagesPerConversation: chatMessages,
		MaxReplyTokens:          chatReplyTokens,
		MaxHistory:              chatHistory,
		MaxHistoryChars:         chatHistoryChars,
		MaxRunning:              chatRunning,
		Spend:                   guardrail.Spend{Day: chatDay, PerCall: perCall},
	}
}

// chatKind is what one of the demo's two chats is made of: the one of a visit,
// and the one of the page /ask (ask.go). Each has its own rules and budget.
type chatKind struct {
	rules      func(perCall int64) guardrail.Rules
	perAddress int // messages of one address in a day
	prompt     func() string
	failed     string
}

var visitChat = chatKind{rules: chatRules, perAddress: chatPerAddress, prompt: chatPrompt, failed: chatFailed}

// chatConfig is one chat's settings for the kit. Without the chat's key it is
// off. The key goes into the model's client and nowhere else.
func chatConfig(kind chatKind, cfg config, log *slog.Logger) (visitorchat.Config, error) {
	perCall, err := visitorchat.CallPrice(nil, cfg.ChatModel, chatCallTokens, chatReplyTokens)
	if err != nil {
		return visitorchat.Config{}, fmt.Errorf("DEMO_CHAT_MODEL: %w", err)
	}
	rules, client := kind.rules(perCall), support.Client(cfg.chatKey)
	return visitorchat.Config{
		Off:         cfg.chatKey == "",
		Rules:       rules,
		System:      kind.prompt(),
		Failed:      kind.failed,
		Model:       anthropic.TurnModel(client, cfg.ChatModel, rules.Refusal),
		Ask:         anthropic.TopicCheck(client, cfg.ChatModel),
		ErrorStatus: anthropic.ErrorStatus,
		Origin:      cfg.PublicOrigin,
		Header:      csrfHeader,
		Client:      clientip.Resolver{Trusted: cfg.Proxies},
		PerAddress:  kind.perAddress,
		Log:         log,
	}, nil
}

// newChats makes the chat of a visit and the one of the page /ask.
func newChats(cfg config, human personCheck, log *slog.Logger) (*visitorchat.Chat, *visitorchat.Page, error) {
	visit, err := chatConfig(visitChat, cfg, log)
	if err != nil {
		return nil, nil, err
	}
	chat, err := visitorchat.New(visit)
	if err != nil {
		return nil, nil, err
	}
	questions, err := askConfig(cfg, human, log)
	if err != nil {
		return nil, nil, err
	}
	asks, err := visitorchat.NewPage(questions)
	return chat, asks, err
}

// talkOf is the conversation of the session's own seat, or nil.
func (p *pool) talkOf(token string) *visitorchat.Conversation {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.find(token); s != nil {
		return s.talk
	}
	return nil
}

// chatTurn is POST /demo/chat, within a visit.
func (s *server) chatTurn(w http.ResponseWriter, r *http.Request) {
	token := cookie(r, sessionCookie)
	s.chat.Turn(w, r, s.pool.talkOf(token), s.tools(token))
}

// chatStop is POST /demo/chat/{turn}/stop. It answers the same for a turn that
// has ended or never was.
func (s *server) chatStop(w http.ResponseWriter, r *http.Request) {
	s.chat.Stop(w, r, s.pool.talkOf(cookie(r, sessionCookie)))
}
