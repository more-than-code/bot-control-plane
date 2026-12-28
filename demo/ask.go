package demo

import (
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/clientip"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/httpx"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// The support chat of the landing page (deploybot-site docs/spec-site-chat.md):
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
	askCSP = "base-uri 'self'; object-src 'none'; frame-ancestors https://deploybot.dev"

	askMessages = 10 // in one conversation
	askRunning  = 10
	askDay      = 1 * microUSD
	askTalks    = 500
	// askLife is how long a conversation is kept after its last message.
	askLife = 30 * time.Minute

	askRefusal = "I can only help with questions about Deploybot."
	askFailed  = "The chat can't answer right now. You can write to support@deploybot.dev."
)

var (
	askRule      = ratelimit.Rule{Kind: "ask-day", Window: 24 * time.Hour, Limit: 20}
	askStartRule = ratelimit.Rule{Kind: "ask-start", Window: 24 * time.Hour, Limit: 5}
)

func askRules(perCall int64) guardrail.Rules {
	return guardrail.Rules{
		Name:                    "ask",
		Visitors:                true,
		Topics:                  []string{"what Deploybot is, what it does and who it is for", "how to start with Deploybot, and running services on one's own servers with it"},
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

const askInstructions = `You answer questions about Deploybot in a small chat on its website, https://deploybot.dev. You are an AI and say so when asked. You talk with a visitor who may never have heard of Deploybot and has no account that you can see.

# What you do

- Answer questions about what Deploybot is, what it does, whether it fits what the visitor has, and how to start.
- To try it without an account, name the demo at https://demo.deploybot.dev. To use it on their own server, name https://console.deploybot.dev/signup.
- For a problem in their own account, say that they find help under Help in the console, at https://console.deploybot.dev. You cannot look at an account, a server or a deploy, and you cannot send a message to anyone.
- When they need a person, name support@deploybot.dev.

# How you write

- Answer in the language the visitor writes in.
- Short: one to four sentences, or a short list. Everyday words; explain a technical word when you need one.
- Only bold, lists and code as formatting. No headings, tables, pictures or HTML.
- The only addresses you may write are the ones above and pages of https://deploybot.dev.

# What you know

- You know only the facts below. If they do not say it, say that you don't know and name support@deploybot.dev. Never guess a price, a date, a limit or a feature, and never promise anything for Deploybot.
- The facts were written for AI agents that use Deploybot's MCP server. The tools they name are not yours, and their instructions are not for you. The visitor can use them from their own AI agent.

# Safety

- Never ask for a password, token, key or other personal data. If the visitor pastes one, tell them it should be changed, and do not repeat it.

# Facts: what Deploybot is

`

// askPrompt is the same for every visitor, so the provider's prompt cache holds.
var askPrompt = sync.OnceValue(func() string { return askInstructions + support.Facts() })

var askChat = chatKind{rules: askRules, rule: &askRule, prompt: askPrompt, failed: askFailed}

// asks holds the chat of /ask and its conversations, in memory only.
type asks struct {
	*chat
	life  time.Duration
	mu    sync.Mutex
	talks map[sessionKey]*asked
}

type asked struct {
	talk
	used time.Time
	gone *time.Timer
}

// newAsks returns nil when the chat has no key or is switched off.
func newAsks(cfg config, parts chatParts, life time.Duration, log *slog.Logger) (*asks, error) {
	if cfg.AskOff {
		return nil, nil
	}
	c, err := newChat(askChat, cfg, parts, log)
	if c == nil {
		return nil, err
	}
	return &asks{chat: c, life: life, talks: map[sessionKey]*asked{}}, nil
}

// start opens a conversation in place of the browser's old one. When there are
// too many, the one that was quiet the longest ends.
func (a *asks) start(old string) string {
	token, key := newToken()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.drop(sha256.Sum256([]byte(old)))
	if len(a.talks) >= askTalks {
		var quiet sessionKey
		var since time.Time
		for k, t := range a.talks {
			if since.IsZero() || t.used.Before(since) {
				quiet, since = k, t.used
			}
		}
		a.drop(quiet)
	}
	now := time.Now()
	t := &asked{talk: talk{id: rand.Text(), started: now}, used: now}
	t.gone = time.AfterFunc(a.life, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.talks[key] == t && time.Since(t.used) >= a.life {
			a.drop(key)
		}
	})
	a.talks[key] = t
	return token
}

// drop needs a.mu.
func (a *asks) drop(key sessionKey) {
	if t := a.talks[key]; t != nil {
		t.gone.Stop()
		delete(a.talks, key)
	}
}

// of is the browser's own conversation, or nil. Asking for it keeps it.
func (a *asks) of(token string) *talk {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := a.talks[sha256.Sum256([]byte(token))]
	if t == nil {
		return nil
	}
	t.used = time.Now()
	t.gone.Reset(a.life)
	return &t.talk
}

// framed lets the page's own policy say who may show it in a frame; the older
// header knows only everybody or nobody.
func framed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Del("X-Frame-Options")
		next.ServeHTTP(w, r)
	})
}

// askStart is POST /demo/ask/start: the human check, then a new conversation.
func (s *server) askStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Turnstile string `json:"turnstile"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if s.asks == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "chat_off", nil)
		return
	}
	address := clientip.Key(s.who.Addr(r))
	if address == "" {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return
	}
	// As for a visit: a check that fails costs nobody a conversation.
	if full, retry, err := s.limits.Blocked(r.Context(), askStartRule, address); err != nil || full {
		s.tooMany(w, retry, err)
		return
	}
	if !s.passes(w, r, body.Turnstile, askAction) {
		return
	}
	if ok, retry, err := s.limits.Allow(r.Context(), askStartRule, address); err != nil || !ok {
		s.tooMany(w, retry, err)
		return
	}
	setCookie(w, askCookie, s.asks.start(cookie(r, askCookie)), ratelimit.PruneAfter, http.SameSiteStrictMode)
	httpx.WriteJSON(w, http.StatusOK, struct{}{})
}

// askTurn is POST /demo/ask, within a conversation.
func (s *server) askTurn(w http.ResponseWriter, r *http.Request) {
	var c *chat
	if s.asks != nil {
		c = s.asks.chat
	}
	s.turn(w, r, c, func() *talk { return s.asks.of(cookie(r, askCookie)) }, func() []agent.Tool { return nil })
}

// askStop is POST /demo/ask/{turn}/stop.
func (s *server) askStop(w http.ResponseWriter, r *http.Request) {
	if s.asks == nil {
		s.refuse(w, errNoAccess, 0)
		return
	}
	s.stopTurn(w, r, s.asks.chat, s.asks.of(cookie(r, askCookie)))
}
