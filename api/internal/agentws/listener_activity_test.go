package agentws

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

func activityHub(t *testing.T) (*Hub, *memstore.Mem, *agentConn, *time.Time) {
	t.Helper()
	at := time.Date(2026, 12, 24, 23, 59, 30, 0, time.UTC)
	st := memstore.New()
	h := New(st, audit.Writer{Store: st}, slog.New(slog.NewTextHandler(io.Discard, nil)), func() time.Time { return at })
	ac := &agentConn{hostID: uuid.New(), parent: context.Background(), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	h.register(ac, ac.hostID)
	return h, st, ac, &at
}

func activityFrame(t *testing.T, services, activity string) frame {
	t.Helper()
	raw := `{"v":1,"type":"services","services":` + services
	if activity != "" {
		raw += `,"listener_activity":` + activity
	}
	f, err := parseFrame([]byte(raw + "}"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestListenerActivity(t *testing.T) {
	h, st, ac, at := activityHub(t)
	if h.Listeners(ac.hostID) != nil || h.Listeners(uuid.New()) != nil {
		t.Fatal("listeners before a report")
	}
	send := func(activity string) {
		t.Helper()
		if err := h.dispatch(ac, activityFrame(t, "[]", activity)); err != nil {
			t.Fatal(err)
		}
	}
	send(`[{"port":22,"listens_on":"all","measured":true,"local":false,"private":true,"public":false},
		{"port":5432,"listens_on":"loopback","measured":true,"local":false,"private":false,"public":false},
		{"port":8080,"listens_on":"everywhere","measured":false,"reason":"container_network"},
		{"port":22,"listens_on":"all","measured":true,"local":true,"private":true,"public":true},
		{"port":23,"listens_on":"all","measured":true,"local":true},
		{"port":0,"measured":false},{"port":"x"},7]`)
	got := h.Listeners(ac.hostID)
	if len(got) != 3 || got[22].ListensOn != "all" || !got[22].Private || got[22].Public || got[5432].ListensOn != "loopback" || got[8080].Measured || got[8080].ListensOn != "" {
		t.Fatalf("listeners %+v", got)
	}
	send(`[{"port":22,"listens_on":"all","measured":true,"local":false,"private":false,"public":true}]`)
	*at = at.Add(time.Minute)
	send(`[{"port":22,"listens_on":"all","measured":true,"local":false,"private":false,"public":false}]`)
	// An older agent's frame has no activity, and a broken one is not a report.
	send("")
	send(`{"port":22}`)
	send("null")

	day := store.UTCDay(at.Add(-time.Hour))
	want := []store.ListenerDay{
		{Port: 22, Day: day, Looks: 2, Private: true, Public: true},
		{Port: 22, Day: day.AddDate(0, 0, 1), Looks: 1},
		{Port: 5432, Day: day, Looks: 1},
	}
	days, err := st.ListListenerDays(context.Background(), ac.hostID)
	if err != nil || len(days) != len(want) {
		t.Fatalf("days %+v %v", days, err)
	}
	for i := range want {
		if days[i] != want[i] {
			t.Errorf("day %d: %+v, want %+v", i, days[i], want[i])
		}
	}
}

func TestListenerActivityCap(t *testing.T) {
	h, _, ac, _ := activityHub(t)
	items := make([]map[string]any, maxListenerActivity+1)
	for i := range items {
		items[i] = map[string]any{"port": i + 1, "measured": false}
	}
	raw, _ := json.Marshal(items)
	if err := h.dispatch(ac, activityFrame(t, "[]", string(raw))); err != nil {
		t.Fatal(err)
	}
	if n := len(h.Listeners(ac.hostID)); n != maxListenerActivity {
		t.Fatalf("listeners %d", n)
	}
}

// TestServicesAskTheEdge: a report every minute asks for an edge sync when
// the set changed and otherwise at the old pace.
func TestServicesAskTheEdge(t *testing.T) {
	h, _, ac, at := activityHub(t)
	asked := make(chan struct{}, 8)
	h.SetEdgeHook(func(uuid.UUID, bool) { asked <- struct{}{} })
	web := `[{"name":"web","kind":"process","ports":[80]}]`
	for i, tc := range []struct {
		services string
		want     bool
	}{{"[]", true}, {"[]", false}, {web, true}, {web, false}, {web, false}, {web, false}, {web, false}, {web, true}, {web, false}} {
		*at = at.Add(time.Minute)
		if err := h.dispatch(ac, activityFrame(t, tc.services, "")); err != nil {
			t.Fatal(err)
		}
		wait := 50 * time.Millisecond
		if tc.want {
			wait = 5 * time.Second
		}
		select {
		case <-asked:
			if !tc.want {
				t.Fatalf("report %d asked", i)
			}
		case <-time.After(wait):
			if tc.want {
				t.Fatalf("report %d did not ask", i)
			}
		}
	}
	if !strings.Contains(string(ac.services), "web") {
		t.Fatal("no set kept")
	}
}
