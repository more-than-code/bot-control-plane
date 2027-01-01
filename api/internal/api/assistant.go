package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/agent"
	"github.com/more-than-code/product-kit/server/feedback"
	"github.com/more-than-code/product-kit/server/guardrail"
	"github.com/more-than-code/product-kit/server/llm/anthropic"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/turns"
	"github.com/more-than-code/product-kit/server/uistream"
	"github.com/more-than-code/product-kit/server/usage"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// The assistant (api-v1 v1.116, docs/spec-support-agent.md, step 2).
// Product Kit's guardrail runs each turn under the rules below; this file is
// what Deploybot decides: who may ask, the limits and what is kept.

const (
	microUSD = 1_000_000

	assistantMessageChars = 2000
	assistantReplyTokens  = 1000
	assistantToolCalls    = 8
	assistantToolChars    = 6000 // a result with log lines has limits of its own
	assistantHistory      = 20
	assistantHistoryChars = 16_000
	// assistantCallTokens is more than the longest input of one call: the
	// prompt with its facts, the history, the message and eight tool results, two
	// of them with log lines.
	assistantCallTokens = 100_000

	assistantDeadline  = 2 * time.Minute
	assistantSaveTime  = 10 * time.Second
	assistantTitle     = 80
	assistantChatList  = 50
	assistantViewLimit = 100
	assistantKeep      = 30 * 24 * time.Hour
	assistantKeepStops = 24 * time.Hour
	assistantKeepUsage = 90 * 24 * time.Hour

	msgAssistantOff     = "the assistant is not available"
	assistantFailedText = "The assistant can't answer right now. Try again later, or send a report from Help and feedback."
	assistantRefusal    = "I can only help with using Deploybot."
)

// assistantRefusals are assistantRefusal for a person who writes in Chinese.
var assistantRefusals = map[string]string{
	"zh-Hans": "我只能回答与使用 Deploybot 有关的问题。",
	"zh-Hant": "我只能回答與使用 Deploybot 有關的問題。",
}

// assistantStopRule bounds the stop button, whose every use writes a row.
var assistantStopRule = ratelimit.Rule{Kind: "assistant-stop", Window: time.Hour, Limit: 60}

// AssistantLimits are what the assistant may cost and how much it does. The
// kit's guard keeps a copy, so a change is passed on (LimitsChanged). How many
// changes a person may have prepared is read when one is (roomForAction).
type AssistantLimits struct {
	// Day is BOT_ASSISTANT_DAY_BUDGET_USD, over all people, in micro-USD.
	Day int64
	// PersonMessages is BOT_ASSISTANT_PERSON_DAY_MESSAGES; 0 is no count.
	PersonMessages int
	// PersonDay is BOT_ASSISTANT_PERSON_DAY_USD and Person30Days is
	// BOT_ASSISTANT_PERSON_30_DAYS_USD, in micro-USD.
	PersonDay    int64
	Person30Days int64
	// Running is BOT_ASSISTANT_RUNNING, over all people.
	Running int
}

// AssistantLimitsOf reads them from the settings.
func AssistantLimitsOf(v settings.Values) AssistantLimits {
	return AssistantLimits{Day: limits.USD(v, limits.AssistantDay), PersonMessages: limits.Count(v, limits.AssistantPersonMessages),
		PersonDay: limits.USD(v, limits.AssistantPersonDay), Person30Days: limits.USD(v, limits.AssistantPerson30Days),
		Running: limits.Count(v, limits.AssistantRunning)}
}

// guard is the limits as the kit's guard takes them, all of them: one left out
// would be no limit. A third of the day is kept for people with a project.
func (l AssistantLimits) guard() guardrail.Limits {
	return guardrail.Limits{Day: l.Day, KeepForTrusted: l.Day / 3, PersonDay: l.PersonDay, Person30Days: l.Person30Days,
		MessagesPerDay: l.PersonMessages, MaxRunning: l.Running}
}

// LimitsChanged passes changed limits on to the assistant, which counts with
// them from the next message. Package limits allows no value that the guard
// would refuse; should one come, the old limits stay in use.
func (s *Server) LimitsChanged(v settings.Values) {
	if v.Choice(limits.Relays) == limits.RelaysNobody {
		s.stopRelays()
	}
	if s.Assistant == nil {
		return
	}
	if err := s.Assistant.guard.SetLimits(AssistantLimitsOf(v).guard()); err != nil {
		s.logger().Error("the assistant keeps its old limits", "err", err)
	}
}

// AssistantOptions are the settings of the assistant.
type AssistantOptions struct {
	// APIKey is BOT_ASSISTANT_API_KEY. It goes into the model client only.
	APIKey string
	// Model is BOT_ASSISTANT_MODEL.
	Model  string
	Limits AssistantLimits
	// OpenToAll is BOT_ASSISTANT_TRIAL=off. Without it only the server's owner
	// has the agent.
	OpenToAll bool
	// Actions is BOT_ASSISTANT_ACTIONS on the host: off, owner, on, or "" for
	// the value saved in the console.
	Actions string
	Log     *slog.Logger
	Now     func() time.Time

	// Tests put these in place of the parts made here.
	counts ratelimit.Store
	meter  *usage.Meter
	model  func(context.Context, guardrail.Prepared) (agent.Model, error)
	tools  []agent.Tool
	ask    func(context.Context, guardrail.Question) (guardrail.Answer, error)
}

// Assistant is the console's assistant. A nil one is a server without its key.
type Assistant struct {
	guard *guardrail.Guard
	turns *turns.Registry
	model func(context.Context, guardrail.Prepared) (agent.Model, error)
	// tools stand in for the tools of a turn. Tests only.
	tools     []agent.Tool
	stops     lazyLimiter
	openToAll bool
	actions   string
	// ask makes the weekly summary of what visitors ask (visitor_summary.go).
	ask   func(context.Context, guardrail.Question) (guardrail.Answer, error)
	meter *usage.Meter
}

// assistantGroup is the name the assistant's costs are counted under.
const assistantGroup = "support"

func assistantRules(o AssistantLimits, perCall int64) guardrail.Rules {
	l := o.guard()
	return guardrail.Rules{
		Name:            assistantGroup,
		Topics:          []string{"using Deploybot, and what it is, needs and can do, also when the person does not name it", "finding out what is wrong with the person's own hosts, projects, services and deploys on Deploybot, their log lines included", "deploying, rolling back, restarting, stopping or running the person's own services, and changing their version, settings, web addresses and health checks", "setting up projects, domains, servers, database backups, restores and moves, and copying volumes to another host", "finding or opening a page of the console, the documentation or Deploybot's website", "reporting a problem or an idea about Deploybot", support.BasicsTopic, support.FeatureTopic()},
		Refusal:         assistantRefusal,
		Refusals:        assistantRefusals,
		Tools:           assistantToolNames(),
		MaxToolCalls:    assistantToolCalls,
		MaxToolChars:    assistantLogChars + assistantLogHead,
		MaxMessageChars: assistantMessageChars,
		MessagesPerDay:  l.MessagesPerDay,
		MaxReplyTokens:  assistantReplyTokens,
		MaxHistory:      assistantHistory,
		MaxHistoryChars: assistantHistoryChars,
		MaxRunning:      l.MaxRunning,
		Spend: guardrail.Spend{
			Day: l.Day, KeepForTrusted: l.KeepForTrusted, PersonDay: l.PersonDay, Person30Days: l.Person30Days, PerCall: perCall,
		},
	}
}

// AssistantAnswerCost is the most one answer of model may cost, in micro-USD.
func AssistantAnswerCost(model string, now time.Time) (int64, error) {
	prices, err := price.New(price.Claude())
	if err != nil {
		return 0, err
	}
	cost, known := prices.Cost(model, price.Counts{CacheWrite5m: assistantCallTokens, Output: assistantReplyTokens}, now)
	if !known {
		return 0, errors.New("BOT_ASSISTANT_MODEL is not a model with a known price")
	}
	return cost, nil
}

// NewAssistant wires the kit's guard and model over the store. Its error names
// a setting and holds no secret.
func NewAssistant(o AssistantOptions, st store.AssistantStore) (*Assistant, error) {
	prices, err := price.New(price.Claude())
	if err != nil {
		return nil, err
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	perCall, err := AssistantAnswerCost(o.Model, now())
	if err != nil {
		return nil, err
	}
	if perCall > min(o.Limits.PersonDay, o.Limits.Person30Days) {
		return nil, errors.New("one call of BOT_ASSISTANT_MODEL costs more than BOT_ASSISTANT_PERSON_DAY_USD or BOT_ASSISTANT_PERSON_30_DAYS_USD allows")
	}
	if o.counts == nil {
		o.counts = ratelimit.NewMemStore(0)
	}
	if o.meter == nil {
		o.meter = &usage.Meter{Store: st.AIUsage(), Prices: prices, Log: o.Log, Now: now}
	}
	guard, err := guardrail.New(guardrail.Config{Rules: assistantRules(o.Limits, perCall), Counts: o.counts, Meter: o.meter, Log: o.Log, Now: now})
	if err != nil {
		return nil, err
	}
	a := &Assistant{guard: guard, ask: o.ask, meter: o.meter, openToAll: o.OpenToAll, actions: o.Actions, model: o.model, tools: o.tools, turns: &turns.Registry{Store: st.AssistantStops(), OnError: func(error) {
		o.Log.Error("could not read whether an assistant turn was stopped")
	}}}
	if a.model == nil {
		// Nothing comes from the environment: only this key and this address.
		a.model = anthropic.TurnModel(support.Client(o.APIKey), o.Model, assistantRefusal)
	}
	if a.ask == nil {
		a.ask = anthropic.TopicCheck(support.Client(o.APIKey), visitorSummaryModel)
	}
	return a, nil
}

// SupportKeyCheck asks Anthropic whether a key can use model, with no message.
func SupportKeyCheck(model string) func(context.Context, string) error {
	return func(ctx context.Context, key string) error {
		return anthropic.CheckKey(ctx, support.Client(key), model)
	}
}

// assistantFor says whether this person gets the agent: it is on, they own the
// server while it is on trial, and their email address is confirmed (D16). A
// failed read is no.
func (s *Server) assistantFor(ctx context.Context, p principal) bool {
	if s.Assistant == nil {
		return false
	}
	if !s.Assistant.openToAll {
		if is, err := s.serverOwner().Is(ctx, p.User.ID.String()); err != nil || !is {
			return false
		}
	}
	ok, err := s.Store.EmailConfirmed(ctx, p.User.ID)
	return err == nil && ok
}

type assistantTurnBody struct {
	TurnID string `json:"turn_id"`
	Text   string `json:"text"`
	// ActionID, in place of Text, asks for the turn that follows the end of an
	// action (assistant_follow_up.go).
	ActionID string `json:"action_id"`
	// Retry asks the last question again: its first answer is replaced.
	Retry bool `json:"retry"`
	// Page is the address of the page the person is on, without the origin.
	Page string `json:"page"`
}

// handleAssistantTurn is POST /v1/assistant/chats/{id}/turns: one message and
// its streamed answer. The turn does not end when the page closes.
func (s *Server) handleAssistantTurn(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	chatID, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	var body assistantTurnBody
	if !decodeJSON(w, r, &body) {
		return
	}
	turnID, err := uuid.Parse(body.TurnID)
	if err != nil || !turns.IsTurnID(body.TurnID) {
		writeCode(w, "bad_request", "invalid turn_id")
		return
	}
	if !s.assistantFor(r.Context(), p) {
		writeCode(w, "forbidden", msgAssistantOff)
		return
	}
	// The raw length counts, and a marker put in for a secret may not push a
	// message over it.
	if utf8.RuneCountInString(body.Text) <= assistantMessageChars {
		body.Text = clipText(redactReport(body.Text), assistantMessageChars)
	}
	t := &assistantTurn{s: s, p: p, chat: chatID, id: turnID, page: body.Page, at: s.now().UTC()}
	if body.ActionID != "" {
		if body.Text != "" {
			writeCode(w, "bad_request", "send text or action_id, not both")
			return
		}
		if t.followUp, err = s.endedAction(r.Context(), p, chatID, body.ActionID); err != nil {
			s.fail(w, err)
			return
		}
	}
	if t.followUp == nil {
		t.typed = append(t.typed, body.Text)
	}
	history, err := t.history(r.Context(), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	t.mayPrepare = s.mayPrepare(r.Context(), p)
	if t.nothingToAdd() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	trusted, err := s.assistantTrusted(r.Context(), p.User.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx, done := s.Assistant.turns.Start(context.WithoutCancel(r.Context()), p.User.ID.String(), turnID.String())
	defer done()
	tools := s.Assistant.tools
	if tools == nil {
		tools = t.tools()
	}
	out, err := s.Assistant.guard.Run(ctx, guardrail.Turn{
		Person: p.User.ID.String(), Trusted: trusted, Text: body.Text, FollowUp: t.note(), History: history,
		System: assistantPrompt(t.mayPrepare), Tools: tools,
		Model: func(ctx context.Context, prep guardrail.Prepared) (agent.Model, error) {
			if err := t.begin(ctx, prep.Text); err != nil {
				return nil, err
			}
			model, err := s.Assistant.model(ctx, prep)
			if err != nil {
				return nil, err
			}
			return cleanModel{Model: model, turn: t}, nil
		},
		Open: func() *uistream.Writer {
			t.out = uistream.New(w)
			return t.out
		},
		Options: agent.Options{
			Deadline: assistantDeadline, MessageID: turnID.String(), ErrorText: assistantFailedText,
			OnToolPanic: func(tool string, _ any, _ []byte) { s.logger().Error("panic in an assistant tool", "tool", tool) },
		},
		CallSite: "assistant", Action: "chat_turn", RunKey: turnID.String(),
	})
	if err != nil {
		s.refuseAssistant(w, err)
		return
	}
	if out.Err != nil {
		s.logger().Error("the assistant's answer failed", "why", support.ErrorKind(out.Err))
	}
	if t.begun {
		t.save(ctx, out)
	}
}

// begin runs once every limit has passed, so that a refused message leaves no
// chat, and a refused follow-up can be asked for again.
func (t *assistantTurn) begin(ctx context.Context, text string) error {
	var err error
	switch {
	case t.followUp == nil:
		err = t.s.Store.StartAssistantChat(ctx, t.p.User.ID, t.chat, assistantChatTitle(text), t.at)
	case t.replaces == uuid.Nil:
		err = t.s.Store.FollowUpAssistantAction(ctx, t.p.User.ID, t.followUp.ID, t.at)
	}
	t.begun = err == nil
	return err
}

// refuseAssistant answers a turn that did not start.
func (s *Server) refuseAssistant(w http.ResponseWriter, err error) {
	var limit *guardrail.Refused
	if !errors.As(err, &limit) {
		s.fail(w, err)
		return
	}
	var payload any
	if !limit.ResetsAt.IsZero() {
		w.Header().Set("Retry-After", ratelimit.RetryAfter(limit.ResetsAt.Sub(s.now())))
		payload = map[string]string{"resets_at": limit.ResetsAt.UTC().Format(time.RFC3339)}
	}
	write(w, limit.Status(), limit.Code, strings.ReplaceAll(limit.Code, "_", " "), payload)
}

// assistantTrusted is whether the turn may use the part of the day's budget
// kept for people who have a project, or a host in an organization of theirs.
func (s *Server) assistantTrusted(ctx context.Context, userID uuid.UUID) (bool, error) {
	projects, err := s.Store.ListAllProjects(ctx, userID)
	if err != nil || len(projects) > 0 {
		return err == nil, err
	}
	orgs, err := s.Store.ListUserOrgs(ctx, userID)
	if err != nil {
		return false, err
	}
	for _, o := range orgs {
		if !store.OrgAdmin(o.Role) {
			continue
		}
		hosts, _, err := s.Store.ListOrgHosts(ctx, o.ID, 1, nil)
		if err != nil || len(hosts) > 0 {
			return err == nil, err
		}
	}
	return false, nil
}

// assistantTurn is one running turn.
type assistantTurn struct {
	s        *Server
	p        principal
	chat, id uuid.UUID
	replaces uuid.UUID
	page     string
	at       time.Time
	out      *uistream.Writer
	// logReads counts the turn's log reads, and forms are the saved secrets of
	// the entries it read. A turn's tools run one after another.
	logReads int
	forms    []secretForm
	// mayPrepare says that the turn has the tools that prepare a change, and
	// prepared that one card is on the screen.
	mayPrepare, prepared bool
	// followUp is the action whose end this turn tells of, and inRow how many
	// such turns came since the person last typed.
	followUp *store.AssistantAction
	inRow    int
	begun    bool
	// typed is what the person typed in this chat, as far back as the model reads.
	typed []string
	// links are the pages this turn's buttons open, and reported says that its
	// report card is on the screen: each is shown once.
	links    []string
	reported bool
}

// history is the chat so far from the store, without the turn this one asks
// again.
func (t *assistantTurn) history(ctx context.Context, body assistantTurnBody) ([]guardrail.Message, error) {
	_, stored, err := t.s.Store.GetAssistantChat(ctx, t.p.User.ID, t.chat, assistantHistory+2)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if n := len(stored); n > 0 {
		last := stored[n-1].TurnID
		for _, m := range stored {
			if m.TurnID == last && m.Role == store.AssistantRoleUser && t.asksAgain(m, body) {
				t.replaces = last
			}
		}
	}
	actions, err := t.s.chatActions(ctx, t.p.User.ID, t.chat)
	if err != nil {
		return nil, err
	}
	var out []guardrail.Message
	for _, m := range stored {
		if m.TurnID != t.replaces {
			switch {
			case m.Role == store.AssistantRoleAgent:
				m.Text = t.s.actionNotes(m.Text, actions)
			case m.FollowUp != nil:
				m.Role = guardrail.RoleNote
				t.inRow++
			default:
				t.inRow = 0
				t.typed = append(t.typed, m.Text)
			}
			out = append(out, guardrail.Message{Role: m.Role, Text: m.Text})
		}
	}
	return out, nil
}

// save keeps the question and its answer. The person may have stopped the turn
// or closed the page; both keep what was written.
func (t *assistantTurn) save(ctx context.Context, out guardrail.Outcome) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantSaveTime)
	defer cancel()
	asked := store.AssistantMessage{TurnID: t.id, Role: store.AssistantRoleUser, Text: out.Text, Parts: json.RawMessage("[]"), CreatedAt: t.at}
	if t.followUp != nil {
		asked.FollowUp = &t.followUp.ID // the page shows nothing for it
	} else {
		asked.Parts, _ = json.Marshal([]uiPart{{Type: "text", Text: out.Text}})
	}
	parts, text := t.parts(t.out.Chunks())
	err := t.s.Store.SaveAssistantTurn(ctx, t.p.User.ID, t.chat, t.replaces, []store.AssistantMessage{
		asked,
		{TurnID: t.id, Role: store.AssistantRoleAgent, Text: text, Parts: parts, Ended: out.End, CreatedAt: t.s.now().UTC()},
	})
	// Not found: the person deleted the chat meanwhile, and nothing is kept.
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		t.s.logger().Error("could not keep an assistant turn")
	}
}

func assistantChatTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return clipText(strings.TrimSpace(line), assistantTitle)
}

// uiPart is a message part as the AI SDK's page reads it.
type uiPart struct {
	Type       string          `json:"type"`
	Text       string          `json:"text,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	State      string          `json:"state,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Output     any             `json:"output,omitempty"`
}

// parts is what is kept of an answer: its text without secrets, and its cards.
// What the agent looked up is not kept. text is the answer as a later turn
// gives it to the model, with a note for each card.
func (t *assistantTurn) parts(chunks []any) (parts json.RawMessage, text string) {
	list := []uiPart{}
	var said []string
	names := map[string]string{}
	var open strings.Builder
	flush := func() {
		if text := strings.TrimSpace(t.clean(open.String())); text != "" {
			list = append(list, uiPart{Type: "text", Text: text})
			said = append(said, text)
		}
		open.Reset()
	}
	for _, c := range chunks {
		switch c := c.(type) {
		case uistream.Delta:
			if c.Type == "text-delta" {
				open.WriteString(c.Delta)
			}
		case uistream.Part:
			if c.Type == "text-end" {
				flush()
			}
		case uistream.ToolInputAvailable:
			names[c.ToolCallID] = c.ToolName
		case uistream.ToolOutputAvailable:
			if card, note := t.card(names[c.ToolCallID], c.Output); card != nil {
				flush()
				list = append(list, uiPart{Type: "tool-" + names[c.ToolCallID], ToolCallID: c.ToolCallID, State: "output-available", Input: json.RawMessage("{}"), Output: card})
				said = append(said, note)
			}
		}
	}
	flush() // a stopped answer has no end mark
	raw, err := json.Marshal(list)
	if err != nil {
		return json.RawMessage("[]"), strings.Join(said, "\n\n")
	}
	return raw, strings.Join(said, "\n\n")
}

// card is a tool's result when the page shows it as a card, with the
// note a later turn reads in its place.
func (t *assistantTurn) card(tool string, output any) (card any, note string) {
	raw, err := json.Marshal(output)
	if err != nil {
		return nil, ""
	}
	switch tool {
	case feedback.ToolPropose:
		var got feedback.Proposal
		if json.Unmarshal(raw, &got) != nil || got.Report == nil {
			return nil, ""
		}
		got.Report.Title, got.Report.Details = t.clean(got.Report.Title), t.clean(got.Report.Details)
		return got, "[A report card was shown: " + got.Report.Title + "]"
	case toolLinkPage:
		var got pageLink
		if json.Unmarshal(raw, &got) != nil || got.Href == "" {
			return nil, ""
		}
		got.Name = cleanText(got.Name)
		return got, "[A button to the page " + got.Page + " was shown]"
	}
	if isPrepareTool(tool) {
		var got assistantActionView
		if json.Unmarshal(raw, &got) != nil || got.ID == uuid.Nil {
			return nil, ""
		}
		// What it says comes from the action itself, each time (withActions).
		return map[string]string{"id": got.ID.String()}, actionNote(got.ID)
	}
	return nil, ""
}

// cleanText is text as the database may hold it: no secret in a known shape,
// and no NUL, which jsonb refuses.
func cleanText(s string) string { return redactReport(strings.ReplaceAll(s, "\x00", "")) }

// handleAssistantStop is POST /v1/assistant/turns/{id}/stop. It answers the
// same for a turn that has ended or never was.
func (s *Server) handleAssistantStop(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if s.Assistant == nil {
		writeCode(w, "forbidden", msgAssistantOff)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.Assistant.stops, assistantStopRule, p.User.ID.String()); !ok {
		w.Header().Set("Retry-After", ratelimit.RetryAfter(wait))
		writeCode(w, "rate_limited", "")
		return
	}
	if _, err := s.Assistant.turns.Stop(r.Context(), p.User.ID.String(), id.String()); err != nil {
		if errors.Is(err, turns.ErrBadTurnID) {
			writeCode(w, "bad_request", "invalid id")
			return
		}
		s.fail(w, err)
		return
	}
	writeOK(w, http.StatusOK, nil)
}

type assistantChatView struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type assistantMessageView struct {
	ID    string          `json:"id"`
	Role  string          `json:"role"`
	Parts json.RawMessage `json:"parts"`
	Ended string          `json:"ended,omitempty"`
	// FollowUp marks a question that the person did not type, by its action.
	FollowUp  *uuid.UUID `json:"follow_up,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

func assistantChatOf(c store.AssistantChat) assistantChatView {
	return assistantChatView{ID: c.ID, Title: c.Title, CreatedAt: c.CreatedAt.UTC(), UpdatedAt: c.UpdatedAt.UTC()}
}

// handleAssistantChats is GET /v1/assistant/chats: the caller's own chats. It
// and the next two work with the agent off too, so a person can still read and
// delete what is kept.
func (s *Server) handleAssistantChats(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	chats, err := s.Store.ListAssistantChats(r.Context(), p.User.ID, assistantChatList)
	if err != nil {
		s.fail(w, err)
		return
	}
	items := make([]assistantChatView, len(chats))
	for i, c := range chats {
		items[i] = assistantChatOf(c)
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items})
}

// handleAssistantChat is GET /v1/assistant/chats/{id}.
func (s *Server) handleAssistantChat(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	chat, stored, err := s.Store.GetAssistantChat(r.Context(), p.User.ID, id, assistantViewLimit)
	if err != nil {
		s.fail(w, err)
		return
	}
	actions, err := s.chatActions(r.Context(), p.User.ID, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	messages := make([]assistantMessageView, len(stored))
	for i, m := range stored {
		m.Parts = s.withActions(r.Context(), m.Parts, actions)
		messages[i] = assistantMessageView{ID: m.TurnID.String() + "-" + m.Role, Role: m.Role, Parts: m.Parts, Ended: m.Ended, FollowUp: m.FollowUp, CreatedAt: m.CreatedAt.UTC()}
	}
	writeOK(w, http.StatusOK, map[string]any{"chat": assistantChatOf(chat), "messages": messages})
}

// handleAssistantChatDelete is DELETE /v1/assistant/chats/{id}.
func (s *Server) handleAssistantChatDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return
	}
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	if err := s.Store.DeleteAssistantChat(r.Context(), p.User.ID, id); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{Action: audit.ActionAssistantChatDelete, Detail: map[string]any{"chat": id.String()}})
	writeOK(w, http.StatusOK, nil)
}

// SweepAssistant deletes what is past its time: messages after 30 days (D17),
// stop marks after one, the cost records after 90.
func (s *Server) SweepAssistant(ctx context.Context) {
	now := s.now()
	if err := s.Store.PruneAssistant(ctx, now.Add(-assistantKeep), now.Add(-assistantKeepStops), now.Add(-assistantKeepUsage)); err != nil {
		s.logger().Error("assistant sweep failed")
	}
}
