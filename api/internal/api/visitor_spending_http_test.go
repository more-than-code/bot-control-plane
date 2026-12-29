package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/product-kit/server/token"
)

// The visitors' chats' daily limit on the Server settings page (api-v1 v1.138).

const spendingPath = "/v1/visitor-chats/spending"

type spendingWorld struct {
	*keysWorld
	key string
}

func newSpendingWorld(t *testing.T) *spendingWorld {
	t.Helper()
	w := &spendingWorld{keysWorld: newKeysWorld(t)}
	w.newKey()
	return w
}

func (w *spendingWorld) newKey() {
	w.t.Helper()
	key, hash := token.NewHashed(visitorKeyPrefix)
	if err := w.mem.SetVisitorKey(context.Background(), hash, w.srv.now()); err != nil {
		w.t.Fatal(err)
	}
	w.key = key
}

func (w *spendingWorld) report(amount, spent int64) string {
	return fmt.Sprintf(`{"amount":%d,"spent":%d,"least":6300,"resets_at":%q}`, amount, spent, w.srv.now().Add(time.Hour).UTC().Format(time.RFC3339))
}

// send reports and answers the status and the saved amount.
func (w *spendingWorld) send(key, body string) (int, *int64) {
	w.t.Helper()
	status, _, raw := pkCall(w.t, w.world, key, http.MethodPost, spendingPath, body)
	var got struct {
		Payload struct {
			Amount *int64 `json:"amount"`
		} `json:"payload"`
	}
	if status == 200 {
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			w.t.Fatal(err)
		}
	}
	return status, got.Payload.Amount
}

// page is what the Server settings page gets.
func (w *spendingWorld) page() visitorChatsView {
	w.t.Helper()
	_, _, raw := pkCall(w.t, w.world, w.tok, http.MethodPost, settingsRead, `{"credential":`+w.check("")+`}`)
	var got struct {
		Payload struct {
			Visitors visitorChatsView `json:"visitor_chats"`
		} `json:"payload"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		w.t.Fatal(err)
	}
	return got.Payload.Visitors
}

func usd(text string) map[string]string { return map[string]string{config.VisitorChatsDayName: text} }

func TestVisitorChatsLimitIsSavedAndTaken(t *testing.T) {
	w := newSpendingWorld(t)
	const group = config.SavedVisitorChats
	if v := w.page(); !v.Key || v.Connected || v.Saved != nil || v.InUse != nil {
		t.Fatalf("before a report: %+v", v)
	}
	if status, saved := w.send(w.key, w.report(5_000_000, 420_000)); status != 200 || saved != nil {
		t.Fatalf("%d %v", status, saved)
	}
	if v := w.page(); !v.Connected || *v.InUse != 5_000_000 || *v.Spent != 420_000 || *v.Least != 6300 || v.ResetsAt == nil {
		t.Fatalf("after a report: %+v", v)
	}
	// The form's link opens it without the list.
	if _, _, raw := pkCall(t, w.world, w.tok, http.MethodPost, settingsChallenge, `{"purpose":"save","group":"`+group+`"}`); !strings.Contains(raw, `"spent":420000`) {
		t.Fatalf("the form is not told: %s", raw)
	}
	for what, text := range map[string]string{"words": "five", "a sign": "-5", "a comma": "2,50", "less than one answer": "0.001"} {
		w.refused(what, w.tok, settingsSave, saveBody(w.saveCheck(group), usd(text), ""), http.StatusBadRequest, "validation")
	}
	w.refused("another step's check", w.tok, settingsSave, saveBody(w.check(""), usd("9"), ""), http.StatusForbidden, "forbidden")

	w.ok(settingsSave, saveBody(w.saveCheck(group), usd(" $2.50 "), ""))
	w.restart()
	if status, saved := w.send(w.key, w.report(5_000_000, 0)); status != 200 || saved == nil || *saved != 2_500_000 {
		t.Fatalf("%d %v", status, saved)
	}
	w.ok(settingsSave, saveBody(w.saveCheck(group), usd("0"), ""))
	if _, saved := w.send(w.key, w.report(2_500_000, 0)); saved == nil || *saved != 0 {
		t.Fatalf("0 is an amount too: %v", saved)
	}
	w.ok(settingsClear, `{"credential":`+w.check(`{"purpose":"clear","group":"`+group+`"}`)+`,"group":"`+group+`"}`)
	if _, saved := w.send(w.key, w.report(0, 0)); saved != nil {
		t.Fatalf("after a clear: %d", *saved)
	}

	notices, err := w.srv.serverSettingsNotices(context.Background(), w.owner.ID)
	if err != nil || len(notices) != 3 {
		t.Fatalf("%d notices, %v", len(notices), err)
	}
	var said []string
	for _, n := range notices {
		said = append(said, n.Title+" / "+n.Detail)
	}
	all := strings.Join(said, "\n")
	for _, part := range []string{"US$2.50 a day / It was US$5.00 a day.", "US$0.00 a day / It was US$2.50 a day.", "Cleared in Server settings"} {
		if !strings.Contains(all, part) {
			t.Errorf("no %q in\n%s", part, all)
		}
	}
}

func TestVisitorSpendingIsForTheDemoServersKey(t *testing.T) {
	w := newSpendingWorld(t)
	old := w.key
	for what, key := range map[string]string{"none": "", "the owner's session": w.tok, "another key": "dbvc_" + strings.Repeat("A", 43)} {
		if status, _ := w.send(key, w.report(1, 1)); status != 404 {
			t.Errorf("%s: %d", what, status)
		}
	}
	at := w.srv.now().Add(time.Hour).UTC().Format(time.RFC3339)
	for what, body := range map[string]string{
		"under 0":          w.report(-1, 0),
		"far too much":     w.report(visitorAmountMax+1, 0),
		"a wrong time":     `{"amount":1,"spent":1,"least":1,"resets_at":"2020-01-01T00:00:00Z"}`,
		"no time":          `{"amount":1,"spent":1,"least":1}`,
		"an unknown field": `{"amount":1,"spent":1,"least":1,"resets_at":"` + at + `","note":"x"}`,
		"half a number":    `{"amount":1.5,"spent":1,"least":1,"resets_at":"` + at + `"}`,
		"too long":         `{"amount":1,` + strings.Repeat(" ", visitorSpendingBody) + `"spent":1,"least":1,"resets_at":"` + at + `"}`,
	} {
		if status, _ := w.send(w.key, body); status != 400 {
			t.Errorf("%s: %d", what, status)
		}
	}
	if v := w.page(); v.Connected {
		t.Fatalf("a refused report is shown: %+v", v)
	}

	w.send(w.key, w.report(5_000_000, 1))
	w.advance(visitorReportFresh + time.Minute)
	if v := w.page(); v.Connected || v.Spent != nil {
		t.Fatalf("an old report is shown: %+v", v)
	}
	w.send(w.key, w.report(5_000_000, 1))
	w.advance(time.Second)
	w.newKey()
	if status, _ := w.send(old, w.report(5_000_000, 1)); status != 404 {
		t.Fatalf("the old key: %d", status)
	}
	if v := w.page(); v.Connected {
		t.Fatalf("the old key's report is shown: %+v", v)
	}
	if _, err := w.mem.RemoveVisitorKey(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.refused("no key", w.tok, settingsChallenge, `{"purpose":"save","group":"visitor-chats"}`, http.StatusServiceUnavailable, "unavailable")
}

func TestVisitorSpendingIsLimited(t *testing.T) {
	w := newSpendingWorld(t)
	for range visitorSpendingRule.Limit {
		if status, _ := w.send(w.key, w.report(1, 1)); status != 200 {
			t.Fatal(status)
		}
	}
	if status, _ := w.send(w.key, w.report(1, 1)); status != 429 {
		t.Fatal(status)
	}
}

func TestDollarText(t *testing.T) {
	for micro, want := range map[int64]string{0: "US$0.00", 5_000_000: "US$5.00", 2_500_000: "US$2.50", 6300: "US$0.0063", 1_050_000: "US$1.05"} {
		if got := dollarText(micro); got != want {
			t.Errorf("%d: %s, want %s", micro, got, want)
		}
	}
}
