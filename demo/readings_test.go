package demo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// chartHost is what the console asks for charts: Deploybot, or a stand-in.
type chartHost struct {
	hostReader
	mu    sync.Mutex
	asked []string
	stub  func(ctx context.Context) (reading, error)
}

func (h *chartHost) metrics(ctx context.Context, metric string, span time.Duration) (reading, error) {
	h.mu.Lock()
	h.asked = append(h.asked, fmt.Sprint(metric, " ", span))
	stub := h.stub
	h.mu.Unlock()
	if stub != nil {
		return stub(ctx)
	}
	return h.hostReader.metrics(ctx, metric, span)
}

func (h *chartHost) reads() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.asked)
}

func TestHostPageShowsListedFieldsOnly(t *testing.T) {
	a, me, id := newConsoleApp(t)
	hostAnswers(a)
	hostID := a.f.bot.cfg.HostID
	page := me.do("GET", hostPrefix+hostID, "", nil)
	if page.status != 200 || !strings.Contains(page.text, `<meta name="deploybot-demo"`) || page.header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("page %d %v", page.status, page.header)
	}
	own := "/v1/hosts/" + hostID
	a.until("what the server is", func() bool {
		return payload(t, me.do("GET", own, "", nil))["specs"] != nil && len(items(t, me.do("GET", own+"/disks", "", nil))) == 1
	})
	host := me.do("GET", own, "", nil)
	h := payload(t, host)
	specs := h["specs"].(map[string]any)
	if h["name"] != "demo-host" || h["last_seen_at"] != "2026-02-03T04:05:06Z" || specs["cpu_model"] != "AMD EPYC 7763" || specs["provider"] != "azure" || specs["os_name"] != "SLES 16.0" {
		t.Errorf("host: %s", host.text)
	}
	for part, listed := range map[string][]string{
		"host":  {"id", "name", "status", "node_type", "os", "arch", "always_on", "enrolled_at", "access_level", "last_seen_at", "specs"},
		"specs": {"provider", "region", "place", "cpus", "cpu_model", "cpu_mhz", "memory_bytes", "os_name"},
	} {
		of := map[string]map[string]any{"host": h, "specs": specs}[part]
		if len(of) != len(listed) {
			t.Errorf("%s holds %v", part, of)
		}
		for _, k := range listed {
			if _, ok := of[k]; !ok {
				t.Errorf("%s has no %s", part, k)
			}
		}
	}
	disks, cpu := me.do("GET", own+"/disks", "", nil), me.do("GET", own+"/metrics?m=cpu", "", nil)
	if d := items(t, disks)[0].(map[string]any); d["path"] != "/" || d["total"] != 36507222016.0 {
		t.Errorf("disk: %v", d)
	}
	charts := payload(t, cpu)["series"].([]any)
	if len(charts) != 1 || charts[0].(map[string]any)["name"] != "usage_percent" || len(charts[0].(map[string]any)["points"].([]any)) != 3 {
		t.Errorf("chart: %s", cpu.text)
	}
	list := me.do("GET", viewPath+id+"/hosts", "", nil)
	if got := items(t, list); len(got) != 1 || got[0].(map[string]any)["last_seen_at"] != "2026-02-03T04:05:06Z" {
		t.Errorf("hosts: %s", list.text)
	}
	for _, r := range []reply{host, disks, cpu, list} {
		for _, bad := range []string{marker, hostMarker, otherID} {
			if strings.Contains(r.text, bad) {
				t.Errorf("an answer holds %q: %s", bad, r.text)
			}
		}
	}
}

func TestChartsAreSharedAndAskedForOnly(t *testing.T) {
	a, me, _ := newConsoleApp(t)
	hostAnswers(a)
	other := &visitor{a: a, address: "198.51.100.2"}
	other.console()
	if got := a.charts.reads(); len(got) != 0 {
		t.Fatalf("read before anyone looked: %v", got)
	}
	own := "/v1/hosts/" + a.f.bot.cfg.HostID + "/metrics?m=cpu"
	var wg sync.WaitGroup
	for _, v := range []*visitor{me, other} {
		for range 5 {
			wg.Go(func() { v.do("GET", own, "", nil) })
		}
	}
	wg.Wait()
	// The visitor's times choose a range and go no further.
	now := time.Now()
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339) }
	for _, q := range []string{"&from=x&to=y", "&step=10&path=/data", "&from=" + at(-time.Hour) + "&to=" + at(0), "&from=" + at(0) + "&to=" + at(-time.Hour), "&from=" + at(-2*time.Hour) + "&to=" + at(0), "&from=2001-01-01T00:00:00Z&to=" + at(0)} {
		payload(t, me.do("GET", own+q, "", nil))
	}
	if got, want := a.charts.reads(), []string{"cpu 1h0m0s", "cpu 6h0m0s", "cpu 168h0m0s"}; !slices.Equal(got, want) {
		t.Errorf("Deploybot was asked for %v, want %v", got, want)
	}
}

func TestActionsDoNotWaitForCharts(t *testing.T) {
	a, me, _ := newConsoleApp(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	a.charts.mu.Lock()
	a.charts.stub = func(context.Context) (reading, error) {
		close(asked)
		<-answer
		return reading{}, errors.New("query_metrics: refused")
	}
	a.charts.mu.Unlock()
	own := "/v1/hosts/" + a.f.bot.cfg.HostID + "/metrics?m=cpu"
	slow := make(chan reply, 1)
	reader := *me
	go func() { slow <- reader.do("GET", own, "", nil) }()
	<-asked
	want(t, me.do("POST", "/demo/action", `{"action":"deploy","version":"v1"}`, nil), 202, "")
	a.until("the deploy is done", func() bool { act, _ := me.seat()["action"].(map[string]any); return act["state"] == "done" })
	close(answer)
	if r := <-slow; r.status != 503 || r.body["code"] != "unavailable" {
		t.Errorf("a refused chart: %d %s", r.status, r.text)
	}
	// Asking again soon does not ask Deploybot again: the stand-in would panic.
	if r := me.do("GET", own, "", nil); r.status != 503 {
		t.Errorf("again: %d", r.status)
	}
}

func TestAVisitThatEndsWhileAChartIsRead(t *testing.T) {
	a, me, _ := newConsoleApp(t)
	a.charts.mu.Lock()
	reader := *me
	a.charts.stub = func(context.Context) (reading, error) {
		me.do("POST", "/demo/end", "{}", nil)
		return reading{}, nil
	}
	a.charts.mu.Unlock()
	if r := reader.do("GET", "/v1/hosts/"+a.f.bot.cfg.HostID+"/metrics?m=cpu", "", nil); r.status != 401 {
		t.Errorf("after the end: %d %s", r.status, r.text)
	}
}
