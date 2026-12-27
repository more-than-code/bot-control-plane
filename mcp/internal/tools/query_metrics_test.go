package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestFitMetrics: the range asked of the API always fits in maxListItems
// points and ends where the caller's does.
func TestFitMetrics(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 28, 7, 0, time.UTC)
	ago := func(d time.Duration) *string { s := now.Add(-d).Format(time.RFC3339); return &s }
	step := func(n int) *int { return &n }
	day := 24 * time.Hour
	for _, c := range []struct {
		name     string
		from, to *string
		step     *int
		want     metricsWindow
	}{
		{"default hour", nil, nil, nil, metricsWindow{step: 19}},
		{"seven days", ago(7 * day), nil, nil, metricsWindow{from: *ago(7 * day), step: 3055}},
		{"short range", ago(time.Minute), nil, nil, metricsWindow{from: *ago(time.Minute), step: 10}},
		{"step that fits", ago(day), ago(0), step(600), metricsWindow{from: *ago(day), step: 600}},
		{"step too small", ago(7 * day), ago(0), step(1210), metricsWindow{from: *ago(198 * 1210 * time.Second), requestedFrom: *ago(7 * day), step: 1210}},
		{"default hour, step too small", nil, nil, step(10), metricsWindow{from: *ago(1980 * time.Second), requestedFrom: *ago(time.Hour), step: 10}},
		{"31 days", ago(31 * day), ago(0), nil, metricsWindow{from: *ago(198 * time.Hour), requestedFrom: *ago(31 * day), step: 3600}},
		{"to only", nil, ago(day), nil, metricsWindow{step: 19}},
		{"too long for the API", ago(40 * day), nil, nil, metricsWindow{from: *ago(40 * day)}},
	} {
		if got := fitMetrics(c.from, c.to, c.step, now); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// metricsAPI answers like the API: one point per bucket of the range, with
// buckets on round times and at most 500 of them, oldest first.
func metricsAPI(r *http.Request) (int, string) {
	q := r.URL.Query()
	from, _ := time.Parse(time.RFC3339, q.Get("from"))
	to, _ := time.Parse(time.RFC3339, q.Get("to"))
	step, _ := strconv.Atoi(q.Get("step"))
	if step == 0 {
		step = max(int(to.Sub(from).Seconds())/500+1, 10)
	}
	width := time.Duration(step) * time.Second
	points := []string{}
	for at := from.Truncate(width); at.Before(to) && len(points) < 500; at = at.Add(width) {
		points = append(points, fmt.Sprintf(`[%q,1]`, at.Format(time.RFC3339)))
	}
	return http.StatusOK, fmt.Sprintf(`{"code":"ok","msg":"ok","payload":{"m":"cpu","from":%q,"to":%q,"step":%d,"series":[{"name":"usage_percent","unit":"%%","points":[%s]}]}}`,
		q.Get("from"), q.Get("to"), step, strings.Join(points, ","))
}

// TestQueryMetricsKeepsTheNewest: a long range reaches its end, and an answer
// that starts later than asked says so in the JSON (DD zvf2).
func TestQueryMetricsKeepsTheNewest(t *testing.T) {
	cs, _ := vrSession(t, nil, metricsAPI)
	from, to := "2026-12-20T09:30:00Z", "2026-12-27T09:28:00Z"
	for _, c := range []struct {
		name string
		step int
		cut  bool
	}{{"no step", 0, false}, {"small step", 1210, true}} {
		args := map[string]any{"host_id": asHost, "metric": "cpu", "from": from, "to": to}
		if c.step != 0 {
			args["step"] = c.step
		}
		res, text, _ := callVR(t, cs, "query_metrics", args)
		if res.IsError {
			t.Fatalf("%s: %q", c.name, text)
		}
		raw, _ := json.Marshal(res.StructuredContent)
		var out struct {
			From          string  `json:"from"`
			RequestedFrom *string `json:"requested_from"`
			Step          int     `json:"step"`
			Series        []struct {
				Points [][]any `json:"points"`
			} `json:"series"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		points := out.Series[0].Points
		if len(points) > maxListItems || strings.Contains(text, "truncated") {
			t.Errorf("%s: %d points, %q", c.name, len(points), text)
		}
		end, _ := time.Parse(time.RFC3339, to)
		last, _ := time.Parse(time.RFC3339, points[len(points)-1][0].(string))
		if end.Sub(last) > time.Duration(out.Step)*time.Second {
			t.Errorf("%s: the last point is %s, the range ends %s", c.name, last, end)
		}
		if c.cut != (out.RequestedFrom != nil) || c.cut != (out.From != from) || c.cut != strings.Contains(text, "only the newest part") {
			t.Errorf("%s: from %s, requested_from %v, %q", c.name, out.From, out.RequestedFrom, text)
		}
	}
}
