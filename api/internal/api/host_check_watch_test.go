package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

var watchNow = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

// watchedDays is n full days that end yesterday; mark changes one of them,
// counted back from yesterday (0).
func watchedDays(port, n int, mark func(back int, d *store.ListenerDay)) []store.ListenerDay {
	out := []store.ListenerDay{}
	for back := n - 1; back >= 0; back-- {
		d := store.ListenerDay{Port: port, Day: store.UTCDay(watchNow).AddDate(0, 0, -1-back), Looks: 1400}
		if mark != nil {
			mark(back, &d)
		}
		out = append(out, d)
	}
	return out
}

func TestPortWatch(t *testing.T) {
	seen := func(day int, set func(*store.ListenerDay)) func(int, *store.ListenerDay) {
		return func(back int, d *store.ListenerDay) {
			if back == day {
				set(d)
			}
		}
	}
	public := func(d *store.ListenerDay) { d.Public = true }
	local := func(d *store.ListenerDay) { d.Local = true }
	all := agentws.Listener{ListenerLook: store.ListenerLook{Port: 80}, ListensOn: "all", Measured: true}
	loop := all
	loop.ListensOn = "loopback"
	published := agentws.Listener{ListenerLook: store.ListenerLook{Port: 80}, ListensOn: "all"}
	for _, tc := range []struct {
		name   string
		kind   string
		old    bool
		latest []agentws.Listener
		days   [][]store.ListenerDay
		want   string
		notes  string
	}{
		{"10 days is too early", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 10, nil)},
			`{"measured":true,"watched_since":"2026-12-14","days_watched":10,"from":[]}`, ""},
		{"16 days, none seen", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 16, nil)},
			`{"measured":true,"watched_since":"2026-12-08","days_watched":16,"from":[]}`, noteNoConnection},
		{"never more than 30", "port", false, []agentws.Listener{loop}, [][]store.ListenerDay{watchedDays(80, 60, nil)},
			`{"measured":true,"watched_since":"2026-10-25","days_watched":30,"from":[]}`, noteNoConnection},
		{"one from this host", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 30, seen(20, local))},
			`{"measured":true,"watched_since":"2026-11-24","days_watched":30,"last_seen_on":"2026-12-03","from":["local"]}`, ""},
		{"seen before the 30 days", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 60, seen(40, public))},
			`{"measured":true,"watched_since":"2026-10-25","days_watched":30,"last_seen_on":"2026-11-13","from":[]}`, noteNoConnection},
		{"a day of few looks is not watched", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 14, seen(3, func(d *store.ListenerDay) { d.Looks = watchFullDay - 1 }))},
			`{"measured":true,"watched_since":"2026-12-10","days_watched":13,"from":[]}`, ""},
		{"internet", "program", false, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 3, seen(0, public))},
			`{"measured":true,"watched_since":"2026-12-21","days_watched":3,"last_seen_on":"2026-12-23","from":["public"]}`, notePublicListener},
		{"internet, now on loopback", "program", false, []agentws.Listener{loop}, [][]store.ListenerDay{watchedDays(80, 3, seen(0, public))},
			`{"measured":true,"watched_since":"2026-12-21","days_watched":3,"last_seen_on":"2026-12-23","from":["public"]}`, ""},
		{"a container", "container", true, []agentws.Listener{all}, [][]store.ListenerDay{watchedDays(80, 30, nil)}, `{"measured":false,"reason":"container_network"}`, ""},
		{"docker-proxy", "port", false, []agentws.Listener{published}, [][]store.ListenerDay{watchedDays(80, 30, nil)}, `{"measured":false,"reason":"container_network"}`, ""},
		{"old agent", "program", true, nil, nil, `{"measured":false,"reason":"agent_too_old"}`, ""},
		{"no report yet", "program", false, nil, [][]store.ListenerDay{watchedDays(80, 30, nil)}, `{"measured":false,"reason":"not_reported"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := portWatch{now: watchNow, agentOld: tc.old, latest: map[int]agentws.Listener{}, days: map[int][]store.ListenerDay{}}
			for _, l := range tc.latest {
				w.latest[l.Port] = l
			}
			for _, d := range tc.days {
				w.days[d[0].Port] = d
			}
			_, c, notes := w.of(tc.kind, []int{80})
			raw, err := json.Marshal(c)
			if err != nil || string(raw) != tc.want || strings.Join(notes, ",") != tc.notes {
				t.Fatalf("%s %v\nwant %s %s", raw, notes, tc.want, tc.notes)
			}
		})
	}
}

// TestPortWatchSeveralPorts: a row reads as its least watched port, a port
// that is not measured makes the row not measured, and today's looks count
// as seen before the day is watched.
func TestPortWatchSeveralPorts(t *testing.T) {
	listener := func(port int, on string, measured bool) agentws.Listener {
		return agentws.Listener{ListenerLook: store.ListenerLook{Port: port}, ListensOn: on, Measured: measured}
	}
	w := portWatch{
		now:    watchNow,
		latest: map[int]agentws.Listener{80: listener(80, "all", true), 81: listener(81, "loopback", true), 82: listener(82, "all", false)},
		days:   map[int][]store.ListenerDay{80: watchedDays(80, 30, nil), 81: watchedDays(81, 5, nil)},
	}
	listens, c, notes := w.of("program", []int{80, 81})
	if *listens != "all" || *c.DaysWatched != 5 || c.WatchedSince != "2026-12-19" || len(notes) != 0 {
		t.Fatalf("%s %+v %v", *listens, c, notes)
	}
	if _, c, notes := w.of("program", []int{80, 82}); c.Measured || c.Reason != unmeasuredContainer || len(notes) != 0 {
		t.Fatalf("%+v %v", c, notes)
	}
	if listens, c, _ := w.of("program", []int{81}); *listens != "loopback" || !c.Measured {
		t.Fatalf("%s %+v", *listens, c)
	}
	if listens, _, _ := w.of("program", []int{81, 9}); listens != nil {
		t.Fatalf("listens on %s", *listens)
	}
	if listens, c, _ := w.of("program", nil); listens != nil || c != nil {
		t.Fatalf("no port: %v %+v", listens, c)
	}
	w.days[80] = append(w.days[80], store.ListenerDay{Port: 80, Day: store.UTCDay(watchNow), Looks: 3, Private: true})
	if _, c, notes := w.of("program", []int{80}); *c.DaysWatched != 30 || *c.LastSeenOn != "2026-12-24" || strings.Join(c.From, ",") != "private" || len(notes) != 0 {
		t.Fatalf("today: %+v %v", c, notes)
	}
}

// TestHostCheckConnections runs the check against an agent that reports its
// listening ports, and one that does not.
func TestHostCheckConnections(t *testing.T) {
	fx := newAccessFixture(t)
	host := fx.sc.host.ID
	conn := fx.w.dial(fx.sc.credPlain)
	programs := allowPrograms(false)
	programs["listener_activity"] = true
	writeFrame(t, conn, map[string]any{
		"v": 1, "type": "hello", "host_id": host.String(), "credential_id": fx.sc.credID.String(),
		"agent_version": "0.2.16", "os": "linux", "arch": "arm64", "programs": programs,
	})
	if hello := readFrame(t, conn); hello["type"] != "hello_ok" {
		t.Fatalf("hello %#v", hello)
	}
	old := fx.w.now.Add(-60 * 24 * time.Hour)
	fx.w.mem.PutDiscovered(host, "postgres", "systemd", []int{5432}, nil, old)
	fx.w.mem.PutDiscovered(host, "port-22", "process", []int{22}, nil, old)
	if it := checkItem(t, runCheck(t, fx), "postgres"); it.Connections == nil || it.Connections.Reason != unmeasuredNoReport || it.ListensOn != nil {
		t.Fatalf("before a report %+v", it.Connections)
	}
	for d := 1; d <= 20; d++ {
		fx.w.mem.PutListenerDay(host, store.ListenerDay{Port: 5432, Day: fx.w.now.AddDate(0, 0, -d), Looks: 1400})
	}
	writeFrame(t, conn, map[string]any{"v": 1, "type": "services", "services": nil, "listener_activity": []any{
		map[string]any{"port": 22, "listens_on": "all", "measured": true, "local": false, "private": false, "public": true},
		map[string]any{"port": 5432, "listens_on": "loopback", "measured": true, "local": false, "private": false, "public": false},
	}})
	writeFrame(t, conn, map[string]any{"v": 1, "type": "ping", "ts": fx.w.now.Format(time.RFC3339)})
	if pong := readFrame(t, conn); pong["type"] != "pong" {
		t.Fatalf("pong %#v", pong)
	}
	r := runCheck(t, fx)
	if it := checkItem(t, r, "postgres"); !it.WorthALook || strings.Join(it.Notes, ",") != noteNoConnection || *it.ListensOn != "loopback" || *it.Connections.DaysWatched != 20 {
		t.Errorf("postgres %+v %+v", it, it.Connections)
	}
	if it := checkItem(t, r, "port-22"); !it.WorthALook || strings.Join(it.Notes, ",") != notePublicListener || *it.ListensOn != "all" || strings.Join(it.Connections.From, ",") != "public" {
		t.Errorf("port-22 %+v %+v", it, it.Connections)
	}
	code, env := fx.do(actOwnerAdmin, "GET", fx.hostPath(""), "")
	raw, _ := json.Marshal(env.Payload)
	if code != 200 || strings.Contains(string(raw), "listener_activity") {
		t.Errorf("host answer %d %s", code, raw)
	}
}
