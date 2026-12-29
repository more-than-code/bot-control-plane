package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/product-kit/server/ratelimit"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// The day's budget of the visitors' chats (api-v1 v1.138,
// docs/spec-visitor-chat-limit-page.md). The chats run in the demo server, which
// tells what they have spent and takes the amount the owner saved here.

const (
	visitorSpendingBody = 1 << 10
	visitorAmountMax    = price.MaxUSD * microUSD
	// visitorReportFresh is how old the demo server's last report may be for it
	// to count as connected. It reports every 3 minutes.
	visitorReportFresh = 10 * time.Minute

	msgVisitorsNotConnected = "make the key for the demo server on Server settings first: the demo server asks for this amount with it"
)

var visitorSpendingRule = ratelimit.Rule{Kind: "visitor-spending", Window: time.Hour, Limit: 240}

// visitorSpending is a report of the demo server, in micro-USD.
type visitorSpending struct {
	Amount   int64     `json:"amount"`
	Spent    int64     `json:"spent"`
	Least    int64     `json:"least"`
	ResetsAt time.Time `json:"resets_at"`

	at time.Time
}

func (v visitorSpending) valid(now time.Time) bool {
	for _, n := range []int64{v.Amount, v.Spent, v.Least} {
		if n < 0 || n > visitorAmountMax {
			return false
		}
	}
	return v.ResetsAt.After(now.Add(-time.Hour)) && v.ResetsAt.Before(now.Add(25*time.Hour))
}

// handleVisitorSpending is POST /v1/visitor-chats/spending: the demo server's
// report. The answer is the amount saved here, or null.
func (s *Server) handleVisitorSpending(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.visitorKey(w, r); !ok {
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.visitorLimits, visitorSpendingRule, "all"); !ok {
		w.Header().Set("Retry-After", ratelimit.RetryAfter(wait))
		writeCode(w, "rate_limited", "rate limited")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, visitorSpendingBody)
	var report visitorSpending
	if !decodeJSON(w, r, &report) {
		return
	}
	if !report.valid(s.now()) {
		writeCode(w, "bad_request", "invalid report")
		return
	}
	saved, err := s.visitorDay(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	report.at = s.now()
	s.visitorSpent.Store(&report)
	writeOK(w, http.StatusOK, map[string]any{"amount": saved})
}

// visitorDay is the amount saved here, or nil. One that does not open any more
// counts as none.
func (s *Server) visitorDay(ctx context.Context) (*int64, error) {
	if s.Secrets == nil {
		return nil, nil
	}
	sealed, err := s.Store.ServerSettings(ctx)
	if err != nil {
		return nil, err
	}
	g, _ := config.FindSavedGroup(config.SavedVisitorChats)
	values, _ := openSaved(sealed, s.Secrets, g)
	amount, err := price.ParseUSD(values[config.VisitorChatsDayName])
	if err != nil {
		return nil, nil
	}
	return &amount, nil
}

// visitorChatsView is the budget as the Server settings page shows it. What the
// demo server says is there only while it is connected.
type visitorChatsView struct {
	Key        bool       `json:"key"`
	Connected  bool       `json:"connected"`
	Saved      *int64     `json:"saved"`
	InUse      *int64     `json:"in_use"`
	Spent      *int64     `json:"spent"`
	Least      *int64     `json:"least"`
	ResetsAt   *time.Time `json:"resets_at"`
	ReportedAt *time.Time `json:"reported_at"`
}

func (s *Server) visitorChatsView(ctx context.Context) (visitorChatsView, error) {
	made, err := s.Store.VisitorKeyMade(ctx)
	if err != nil {
		return visitorChatsView{}, err
	}
	v := visitorChatsView{Key: made != nil}
	if v.Saved, err = s.visitorDay(ctx); err != nil {
		return visitorChatsView{}, err
	}
	last := s.visitorSpent.Load()
	if made == nil || last == nil || last.at.Before(*made) || s.now().Sub(last.at) > visitorReportFresh {
		return v, nil
	}
	resets, at := last.ResetsAt.UTC(), last.at.UTC()
	v.Connected, v.InUse, v.Spent, v.Least, v.ResetsAt, v.ReportedAt = true, &last.Amount, &last.Spent, &last.Least, &resets, &at
	return v, nil
}

// tooSmall is why the amount cannot be saved, or "": the chats could not answer
// once with it. 0 is a choice, to let them rest.
func (v visitorChatsView) tooSmall(amount int64) string {
	if amount == 0 || v.Least == nil || amount >= *v.Least {
		return ""
	}
	return "the smallest amount for one answer is " + dollarText(*v.Least)
}

// before is the amount that counted until now, or nil when it is not known.
func (v visitorChatsView) before() *int64 {
	if v.Saved != nil {
		return v.Saved
	}
	return v.InUse
}

// dollarText is an amount in micro-USD, such as "US$2.50", with more digits only
// when it has them.
func dollarText(micro int64) string {
	text := strings.TrimRight(fmt.Sprintf("%06d", micro%microUSD), "0")
	return fmt.Sprintf("US$%d.%s", micro/microUSD, text+strings.Repeat("0", max(0, 2-len(text))))
}
