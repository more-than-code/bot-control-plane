package demo

import (
	"context"
	"crypto/rand"
	"errors"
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
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/uistream"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// The chat of a visit (docs/spec-public-demo.md, "The chat"): the visitor asks
// about Deploybot or tells it what to do with their own seat. Product Kit's
// guardrail runs each turn under the rules below. Nothing of it is stored: a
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
	// chatCallTokens is more than the longest input of one call: the prompt
	// with its facts, the history, the message and six tool results.
	chatCallTokens = 60_000

	chatDeadline = 2 * time.Minute
	// chatHurry is how long the last words of an answer may take once its
	// conversation is over, so that a slow page gives its place back.
	chatHurry = 5 * time.Second

	chatRefusal = "I can only help with this demo and with Deploybot."
	chatFailed  = "The chat can't answer right now. The buttons still work."
)

// chatRule bounds one address over all its visits, so that nobody uses up the
// day's budget alone.
var chatRule = ratelimit.Rule{Kind: "chat-day", Window: 24 * time.Hour, Limit: 60}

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
	rules  func(perCall int64) guardrail.Rules
	rule   *ratelimit.Rule // messages of one address
	prompt func() string
	failed string
}

var visitChat = chatKind{rules: chatRules, rule: &chatRule, prompt: chatPrompt, failed: chatFailed}

type chat struct {
	chatKind
	name  string
	guard *guardrail.Guard
	turns *turns.Registry
	model func(context.Context, guardrail.Prepared) (agent.Model, error)
	tools []agent.Tool // in place of a turn's own; tests only
}

// chatParts are what a test puts in place of the parts newChat makes.
type chatParts struct {
	counts ratelimit.Store
	meter  *usage.Meter
	ask    func(context.Context, guardrail.Question) (guardrail.Answer, error)
	model  func(context.Context, guardrail.Prepared) (agent.Model, error)
	tools  []agent.Tool
}

func chatCallPrice(prices *price.Table, model string) (int64, bool) {
	return prices.Cost(model, price.Counts{CacheWrite5m: chatCallTokens, Output: chatReplyTokens}, time.Now())
}

// newChat returns nil when the chat has no key. Its error names a setting and
// holds no secret.
func newChat(kind chatKind, cfg config, parts chatParts, log *slog.Logger) (*chat, error) {
	if cfg.chatKey == "" {
		return nil, nil
	}
	prices, err := price.New(price.Claude())
	if err != nil {
		return nil, err
	}
	perCall, known := chatCallPrice(prices, cfg.ChatModel)
	if !known {
		return nil, errors.New("DEMO_CHAT_MODEL is not a model with a known price")
	}
	rules := kind.rules(perCall)
	client := support.Client(cfg.chatKey)
	if parts.counts == nil {
		parts.counts = ratelimit.NewMemStore(0)
	}
	if parts.meter == nil {
		parts.meter = &usage.Meter{Store: &spent{}, Prices: prices, Log: log}
	}
	if parts.ask == nil {
		parts.ask = support.Ask(client, cfg.ChatModel)
	}
	if parts.model == nil {
		parts.model = support.Model(client, cfg.ChatModel, rules.Refusal)
	}
	guard, err := guardrail.New(guardrail.Config{Rules: rules, Counts: parts.counts, Meter: parts.meter, Ask: parts.ask, Log: log})
	if err != nil {
		return nil, err
	}
	return &chat{chatKind: kind, name: rules.Name, guard: guard, turns: &turns.Registry{Store: hereOnly{}}, model: parts.model, tools: parts.tools}, nil
}

// hereOnly keeps no stops: the demo is one process, where the registry stops a
// running turn at once, and a stop for any other turn leaves nothing behind.
type hereOnly struct{}

func (hereOnly) RecordStop(context.Context, string, string) error { return nil }

func (hereOnly) Stopped(context.Context, string, string) (bool, error) { return false, nil }

// talk is one conversation: a visit's, or one of the page /ask. id stands for
// the visitor in the counts, so their secret stays where it is kept. end stops
// its running turn.
type talk struct {
	id       string
	started  time.Time
	over     context.Context
	end      context.CancelFunc
	mu       sync.Mutex
	messages []said
}

type said struct {
	turn string
	guardrail.Message
}

func openTalk(now time.Time) *talk {
	over, end := context.WithCancel(context.Background())
	return &talk{id: rand.Text(), started: now, over: over, end: end}
}

// talkOf is the conversation of the session's own seat, or nil.
func (p *pool) talkOf(token string) *talk {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.find(token); s != nil {
		return s.talk
	}
	return nil
}

// before is the conversation up to this question. A question that is asked
// again takes the place of the last one.
func (t *talk) before(turn, text string, retry bool) []guardrail.Message {
	t.mu.Lock()
	defer t.mu.Unlock()
	earlier := t.earlier(turn, text, retry)
	out := make([]guardrail.Message, len(earlier))
	for i, m := range earlier {
		out[i] = m.Message
	}
	return out
}

// earlier needs t.mu.
func (t *talk) earlier(turn, text string, retry bool) []said {
	if n := len(t.messages); n >= 2 {
		if last := t.messages[n-2]; last.turn == turn || retry && last.Text == text {
			return t.messages[:n-2]
		}
	}
	return t.messages
}

// keep adds a question and its answer, in place of the last ones when it was
// asked again, and forgets what no turn reads any more.
func (t *talk) keep(turn, question, answer string, retry bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.messages = append(t.earlier(turn, question, retry),
		said{turn, guardrail.Message{Role: guardrail.RoleUser, Text: question}},
		said{turn, guardrail.Message{Role: guardrail.RoleAssistant, Text: answer}})
	if more := len(t.messages) - chatHistory; more > 0 {
		t.messages = append([]said(nil), t.messages[more:]...)
	}
}

// chatTurn is POST /demo/chat, within a visit.
func (s *server) chatTurn(w http.ResponseWriter, r *http.Request) {
	token := cookie(r, sessionCookie)
	s.turn(w, r, s.chat, func() *talk { return s.pool.talkOf(token) }, func() []agent.Tool { return seatTools(s.pool, token) })
}

// turn takes one message and streams its answer. It goes on when the page
// closes.
func (s *server) turn(w http.ResponseWriter, r *http.Request, c *chat, talkOf func() *talk, toolsOf func() []agent.Tool) {
	var body struct {
		Turn  string `json:"turn_id"`
		Text  string `json:"text"`
		Retry bool   `json:"retry"`
	}
	if !readBody(w, r, &body) {
		return
	}
	if !turns.IsTurnID(body.Turn) {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return
	}
	if c == nil {
		httpx.WriteError(w, http.StatusServiceUnavailable, "chat_off", nil)
		return
	}
	t := talkOf()
	if t == nil {
		s.refuse(w, errNoAccess, 0)
		return
	}
	ok, retry, err := s.limits.Allow(r.Context(), *c.rule, clientip.Key(s.who.Addr(r)))
	if err != nil {
		s.tooMany(w, 0, err)
		return
	}
	if !ok {
		now := time.Now()
		(&guardrail.Refused{Code: guardrail.CodeMessages, ResetsAt: now.Add(retry)}).Write(w, now)
		return
	}
	history := t.before(body.Turn, body.Text, body.Retry)
	tools := c.tools
	if tools == nil {
		tools = toolsOf()
	}
	parent, end := context.WithCancelCause(context.WithoutCancel(r.Context()))
	defer end(nil)
	defer context.AfterFunc(t.over, func() {
		end(turns.ErrStopped)
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(chatHurry))
	})()
	ctx, done := c.turns.Start(parent, t.id, body.Turn)
	defer done()
	var stream *uistream.Writer
	out, err := c.guard.Run(ctx, guardrail.Turn{
		Person: t.id, Conversation: t.id, Started: t.started,
		Text: body.Text, History: history, System: c.prompt(), Tools: tools, Model: c.model,
		Open: func() *uistream.Writer {
			// An answer takes longer than the server's write timeout.
			if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(chatDeadline + 30*time.Second)); err != nil {
				s.log.Warn("a long answer may be cut off", "err", err)
			}
			stream = uistream.New(w)
			return stream
		},
		Options: agent.Options{
			Deadline: chatDeadline, MessageID: body.Turn, ErrorText: c.failed,
			OnToolPanic: func(tool string, _ any, _ []byte) { s.log.Error("panic in a chat tool", "tool", tool) },
		},
		CallSite: c.name, Action: "chat_turn", RunKey: body.Turn,
	})
	var limit *guardrail.Refused
	switch {
	case errors.As(err, &limit):
		limit.Write(w, time.Now())
		return
	case err != nil:
		s.log.Error("a chat turn could not start", "chat", c.name, "why", support.ErrorKind(err))
		httpx.WriteError(w, http.StatusServiceUnavailable, "chat_failed", nil)
		return
	case out.Err != nil:
		s.log.Error("a chat answer failed", "chat", c.name, "why", support.ErrorKind(out.Err))
	}
	if out.End != guardrail.EndRefused { // the model never reads a question off its topics
		t.keep(body.Turn, out.Text, stream.Text(), body.Retry)
	}
}

// chatStop is POST /demo/chat/{turn}/stop. It answers the same for a turn that
// has ended or never was.
func (s *server) chatStop(w http.ResponseWriter, r *http.Request) {
	s.stopTurn(w, r, s.chat, s.pool.talkOf(cookie(r, sessionCookie)))
}

func (s *server) stopTurn(w http.ResponseWriter, r *http.Request, c *chat, t *talk) {
	if c == nil || t == nil {
		s.refuse(w, errNoAccess, 0)
		return
	}
	if _, err := c.turns.Stop(r.Context(), t.id, r.PathValue("turn")); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", nil)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct{}{})
}

// spent is what the chat's model calls cost, in memory: the demo has no
// database. A restart starts the day's budget again; the monthly limit of the
// key's own Claude Console workspace holds either way.
type spent struct {
	mu   sync.Mutex
	rows []cost
}

type cost struct {
	account, plan string
	micro         int64
	at            time.Time
}

// spentKeep is longer than any window the guardrail asks a visitors' chat about.
const spentKeep = 48 * time.Hour

func (s *spent) Record(_ context.Context, r usage.Row) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := 0
	for old < len(s.rows) && r.At.Sub(s.rows[old].at) > spentKeep {
		old++
	}
	s.rows = append(s.rows[old:], cost{r.Account, r.Plan, r.CostMicroUSD, r.At})
	return nil
}

func (s *spent) SpentSince(_ context.Context, account string, since time.Time) (int64, error) {
	return s.sum(since, func(c cost) bool { return c.account == account }), nil
}

func (s *spent) GroupSpentSince(_ context.Context, plan string, since time.Time) (int64, error) {
	return s.sum(since, func(c cost) bool { return c.plan == plan }), nil
}

func (s *spent) sum(since time.Time, of func(cost) bool) (total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.rows {
		if of(c) && !c.at.Before(since) {
			total += c.micro
		}
	}
	return total
}
