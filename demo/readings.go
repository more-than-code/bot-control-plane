package demo

import (
	"context"
	"slices"
	"sync"
	"time"
)

// The charts of the server the demo runs on, for the visitor's console
// (docs/spec-public-demo.md, Part C). They are the same for everyone, so one
// copy serves all visitors, and Deploybot is asked only when a visitor asks.

// readingsFor is how old a chart may be. With 7 metrics in 4 ranges, all
// visitors together cause at most 28 reads in that time.
const readingsFor = 30 * time.Second

// ranges are the console's four (console/src/lib/ranges.ts).
var ranges = []time.Duration{time.Hour, 6 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// totals are the metrics a visitor may read and their series: the whole
// server's own figures.
var totals = map[string][]string{
	"cpu":    {"usage_percent"},
	"mem":    {"used_percent", "available", "total"},
	"disk":   {"used_percent"},
	"diskio": {"read_bps", "write_bps"},
	"net":    {"rx_bps", "tx_bps"},
	"system": {"load1", "load5", "load15"},
	"temp":   {"celsius"},
}

// readings keeps the newest answer for each metric and range.
type readings struct {
	host hostReader
	keep time.Duration

	mu    sync.Mutex
	kinds map[readingKind]*keptReading
}

type readingKind struct {
	metric string
	span   time.Duration
}

type keptReading struct {
	mu   sync.Mutex // held while Deploybot is asked: one read at a time
	at   time.Time
	read reading
	err  error
}

func newReadings(h hostReader, keep time.Duration) *readings {
	return &readings{host: h, keep: keep, kinds: map[readingKind]*keptReading{}}
}

// spanOf is the shortest of the ranges that holds from and to, which come from
// a visitor. Anything unreadable is the last hour.
func spanOf(from, to string) time.Duration {
	start, err1 := time.Parse(time.RFC3339, from)
	end, err2 := time.Parse(time.RFC3339, to)
	if err1 != nil || err2 != nil {
		return ranges[0]
	}
	for _, r := range ranges {
		if end.Sub(start) <= r {
			return r
		}
	}
	return ranges[len(ranges)-1]
}

// get is one metric over one of the ranges. A failed read is kept as long as a
// good one, so a failure is not asked for more often.
func (rs *readings) get(ctx context.Context, metric string, span time.Duration) (reading, error) {
	names, ok := totals[metric]
	if !ok || !slices.Contains(ranges, span) {
		return reading{}, errNotThere
	}
	rs.mu.Lock()
	k := rs.kinds[readingKind{metric, span}]
	if k == nil {
		k = &keptReading{}
		rs.kinds[readingKind{metric, span}] = k
	}
	rs.mu.Unlock()

	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.at.IsZero() && time.Since(k.at) < rs.keep {
		return k.read, k.err
	}
	// The answer is for everyone, so it does not end with the page that asked.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), viewTimeout)
	defer cancel()
	all, err := rs.host.metrics(ctx, metric, span)
	listed := reading{Step: all.Step, Series: []series{}}
	for _, s := range all.Series {
		if slices.Contains(names, s.Name) {
			listed.Series = append(listed.Series, s)
		}
	}
	k.at, k.read, k.err = time.Now(), listed, err
	return k.read, k.err
}
