package demo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/more-than-code/product-kit/server/guardrail"
)

// The owner sees and changes the chats' daily budget on the console's Server
// settings page (docs/spec-visitor-chat-limit-page.md). This server tells the API
// what was spent, with the key of keep.go, and takes the amount saved there.
// Without one, or without the key, its own DEMO_CHAT_DAY_USD counts.

type spendingReport struct {
	Amount   int64     `json:"amount"`
	Spent    int64     `json:"spent"`
	Least    int64     `json:"least"`
	ResetsAt time.Time `json:"resets_at"`
}

// use gives the hand-over the budget to report. own is this server's amount.
func (h *handover) use(budget *guardrail.Budget, own int64) {
	if h != nil {
		h.budget, h.own = budget, own
	}
}

// spending reports and takes the saved amount. After a change it reports once
// more, so that the page shows what is in use.
func (h *handover) spending(ctx context.Context) {
	if h.budget == nil {
		return
	}
	if changed := h.report(ctx); changed {
		h.report(ctx)
	}
}

// report is one exchange. No clear answer changes nothing; a 404 means that the
// key is gone or the API is older, so this server's own setting counts again.
func (h *handover) report(ctx context.Context) (changed bool) {
	today, err := h.budget.Today(ctx)
	if err != nil {
		h.log.Error("the chats' spending could not be read")
		return false
	}
	body, err := json.Marshal(spendingReport{Amount: today.Amount, Spent: today.Spent, Least: today.Least, ResetsAt: today.ResetsAt})
	if err != nil {
		return false
	}
	status, answer, err := h.exchange(ctx, http.MethodPost, h.url+"/spending", body)
	saved, ok := savedAmount(status, answer)
	if err != nil || !ok {
		if ctx.Err() == nil {
			h.log.Warn("the chats' spending was not reported", "status", status)
		}
		return false
	}
	amount := h.own
	if saved != nil {
		amount = *saved
	}
	if amount == today.Amount {
		return false
	}
	if err := h.budget.Set(amount); err != nil {
		h.log.Warn("the saved daily limit of the chats is not used", "err", err)
		return false
	}
	h.log.Info("the chats' daily limit changed", "usd", fmt.Sprintf("%.2f", float64(amount)/1e6), "own", saved == nil)
	return true
}

// savedAmount reads the API's answer: the amount saved there, or nil for none.
func savedAmount(status int, answer []byte) (saved *int64, ok bool) {
	if status == http.StatusNotFound {
		return nil, true
	}
	var env struct {
		Payload *struct {
			Amount *int64 `json:"amount"`
		} `json:"payload"`
	}
	if status != http.StatusOK || json.Unmarshal(answer, &env) != nil || env.Payload == nil {
		return nil, false
	}
	return env.Payload.Amount, true
}
