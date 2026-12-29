package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/token"
	"github.com/more-than-code/product-kit/server/visitorchat"
)

// What visitors ask (api-v1 v1.133, docs/spec-visitor-questions.md). The demo
// server hands over ended chats with a key that can do nothing else; the
// server's owner reads and deletes them. What is in them was written by
// strangers: it is data, for a person and for an agent.

const (
	visitorKeyPrefix = "dbvc_"

	visitorKeepDays     = 30
	visitorKeepSummary  = 365
	visitorBody         = 512 << 10
	visitorPage         = 20
	visitorMaxWords     = 10
	visitorWordsChars   = 200
	visitorSummariesMax = 60

	purposeVisitorKeyMake     = "visitor key make"
	purposeVisitorKeyRemove   = "visitor key remove"
	purposeVisitorChatsDelete = "visitor chats delete"
	msgVisitorStepUp          = "confirm with your passkey"

	dateLayout = "2006-01-02"
)

var (
	visitorLimits = store.VisitorLimits{PerDay: 500, Chats: 5000, Bytes: 100 << 20}
	visitorRule   = ratelimit.Rule{Kind: "visitor-chats", Window: time.Hour, Limit: 600}

	// visitorChatNames are the chats the demo server has (demo/ask.go, demo/chat.go).
	visitorChatNames = []string{"ask", "demo"}
	visitorEnds      = []string{visitorchat.KeptAnswered, visitorchat.KeptRefused, visitorchat.KeptStopped, visitorchat.KeptFailed}
	visitorIDPattern = regexp.MustCompile(`^[A-Z0-9]{16,64}$`)

	visitorCleaner = must(support.PrivateText())
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// today is the current day in UTC, as its midnight.
func (s *Server) today() time.Time { return s.now().UTC().Truncate(24 * time.Hour) }

// visitorKey is the hash of the demo server's key. A caller without the
// current one gets 404, as with keeping off.
func (s *Server) visitorKey(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !token.WellFormed(key, visitorKeyPrefix) {
		s.handleNotFound(w, r)
		return nil, false
	}
	hash := token.Hash(key)
	is, err := s.Store.VisitorKeyIs(r.Context(), hash)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	if !is {
		s.handleNotFound(w, r)
	}
	return hash, is
}

// handleVisitorChatsOpen is GET /v1/visitor-chats/open: whether chats are kept.
func (s *Server) handleVisitorChatsOpen(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.visitorKey(w, r); ok {
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleVisitorChatSave is POST /v1/visitor-chats: one ended chat, saved once
// by its id.
func (s *Server) handleVisitorChatSave(w http.ResponseWriter, r *http.Request) {
	hash, ok := s.visitorKey(w, r)
	if !ok {
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.visitorLimits, visitorRule, "all"); !ok {
		w.Header().Set("Retry-After", ratelimit.RetryAfter(wait))
		writeCode(w, "rate_limited", "rate limited")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, visitorBody)
	var kept visitorchat.Kept
	if !decodeJSON(w, r, &kept) {
		return
	}
	chat := store.VisitorChat{ID: kept.ID, Chat: kept.Chat, Language: kept.Language, Day: s.today(), Dropped: kept.Dropped}
	for _, t := range kept.Turns {
		chat.Turns = append(chat.Turns, visitorchat.KeptTurn{Question: visitorCleaner.Clean(t.Question), Answer: visitorCleaner.Clean(t.Answer), End: t.End})
	}
	if !validVisitorChat(chat) {
		writeCode(w, "bad_request", "invalid chat")
		return
	}
	switch err := s.Store.SaveVisitorChat(r.Context(), hash, chat, visitorLimits); {
	case errors.Is(err, store.ErrNotFound): // the key went meanwhile
		s.handleNotFound(w, r)
	case errors.Is(err, store.ErrConflict):
		s.logger().Warn("a visitor's chat was not kept: the limit is reached")
		writeCode(w, "conflict", "the limit is reached")
	case err != nil:
		s.fail(w, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func validVisitorChat(c store.VisitorChat) bool {
	if !visitorIDPattern.MatchString(c.ID) || !slices.Contains(visitorChatNames, c.Chat) || !slices.Contains(append([]string{""}, store.Languages...), c.Language) ||
		c.Dropped < 0 || c.Dropped > 1_000_000 || len(c.Turns) == 0 || len(c.Turns) > visitorchat.MaxKeptQuestions || c.Size() > visitorchat.MaxKeptBytes {
		return false
	}
	return !slices.ContainsFunc(c.Turns, func(t visitorchat.KeptTurn) bool {
		return t.Question == "" || !slices.Contains(visitorEnds, t.End)
	})
}

// visitorOwner is the server's owner in the console; anyone else gets 404.
func (s *Server) visitorOwner(w http.ResponseWriter, r *http.Request) (principal, bool) {
	p, ok := s.require(w, r)
	if !ok || !s.requireServerOwner(w, r, p) {
		return p, false
	}
	if err := authz.Authorize(r.Context(), p.User.ID, uuid.Nil, authz.CapSession); err != nil {
		s.deny(w, r, p, nil, nil, nil, "", err)
		return p, false
	}
	return p, true
}

// visitorOwnerStep is visitorOwner with a fresh passkey answer for purpose.
func (s *Server) visitorOwnerStep(w http.ResponseWriter, r *http.Request, purpose string) (principal, bool) {
	p, ok := s.visitorOwner(w, r)
	if !ok {
		return p, false
	}
	credential, ok := credentialBody(w, r)
	return p, ok && s.finishPrompt(w, r, p, purpose, credential, msgVisitorStepUp)
}

type visitorChatView struct {
	ID       string                 `json:"id"`
	Chat     string                 `json:"chat"`
	Language string                 `json:"language"`
	Day      string                 `json:"day"`
	Turns    []visitorchat.KeptTurn `json:"turns"`
}

// handleVisitorChatSearch is POST /v1/visitor-chats/search. It is a POST so
// that the words are in no address and no log.
func (s *Server) handleVisitorChatSearch(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.visitorOwner(w, r); !ok {
		return
	}
	var body struct {
		Chat   string `json:"chat"`
		Day    string `json:"day"`
		Words  string `json:"words"`
		Cursor string `json:"cursor"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	q := store.VisitorSearch{Chat: body.Chat, Words: strings.Fields(body.Words), Limit: visitorPage + 1}
	if body.Chat != "" && !slices.Contains(visitorChatNames, body.Chat) {
		writeCode(w, "bad_request", "unknown chat")
		return
	}
	if len(body.Words) > visitorWordsChars*4 || len(q.Words) > visitorMaxWords || strings.ContainsFunc(body.Words, func(c rune) bool { return unicode.IsControl(c) && !unicode.IsSpace(c) }) {
		writeCode(w, "bad_request", "search for at most 10 words")
		return
	}
	if body.Day != "" {
		day, err := time.Parse(dateLayout, body.Day)
		if err != nil {
			writeCode(w, "bad_request", "invalid day")
			return
		}
		q.Day = &day
	}
	if body.Cursor != "" {
		after, err := decodeCursor(body.Cursor)
		if err != nil || !visitorIDPattern.MatchString(after.ID) {
			writeCode(w, "bad_request", "invalid cursor")
			return
		}
		q.After = after
	}
	chats, err := s.Store.SearchVisitorChats(r.Context(), q)
	if err != nil {
		s.fail(w, err)
		return
	}
	var next *store.Cursor
	if len(chats) > visitorPage {
		chats = chats[:visitorPage]
		last := chats[visitorPage-1]
		next = &store.Cursor{At: last.Day, ID: last.ID}
	}
	views := []visitorChatView{}
	for _, c := range chats {
		views = append(views, visitorChatView{ID: c.ID, Chat: c.Chat, Language: c.Language, Day: c.Day.Format(dateLayout), Turns: c.Turns})
	}
	writeList(w, views, next)
}

// handleVisitorChatDelete is DELETE /v1/visitor-chats/{id}.
func (s *Server) handleVisitorChatDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.visitorOwner(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !visitorIDPattern.MatchString(id) {
		s.handleNotFound(w, r)
		return
	}
	if err := s.Store.DeleteVisitorChat(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionVisitorChatDelete})
	w.WriteHeader(http.StatusNoContent)
}

// handleVisitorChatsDelete is DELETE /v1/visitor-chats: every chat and summary.
func (s *Server) handleVisitorChatsDelete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.visitorOwnerStep(w, r, purposeVisitorChatsDelete)
	if !ok {
		return
	}
	if err := s.Store.DeleteVisitorChats(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionVisitorChatsDelete})
	w.WriteHeader(http.StatusNoContent)
}

type visitorSummaryView struct {
	// Week is the number a person names the summary by.
	Week     int             `json:"week"`
	From     string          `json:"from"`
	To       string          `json:"to"`
	MailedAt *time.Time      `json:"mailed_at"`
	Result   json.RawMessage `json:"result"`
}

// handleVisitorSummaries is GET /v1/visitor-chats/summaries, newest first.
func (s *Server) handleVisitorSummaries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.visitorOwner(w, r); !ok {
		return
	}
	rows, err := s.Store.ListVisitorSummaries(r.Context(), visitorSummariesMax)
	if err != nil {
		s.fail(w, err)
		return
	}
	views := []visitorSummaryView{}
	for _, v := range rows {
		if v.Result == nil {
			v.Result = json.RawMessage("null")
		}
		views = append(views, visitorSummaryView{
			Week: visitorWeekNumber(v.Week), From: v.Week.Format(dateLayout), To: v.Week.AddDate(0, 0, 6).Format(dateLayout), MailedAt: v.MailedAt, Result: v.Result,
		})
	}
	writeOK(w, http.StatusOK, map[string]any{"items": views})
}

// handleVisitorKeyGet is GET /v1/visitor-chats/key: whether chats are kept, how
// many there are and the day of the last.
func (s *Server) handleVisitorKeyGet(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.visitorOwner(w, r); !ok {
		return
	}
	made, err := s.Store.VisitorKeyMade(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	chats, last, err := s.Store.VisitorChatTotals(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"made_at": made, "chats": chats, "last_day": nil}
	if last != nil {
		out["last_day"] = last.Format(dateLayout)
	}
	writeOK(w, http.StatusOK, out)
}

// handleVisitorKeyMake is POST /v1/visitor-chats/key: a new key, shown once. The
// one before ends.
func (s *Server) handleVisitorKeyMake(w http.ResponseWriter, r *http.Request) {
	p, ok := s.visitorOwnerStep(w, r, purposeVisitorKeyMake)
	if !ok {
		return
	}
	key, hash := token.NewHashed(visitorKeyPrefix)
	at := s.now()
	if err := s.Store.SetVisitorKey(r.Context(), hash, at); err != nil {
		s.fail(w, err)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionVisitorKeyMake})
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, http.StatusCreated, map[string]any{"key": key, "made_at": at})
}

// handleVisitorKeyRemove is DELETE /v1/visitor-chats/key: no chat is kept from
// here on.
func (s *Server) handleVisitorKeyRemove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.visitorOwnerStep(w, r, purposeVisitorKeyRemove)
	if !ok {
		return
	}
	had, err := s.Store.RemoveVisitorKey(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if had {
		s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{Action: audit.ActionVisitorKeyRemove})
	}
	w.WriteHeader(http.StatusNoContent)
}

// SweepVisitorChats deletes the chats and summaries that are past their time.
func (s *Server) SweepVisitorChats(ctx context.Context) {
	if err := s.Store.PruneVisitorChats(ctx, s.today().AddDate(0, 0, -visitorKeepDays), s.today().AddDate(0, 0, -visitorKeepSummary)); err != nil {
		s.logger().Error("visitor chat sweep failed")
	}
}
