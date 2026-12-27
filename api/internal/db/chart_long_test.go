package db

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// TestParityLongRateCharts: with long buckets a rate chart uses one reading
// per ingest.RateSlot (two minutes at this step) and gives the same rates as
// all samples would (DD l9lw: a week of network samples took 24 s to read).
func TestParityLongRateCharts(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("long")
		host := p.enroll(p.org(owner.ID), nil, owner.ID, "long")
		from := p.at.UTC().Truncate(time.Hour).Add(-time.Hour)
		var samples []store.Sample
		add := func(iface string, sec int, rx int64) {
			samples = append(samples, store.Sample{HostID: host.ID, M: "net", T: from.Add(time.Duration(sec) * time.Second),
				Tags: map[string]string{"interface": iface}, Ints: map[string]int64{"bytes_recv": rx, "bytes_sent": rx / 10}})
		}
		for sec := 0; sec < 3600; sec += 10 {
			switch {
			case sec == 2700:
				// One odd reading between two that count: every sample would
				// make it a large rate.
				add("eth0", sec, 0)
			case sec >= 1500: // eth0 restarted at 1500
				add("eth0", sec, int64(sec-1500)*100)
			default:
				add("eth0", sec, int64(sec)*100)
			}
			if sec >= 600 {
				add("eth1", sec, int64(sec)*50)
			}
		}
		if _, err := p.st.InsertBatch(p.ctx, host.ID, uuid.New(), samples, p.at); err != nil {
			t.Fatal(err)
		}
		series, err := p.st.QueryChart(p.ctx, host.ID, "net", "", from, from.Add(time.Hour), 1200)
		if err != nil || len(series) != 2 {
			t.Fatalf("%d series, %v", len(series), err)
		}
		for i, want := range []float64{150, 15} {
			if len(series[i].Points) != 3 {
				t.Fatalf("%s has %d points, want 3", series[i].Name, len(series[i].Points))
			}
			for b, pt := range series[i].Points {
				if pt.V == nil {
					t.Errorf("%s bucket %d has no value, want %v", series[i].Name, b, want)
				} else if math.Abs(*pt.V-want) > 0.001 {
					t.Errorf("%s bucket %d = %v, want %v", series[i].Name, b, *pt.V, want)
				}
			}
		}
	})
}

// TestChartReadsLeaveConnections: charts beyond chartReads wait for their turn
// without a connection, so the pool keeps some for other requests.
func TestChartReadsLeaveConnections(t *testing.T) {
	d := &DB{charts: make(chan struct{}, chartReads)} // no pool: a chart that does not wait panics
	for range chartReads {
		d.charts <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	to := time.Now()
	if _, err := d.QueryChart(ctx, uuid.New(), "cpu", "", to.Add(-time.Hour), to, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the deadline", err)
	}
	if len(d.charts) != chartReads {
		t.Fatalf("%d turns taken, want %d", len(d.charts), chartReads)
	}
}
