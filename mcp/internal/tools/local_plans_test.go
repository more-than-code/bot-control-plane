package tools

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestUsedPlansDoNotFillTheStore: one caller confirming plan after plan
// keeps at most maxUsedPerCaller used marks and never blocks another
// caller (DD kl0j).
func TestUsedPlansDoNotFillTheStore(t *testing.T) {
	store := newLocalPlans[int](10*time.Minute, "test ", "see the outcome")
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return now }
	a, b := [32]byte{1}, [32]byte{2}
	var first string
	for i := range maxLocalPlans {
		id, _, err := store.add(a, "k", i)
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		if i == 0 {
			first = id
		}
		if _, found, fail := store.take(a, id, "k"); !found || fail != nil {
			t.Fatalf("take %d: %v", i, fail)
		}
		now = now.Add(time.Millisecond)
	}
	if _, _, err := store.add(b, "k", 1); err != nil {
		t.Fatalf("other caller blocked: %v", err)
	}
	if n := len(store.used); n != maxUsedPerCaller {
		t.Fatalf("%d used marks kept", n)
	}
	// The oldest mark went first: that id is unknown again.
	if _, found, _ := store.take(a, first, "k"); found {
		t.Fatal("oldest used mark kept")
	}
}

// TestUpgradeRefusedThenConfirmedAgain: after the API refused the upgrade,
// a second confirm says nothing started, not "already used" (DD kl0j).
func TestUpgradeRefusedThenConfirmedAgain(t *testing.T) {
	cs, seen := vrSession(t, nil, uaReply(uaHostBody(true, true, ""), func() (int, string) {
		return http.StatusForbidden, `{"code":"forbidden","msg":"forbidden","payload":null}`
	}))
	_, _, out := callVR(t, cs, "upgrade_agent", map[string]any{"host_id": uaHost, "idempotency_key": "up-r"})
	id, _ := out["confirmation_id"].(string)
	res, text, _ := callVR(t, cs, "confirm", map[string]any{"confirmation_id": id, "idempotency_key": "up-r"})
	if !res.IsError || !strings.HasPrefix(text, "forbidden:") {
		t.Fatalf("first confirm %s", text)
	}
	calls := len(seen())
	res, text, _ = callVR(t, cs, "confirm", map[string]any{"confirmation_id": id, "idempotency_key": "up-r"})
	if !res.IsError || text != "conflict: this confirmation was refused and nothing started; call the tool again for a new plan" || len(seen()) != calls {
		t.Fatalf("second confirm %s, %d calls", text, len(seen())-calls)
	}
}
