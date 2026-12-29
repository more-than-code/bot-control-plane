package demo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var fastMachineTiming = machineTiming{
	tick: 5 * time.Millisecond, card: 20 * time.Millisecond, load: 20 * time.Millisecond, disk: time.Hour,
	retry: 20 * time.Millisecond, stale: time.Minute, old: 2 * time.Minute,
}

const hostMarker = "marker-7f3a"

// hostAnswers puts a marker in everything about the host that is not on the list.
func hostAnswers(a *app) {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	m := hostMarker
	other := fmt.Sprintf(`{"id":%q,"name":%q,"status":"online","specs":{"cpu_model":%q}}`, otherID, m, m)
	a.f.hosts = fmt.Sprintf(`{"items":[%s,{"id":%q,"org_id":%q,"name":%q,"status":"online","private_address":%q,"last_seen_at":%q,"agent_version":%q,"os":%q,"arch":%q,"programs":{"policy_hash":%q},
		"agent_upgrade":{"started_by":{"name":%q}},"specs":{"machine":%q,"kernel":%q,"x":%q,"cpu_percent":99,"cpu_model":"AMD EPYC 7763","cpus":2,"cpu_mhz":3244,"memory_bytes":4106027008,"os_name":"SLES 16.0",
		"provider":"azure","region":"newzealandnorth","place":{"city":"Auckland","country":"NZ","x":%q}}}],"next_cursor":%q}`,
		other, a.bot.cfg.HostID, m, m, m, m, m, m, m, m, m, m, m, m, m, m)
	now, past := time.Now().UTC().Format(time.RFC3339), time.Now().Add(-10*time.Minute).UTC().Format(time.RFC3339)
	answer := func(name string, points string) string {
		return fmt.Sprintf(`{"m":%q,"x":%q,"series":[{"name":%q,"points":[[%q,77]]},{"name":%q,"unit":%q,"points":[%s]}]}`, m, m, m, now, name, m, points)
	}
	a.f.disks = fmt.Sprintf(`{"disks":[{"path":%q,"total":1},{"path":"/","fstype":%q,"total":36507222016,"used":5}],"docker":{"error":%q}}`, m, m, m)
	a.f.metrics = map[string]string{
		"cpu":  answer("usage_percent", fmt.Sprintf(`[%q,50],[%q,1.2982],[%q,null]`, past, now, now)),
		"mem":  answer("used_percent", fmt.Sprintf(`[%q,19.547]`, now)),
		"disk": answer("used_percent", fmt.Sprintf(`[%q,15.99]`, past)),
	}
}

func (f *fakeDeploybot) count(tool string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, t := range f.tools {
		if t == tool {
			n++
		}
	}
	return n
}

func TestStateShowsTheHostFromListedFieldsOnly(t *testing.T) {
	a := newApp(t, fastTiming, nil)
	hostAnswers(a)
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	host := func() map[string]any {
		h, _ := me.do("GET", "/demo/state", "", nil).body["host"].(map[string]any)
		return h
	}
	a.until("the host is read", func() bool { return host()["disk_bytes"] != nil })

	before := a.f.count("list_hosts")
	a.until("more reads of the host", func() bool { return a.f.count("list_hosts") > before+2 })
	if n := a.f.count("query_metrics"); n != 0 {
		t.Fatalf("the load was read %d times without a visitor", n)
	}
	if n := a.f.count("host_disk_usage"); n != 1 {
		t.Fatalf("the disk's size was read %d times", n)
	}
	h := host()
	want := map[string]any{
		"provider": "azure", "region": "newzealandnorth", "cpus": 2.0, "cpu_model": "AMD EPYC 7763", "cpu_mhz": 3244.0,
		"memory_bytes": 4106027008.0, "disk_bytes": 36507222016.0, "os_name": "SLES 16.0", "online": true, "cpu_percent": nil, "memory_percent": nil, "disk_percent": nil,
	}
	for k, v := range want {
		if got, there := h[k]; !there || got != v {
			t.Errorf("%s is %v, want %v", k, got, v)
		}
	}
	if p, _ := h["place"].(map[string]any); len(p) != 2 || p["city"] != "Auckland" || p["country"] != "NZ" {
		t.Errorf("place: %v", h["place"])
	}
	for k := range h {
		if _, listed := want[k]; !listed && k != "place" {
			t.Errorf("%s is not on the list", k)
		}
	}

	me.join()
	a.until("the load", func() bool { return host()["cpu_percent"] != nil })
	r := me.do("GET", "/demo/state", "", nil)
	h, _ = r.body["host"].(map[string]any)
	// The last disk reading is ten minutes old, so it is not shown as the load now.
	if h["cpu_percent"] != 1.3 || h["memory_percent"] != 19.5 || h["disk_percent"] != nil {
		t.Errorf("load: %v", h)
	}
	for _, secret := range []string{hostMarker, a.bot.cfg.HostID, otherID} {
		if strings.Contains(r.text, secret) || strings.Contains(a.logs.String(), secret) {
			t.Errorf("%s reached the page or the log", secret)
		}
	}
	other := &visitor{a: a, address: "198.51.100.2"}
	if o, _ := other.do("GET", "/demo/state", "", nil).body["host"].(map[string]any); o == nil || o["cpu_percent"] != nil {
		t.Errorf("without a visit: %v", o)
	}

	me.do("POST", "/demo/end", `{}`, nil)
	time.Sleep(50 * time.Millisecond) // a read under way ends
	n := a.f.count("query_metrics")
	time.Sleep(100 * time.Millisecond)
	if a.f.count("query_metrics") != n {
		t.Error("the load is still read after the last visit")
	}
}

func TestDemoWorksWhenTheHostCannotBeRead(t *testing.T) {
	a := newApp(t, fastTiming, nil) // every read of the host is refused
	a.ready()
	me := &visitor{a: a, address: "198.51.100.1"}
	want(t, me.join(), 200, "")
	a.until("both reads were tried", func() bool { return a.f.count("list_hosts") > 1 && a.f.count("query_metrics") > 3 })
	r := me.do("GET", "/demo/state", "", nil)
	if v, there := r.body["host"]; !there || v != nil {
		t.Errorf("host: %v", v)
	}
	want(t, me.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 202, "")
	a.until("the deploy is done", func() bool { act, _ := me.seat()["action"].(map[string]any); return act["state"] == "done" })
}

// stubHost answers from its fields.
type stubHost struct {
	card  *hostCard
	err   error
	spans []time.Duration
}

func (s *stubHost) hostCard(context.Context) (*hostCard, error) { return s.card, s.err }

func (s *stubHost) diskBytes(context.Context) (*int64, error) { return nil, s.err }

func (s *stubHost) metrics(_ context.Context, _ string, span time.Duration) (reading, error) {
	s.spans = append(s.spans, span)
	v := 120.0
	return reading{Series: []series{{Name: "used_percent", Points: []point{{At: time.Now(), Value: &v}}}}}, s.err
}

func TestOldReadingsAreLeftOut(t *testing.T) {
	h := &stubHost{card: &hostCard{Online: true}}
	ready := false
	m := newMachine(h, liveMachineTiming, func() (bool, bool) { return ready, true }, quiet)
	m.look(t.Context())
	if m.shown(true) != nil || len(h.spans) != 0 {
		t.Fatal("read before the demo account was ready")
	}
	ready = true
	m.look(t.Context())
	m.look(t.Context())
	if got := m.shown(true); got == nil || got.Memory == nil || *got.Memory != 100 || got.CPU != nil {
		t.Fatalf("card: %+v", got)
	}
	if !slices.Equal(h.spans, []time.Duration{time.Hour, time.Hour, time.Hour}) {
		t.Fatalf("load reads: %v", h.spans)
	}

	// A failed read keeps the last card until it is too old.
	h.err = errors.New("no answer")
	m.cardDue = time.Time{}
	m.look(t.Context())
	if m.shown(false) == nil {
		t.Fatal("one failed read dropped the card")
	}
	m.loadAt = time.Now().Add(-3 * time.Minute)
	if got := m.shown(true); got.Memory != nil {
		t.Fatal("an old load is shown")
	}
	m.cardAt = time.Now().Add(-time.Hour)
	if m.shown(false) != nil {
		t.Fatal("an old card is shown")
	}
}
