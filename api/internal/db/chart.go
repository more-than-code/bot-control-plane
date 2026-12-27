package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/ingest"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const chartBucketLimit = 500

// chartReads is how many chart queries run at once. The console asks for all
// charts of a host together, and a long range reads many rows: without the
// limit they take every connection of the pool (four by default), and every
// other request waits for them.
const chartReads = 2

// chartValue is one series of a chart: an average for a gauge, a column for a
// counter.
type chartValue struct {
	name, unit, expr string
}

// gaugeSpec is a chart of averages. The filter may use $5, bound to arg (the
// disk mount); arg nil leaves $5 unused.
type gaugeSpec struct {
	table, filter string
	values        []chartValue
	arg           any
}

// rateSpec is a chart of two counters, kept per series (a disk, an interface).
type rateSpec struct {
	table, series, filter string
	values                [2]chartValue
}

// QueryChart aggregates in SQL, with one read of the table for all series of
// the chart. It never scans raw metric rows into Go.
// Counter rates are per series: each sample minus the one before it, counted
// in the later sample's bucket, so a bucket with one sample has a rate too.
// Pairs where the counter went down or that are further apart than
// ingest.RateLookback are dropped, then the series' rates are summed. With
// long buckets only the newest reading per ingest.RateSlot is used.
// ingest.Bucket is the same in Go.
func (d *DB) QueryChart(ctx context.Context, hostID uuid.UUID, measurement, path string, from, to time.Time, stepSec int) ([]store.ChartSeries, error) {
	if stepSec < 1 {
		return nil, fmt.Errorf("bad step")
	}
	if path == "" {
		path = "/"
	}
	switch measurement {
	case "cpu":
		return d.gaugeChart(ctx, hostID, from, to, stepSec, gaugeSpec{
			table: "metrics.host_cpu", filter: "cpu = 'cpu-total'",
			values: []chartValue{{"usage_percent", "%", "avg(100 - usage_idle)"}},
		})
	case "mem":
		return d.gaugeChart(ctx, hostID, from, to, stepSec, gaugeSpec{
			table: "metrics.host_mem", filter: "true",
			values: []chartValue{
				{"used_percent", "%", "avg(used_percent)"},
				{"used", "bytes", "avg(used)"},
				{"total", "bytes", "avg(total)"},
				{"available", "bytes", "avg(available)"},
			},
		})
	case "disk":
		return d.gaugeChart(ctx, hostID, from, to, stepSec, gaugeSpec{
			table: "metrics.host_disk", filter: "path = $5", arg: path,
			values: []chartValue{{"used_percent", "%", "avg(used_percent)"}},
		})
	case "diskio":
		return d.rateChart(ctx, hostID, from, to, stepSec, rateSpec{
			table: "metrics.host_diskio", series: "name", filter: "true",
			values: [2]chartValue{{"read_bps", "bytes/s", "read_bytes"}, {"write_bps", "bytes/s", "write_bytes"}},
		})
	case "net":
		return d.rateChart(ctx, hostID, from, to, stepSec, rateSpec{
			table: "metrics.host_net", series: "interface", filter: "interface <> 'lo'",
			values: [2]chartValue{{"rx_bps", "bytes/s", "bytes_recv"}, {"tx_bps", "bytes/s", "bytes_sent"}},
		})
	case "system":
		return d.gaugeChart(ctx, hostID, from, to, stepSec, gaugeSpec{
			table: "metrics.host_system", filter: "true",
			values: []chartValue{
				{"load1", "", "avg(load1)"},
				{"load5", "", "avg(load5)"},
				{"load15", "", "avg(load15)"},
				{"uptime", "s", "avg(uptime)"},
			},
		})
	case "temp":
		return d.gaugeChart(ctx, hostID, from, to, stepSec, gaugeSpec{
			table: "metrics.host_temp", filter: "true",
			values: []chartValue{{"celsius", "°C", "avg(celsius)"}},
		})
	default:
		return nil, store.ErrUnknownMeasurement
	}
}

func (d *DB) gaugeChart(ctx context.Context, hostID uuid.UUID, from, to time.Time, stepSec int, spec gaugeSpec) ([]store.ChartSeries, error) {
	args := []any{hostID.String(), from, stepSec, to}
	if spec.arg != nil {
		args = append(args, spec.arg)
	}
	return d.queryBuckets(ctx, gaugeSQL(spec), spec.values, args...)
}

func (d *DB) rateChart(ctx context.Context, hostID uuid.UUID, from, to time.Time, stepSec int, spec rateSpec) ([]store.ChartSeries, error) {
	step := time.Duration(stepSec) * time.Second
	args := []any{hostID.String(), from, stepSec, to, ingest.RateLookback(step).Seconds()}
	slot := ingest.RateSlot(step)
	if slot > 0 {
		args = append(args, slot.Seconds())
	}
	return d.queryBuckets(ctx, rateSQL(spec, slot > 0), spec.values[:], args...)
}

// queryBuckets runs a chart query, whose rows are a bucket and one value per
// series.
func (d *DB) queryBuckets(ctx context.Context, sql string, values []chartValue, args ...any) ([]store.ChartSeries, error) {
	select {
	case d.charts <- struct{}{}:
		defer func() { <-d.charts }()
	case <-ctx.Done():
		return nil, mapErr(ctx.Err())
	}
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	out := make([]store.ChartSeries, len(values))
	for i, v := range values {
		out[i] = store.ChartSeries{Name: v.name, Unit: v.unit, Points: []store.ChartPoint{}}
	}
	for rows.Next() {
		var t time.Time
		vals := make([]*float64, len(values))
		dest := []any{&t}
		for i := range vals {
			dest = append(dest, &vals[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, mapErr(err)
		}
		for i, v := range vals {
			out[i].Points = append(out[i].Points, store.ChartPoint{T: t, V: v})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// chartSQL puts the buckets of agg on the grid of the range. agg names its
// columns bucket, v0, v1 and so on.
func chartSQL(with, agg string, values int) string {
	cols := ""
	for i := range values {
		cols += fmt.Sprintf(", agg.v%d", i)
	}
	return fmt.Sprintf(`
WITH grid AS (
    SELECT gs AS bucket
    FROM generate_series(
        time_bucket(make_interval(secs => $3), $2::timestamptz),
        $4::timestamptz - interval '1 microsecond',
        make_interval(secs => $3)
    ) AS gs
    LIMIT %d
),
%sagg AS (%s)
SELECT grid.bucket%s
FROM grid
LEFT JOIN agg ON agg.bucket = grid.bucket
ORDER BY grid.bucket
LIMIT %d
`, chartBucketLimit, with, agg, cols, chartBucketLimit)
}

func gaugeSQL(spec gaugeSpec) string {
	cols := ""
	for i, v := range spec.values {
		cols += fmt.Sprintf(", %s AS v%d", v.expr, i)
	}
	return chartSQL("", fmt.Sprintf(`
    SELECT time_bucket(make_interval(secs => $3), time) AS bucket%s
    FROM %s
    WHERE host_id = $1::uuid AND time >= $2 AND time < $4 AND %s
    GROUP BY 1
`, cols, spec.table, spec.filter), len(spec.values))
}

// rateSQL reads every sample of the range or, with slots, only the newest
// reading of each slot of $6 seconds, counted back from the end of the range.
// A slot is an index lookup, so the samples between are not read at all.
func rateSQL(spec rateSpec, slots bool) string {
	a, b := spec.values[0].expr, spec.values[1].expr
	raw := fmt.Sprintf(`
    SELECT time, %s AS series, %s AS a, %s AS b
    FROM %s
    WHERE host_id = $1::uuid AND time >= $2::timestamptz - make_interval(secs => $5) AND time < $4 AND %s
`, spec.series, a, b, spec.table, spec.filter)
	if slots {
		raw = fmt.Sprintf(`
    SELECT n.*
    FROM generate_series($4::timestamptz, $2::timestamptz - make_interval(secs => $5), -make_interval(secs => $6)) AS slot_end
    CROSS JOIN LATERAL (
        SELECT time FROM %s
        WHERE host_id = $1::uuid AND time >= slot_end - make_interval(secs => $6) AND time < slot_end
        ORDER BY time DESC LIMIT 1
    ) AS newest
    CROSS JOIN LATERAL (
        SELECT time, %s AS series, %s AS a, %s AS b
        FROM %s
        WHERE host_id = $1::uuid AND time = newest.time AND %s
    ) AS n
`, spec.table, spec.series, a, b, spec.table, spec.filter)
	}
	return chartSQL(fmt.Sprintf(`raw AS (%s),
samples AS (
    SELECT time, series, a, b,
           lag(time) OVER w AS prev_time, lag(a) OVER w AS prev_a, lag(b) OVER w AS prev_b
    FROM raw
    WINDOW w AS (PARTITION BY series ORDER BY time)
),
pairs AS (
    SELECT time_bucket(make_interval(secs => $3), time) AS bucket, series,
           EXTRACT(EPOCH FROM (time - prev_time))::float8 AS secs, a - prev_a AS da, b - prev_b AS db
    FROM samples
    WHERE time >= $2 AND time > prev_time AND time - prev_time <= make_interval(secs => $5)
),
rates AS (
    SELECT bucket,
           sum(da) FILTER (WHERE da >= 0)::float8 / sum(secs) FILTER (WHERE da >= 0) AS a,
           sum(db) FILTER (WHERE db >= 0)::float8 / sum(secs) FILTER (WHERE db >= 0) AS b
    FROM pairs
    GROUP BY bucket, series
),
`, raw), `SELECT bucket, sum(a) AS v0, sum(b) AS v1 FROM rates GROUP BY bucket`, len(spec.values))
}

// DeleteOldBatches removes ingest idempotency rows older than the cutoff.
func (d *DB) DeleteOldBatches(ctx context.Context, before time.Time) error {
	if err := exec(ctx, d.pool, `
DELETE FROM metrics.ingest_batches WHERE received_at < $1
`, before); err != nil {
		return mapErr(err)
	}
	return nil
}
