package demo

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/more-than-code/product-kit/server/guardrail"
)

func testBudget(t *testing.T, cfg config) *guardrail.Budget {
	t.Helper()
	b, err := guardrail.NewBudget(cfg.ChatDay)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTheDaysBudgetFollowsTheServerSettingsPage(t *testing.T) {
	var reports []spendingReport
	status, answer := 200, ""
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "POST /v1/visitor-chats/spending" || r.Header.Get("Authorization") != "Bearer "+testKeepKey {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		var got spendingReport
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Error(err)
		}
		reports = append(reports, got)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer web.Close()
	cfg := testConfig()
	cfg.keepKey, cfg.APIOrigin, cfg.chatKey = testKeepKey, web.URL, testChatKey
	h, err := newHandover(cfg, quiet)
	if err != nil {
		t.Fatal(err)
	}
	h.spending(t.Context()) // before the chats are made: nothing to say
	budget := testBudget(t, cfg)
	h.use(budget, cfg.ChatDay)
	if _, _, err := newChats(cfg, nil, budget, nil, quiet); err != nil {
		t.Fatal(err)
	}
	least := int64(0)
	for _, step := range []struct {
		name    string
		status  int
		answer  string
		amount  int64
		reports int
	}{
		{"nothing saved", 200, `{"payload":{"amount":null}}`, cfg.ChatDay, 1},
		{"a saved amount, reported again", 200, `{"payload":{"amount":2500000}}`, 2_500_000, 2},
		{"the same amount", 200, `{"payload":{"amount":2500000}}`, 2_500_000, 1},
		{"no answer", 503, ``, 2_500_000, 1},
		{"another key's answer", 401, `{"payload":{"amount":9000000}}`, 2_500_000, 1},
		{"no JSON", 200, `<html>`, 2_500_000, 1},
		{"no payload", 200, `{"payload":null}`, 2_500_000, 1},
		{"too small for one answer", 200, `{"payload":{"amount":1}}`, 2_500_000, 1},
		{"under 0", 200, `{"payload":{"amount":-5}}`, 2_500_000, 1},
		{"0 lets the chats rest", 200, `{"payload":{"amount":0}}`, 0, 2},
		{"the key is gone", 404, ``, cfg.ChatDay, 2},
	} {
		reports, status, answer = nil, step.status, step.answer
		h.spending(t.Context())
		today, err := budget.Today(t.Context())
		if err != nil || today.Amount != step.amount || len(reports) != step.reports {
			t.Fatalf("%s: %+v, %d reports, %v", step.name, today, len(reports), err)
		}
		last := reports[len(reports)-1]
		if last.Amount != step.amount || last.Spent != 0 || !last.ResetsAt.After(time.Now()) {
			t.Fatalf("%s: reported %+v", step.name, last)
		}
		least = last.Least
	}
	if least <= 0 {
		t.Error("the price of one answer is not reported")
	}
}
