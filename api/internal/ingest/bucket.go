package ingest

import (
	"math"
	"slices"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	MinStep    = 10
	MaxStep    = 3600
	MaxBuckets = 500
	MaxSpan    = 31 * 24 * time.Hour
)

// minRateLookback is three times the longest interval an agent samples at (60 s).
const minRateLookback = 3 * time.Minute

// RateLookback is how far apart two samples of a counter may be to give a
// rate, and so how far before the range a rate chart reads samples.
func RateLookback(step time.Duration) time.Duration {
	return max(step, minRateLookback)
}

// minRateSlot is the longest interval an agent samples at.
const minRateSlot = time.Minute

// RateSlot is how far apart the readings of a rate chart with buckets of step
// are, or 0 when it uses every sample. A counter's growth over a long bucket
// is the same from a few readings as from all of them, and a week holds
// millions of samples. A slot is a tenth of the step, at least a minute, so a
// counter that restarts or a host that was away costs one slot at most.
func RateSlot(step time.Duration) time.Duration {
	slot := max(step/10, minRateSlot)
	if step < 2*slot {
		return 0
	}
	return slot
}

// Point is one chart sample. V is nil when the bucket has no data.
type Point struct {
	T time.Time
	V *float64
}

// Series is one named line in a metrics response.
type Series struct {
	Name   string
	Unit   string
	Points []Point
}

// ChooseStep picks the bucket width. requested 0 means the default that aims
// for at most 500 points, clamped to 10–3600 seconds. A span that still
// exceeds 500 points at 3600 seconds keeps 3600, which is the contract maximum.
func ChooseStep(from, to time.Time, requested int) (int, error) {
	if !to.After(from) {
		return 0, &Reject{Reason: "bad_range"}
	}
	if to.Sub(from) > MaxSpan {
		return 0, &Reject{Reason: "range_too_long"}
	}
	if requested == 0 {
		span := to.Sub(from).Seconds()
		requested = int(math.Ceil(span / 500))
		if requested < MinStep {
			requested = MinStep
		}
		if requested > MaxStep {
			requested = MaxStep
		}
		return requested, nil
	}
	if requested < MinStep || requested > MaxStep {
		return 0, &Reject{Reason: "bad_step"}
	}
	return requested, nil
}

// Bucket aggregates raw samples into the series for measurement m. For diskio
// and net, pass the samples from RateLookback before from as well.
func Bucket(m string, from, to time.Time, stepSec int, samples []store.Sample) ([]Series, error) {
	step := time.Duration(stepSec) * time.Second
	n := bucketCount(from, to, step)
	if m == "net" || m == "diskio" {
		samples = newestPerSlot(samples, to, RateSlot(step))
	}
	switch m {
	case "cpu":
		return []Series{avgSeries("usage_percent", "%", from, step, n, samples, func(s store.Sample) (float64, bool) {
			idle, ok := s.Floats["usage_idle"]
			if !ok {
				return 0, false
			}
			return 100 - idle, true
		})}, nil
	case "mem":
		return []Series{
			avgSeries("used_percent", "%", from, step, n, samples, floatField("used_percent")),
			avgSeries("used", "bytes", from, step, n, samples, intField("used")),
			avgSeries("total", "bytes", from, step, n, samples, intField("total")),
			avgSeries("available", "bytes", from, step, n, samples, intField("available")),
		}, nil
	case "disk":
		return BucketDisk("/", from, to, stepSec, samples)
	case "diskio":
		return []Series{
			rateSeries("read_bps", "bytes/s", from, step, n, samples, "name", "read_bytes"),
			rateSeries("write_bps", "bytes/s", from, step, n, samples, "name", "write_bytes"),
		}, nil
	case "net":
		filtered := filterTags(samples, func(s store.Sample) bool { return s.Tags["interface"] != "lo" })
		return []Series{
			rateSeries("rx_bps", "bytes/s", from, step, n, filtered, "interface", "bytes_recv"),
			rateSeries("tx_bps", "bytes/s", from, step, n, filtered, "interface", "bytes_sent"),
		}, nil
	case "system":
		return []Series{
			avgSeries("load1", "", from, step, n, samples, floatField("load1")),
			avgSeries("load5", "", from, step, n, samples, floatField("load5")),
			avgSeries("load15", "", from, step, n, samples, floatField("load15")),
			avgSeries("uptime", "s", from, step, n, samples, intField("uptime")),
		}, nil
	case "temp":
		return []Series{avgSeries("celsius", "°C", from, step, n, samples, floatField("celsius"))}, nil
	default:
		return nil, &Reject{Reason: "unknown_measurement"}
	}
}

// BucketDisk is the disk chart of one mount (api-v1 v1.49 item 4; "" is
// "/"). An unknown mount gives an empty series.
func BucketDisk(path string, from, to time.Time, stepSec int, samples []store.Sample) ([]Series, error) {
	if path == "" {
		path = "/"
	}
	step := time.Duration(stepSec) * time.Second
	n := bucketCount(from, to, step)
	filtered := filterTags(samples, func(s store.Sample) bool { return s.Tags["path"] == path })
	return []Series{avgSeries("used_percent", "%", from, step, n, filtered, floatField("used_percent"))}, nil
}

func bucketCount(from, to time.Time, step time.Duration) int {
	span := to.Sub(from)
	n := int(span / step)
	if span%step != 0 {
		n++
	}
	if n < 1 {
		n = 1
	}
	if n > MaxBuckets {
		n = MaxBuckets
	}
	return n
}

func indexOf(t, from time.Time, step time.Duration, n int) int {
	if t.Before(from) {
		return -1
	}
	i := int(t.Sub(from) / step)
	if i < 0 || i >= n {
		return -1
	}
	return i
}

// newestPerSlot keeps the samples of the newest reading in each slot, counted
// back from to. A reading is all samples with one time. The SQL charts
// (db.rateSQL) do the same.
func newestPerSlot(samples []store.Sample, to time.Time, slot time.Duration) []store.Sample {
	if slot == 0 {
		return samples
	}
	newest := map[time.Duration]time.Time{}
	slotOf := func(t time.Time) time.Duration { return (to.Sub(t) - 1) / slot }
	for _, s := range samples {
		if i := slotOf(s.T); s.T.Before(to) && s.T.After(newest[i]) {
			newest[i] = s.T
		}
	}
	out := make([]store.Sample, 0, len(samples))
	for _, s := range samples {
		if s.T.Equal(newest[slotOf(s.T)]) {
			out = append(out, s)
		}
	}
	return out
}

type valueFn func(store.Sample) (float64, bool)

func floatField(name string) valueFn {
	return func(s store.Sample) (float64, bool) {
		v, ok := s.Floats[name]
		return v, ok
	}
}

func intField(name string) valueFn {
	return func(s store.Sample) (float64, bool) {
		v, ok := s.Ints[name]
		return float64(v), ok
	}
}

func avgSeries(name, unit string, from time.Time, step time.Duration, n int, samples []store.Sample, pick valueFn) Series {
	sum := make([]float64, n)
	cnt := make([]int, n)
	for _, s := range samples {
		v, ok := pick(s)
		if !ok {
			continue
		}
		i := indexOf(s.T, from, step, n)
		if i < 0 {
			continue
		}
		sum[i] += v
		cnt[i]++
	}
	return Series{Name: name, Unit: unit, Points: points(from, step, n, func(i int) *float64 {
		if cnt[i] == 0 {
			return nil
		}
		v := sum[i] / float64(cnt[i])
		return &v
	})}
}

// rateSeries is the rate of a cumulative counter. Each sample is compared with
// the one before it in its own series, and the difference counts in the later
// sample's bucket, so a bucket that holds one sample still has a rate. The
// earlier sample may lie in another bucket or before from (see RateLookback).
// A pair is dropped when the counter went down (a reset) or when the two are
// further apart than RateLookback (the host was away). Per bucket, a series'
// rate is its summed differences over their summed time, and the rates of all
// series are added up. The SQL charts (db.rateSQL) do the same.
func rateSeries(name, unit string, from time.Time, step time.Duration, n int, samples []store.Sample, tagKey, field string) Series {
	type reading struct {
		t time.Time
		v int64
	}
	byTag := map[string][]reading{}
	for _, s := range samples {
		if v, ok := s.Ints[field]; ok {
			byTag[s.Tags[tagKey]] = append(byTag[s.Tags[tagKey]], reading{s.T, v})
		}
	}
	sum := make([]float64, n)
	has := make([]bool, n)
	for _, readings := range byTag {
		slices.SortStableFunc(readings, func(a, b reading) int { return a.t.Compare(b.t) })
		delta := make([]float64, n)
		secs := make([]float64, n)
		for k := 1; k < len(readings); k++ {
			prev, cur := readings[k-1], readings[k]
			i := indexOf(cur.t, from, step, n)
			dt := cur.t.Sub(prev.t)
			if i < 0 || dt <= 0 || dt > RateLookback(step) || cur.v < prev.v {
				continue
			}
			delta[i] += float64(cur.v - prev.v)
			secs[i] += dt.Seconds()
		}
		for i := range secs {
			if secs[i] > 0 {
				sum[i] += delta[i] / secs[i]
				has[i] = true
			}
		}
	}
	return Series{Name: name, Unit: unit, Points: points(from, step, n, func(i int) *float64 {
		if !has[i] {
			return nil
		}
		v := sum[i]
		return &v
	})}
}

func points(from time.Time, step time.Duration, n int, val func(int) *float64) []Point {
	out := make([]Point, n)
	for i := 0; i < n; i++ {
		out[i] = Point{T: from.Add(time.Duration(i) * step).UTC(), V: val(i)}
	}
	return out
}

func filterTags(samples []store.Sample, keep func(store.Sample) bool) []store.Sample {
	out := make([]store.Sample, 0, len(samples))
	for _, s := range samples {
		if keep(s) {
			out = append(out, s)
		}
	}
	return out
}
