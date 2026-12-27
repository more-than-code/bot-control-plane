package db

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// TestParityRateCharts: network and disk IO have a rate in every bucket that
// holds a sample, also when the bucket is as short as the agent's own interval
// (DD s800: the one-hour range has 10 s buckets and one sample in each).
func TestParityRateCharts(t *testing.T) {
	runParity(t, func(p parity) {
		t := p.t
		owner := p.user("rate")
		org := p.org(owner.ID)
		host := p.enroll(org, nil, owner.ID, "rate")
		from := p.at.UTC().Truncate(time.Hour)
		counter := func(m, tag, name, up, down string, sec int, a, b int64) store.Sample {
			return store.Sample{HostID: host.ID, M: m, T: from.Add(time.Duration(sec) * time.Second),
				Tags: map[string]string{tag: name}, Ints: map[string]int64{up: a, down: b}}
		}
		net := func(iface string, sec int, rx, tx int64) store.Sample {
			return counter("net", "interface", iface, "bytes_recv", "bytes_sent", sec, rx, tx)
		}
		io := func(disk string, sec int, r, w int64) store.Sample {
			return counter("diskio", "name", disk, "read_bytes", "write_bytes", sec, r, w)
		}
		samples := []store.Sample{
			// One sample per 10 s bucket; the first lies before the range.
			net("eth0", -6, 0, 0), net("eth0", 4, 1000, 100), net("eth0", 14, 3000, 200),
			// eth0 restarts at 24: that pair has no rate, the next one does.
			net("eth0", 24, 500, 10), net("eth0", 34, 600, 20),
			net("eth1", 4, 0, 0), net("eth1", 14, 500, 0),
			// Away for ten minutes, then back: no rate across the gap.
			net("eth0", 634, 9000, 9000), net("eth0", 644, 9100, 9010),
			io("sda", 4, 0, 0), io("sda", 14, 40960, 0), io("sda", 24, 40960, 81920),
		}
		if _, err := p.st.InsertBatch(p.ctx, host.ID, uuid.New(), samples, p.at); err != nil {
			t.Fatal(err)
		}
		check := func(m string, step, seconds int, want map[string]map[int]float64) {
			t.Helper()
			series, err := p.st.QueryChart(p.ctx, host.ID, m, "", from, from.Add(time.Duration(seconds)*time.Second), step)
			if err != nil || len(series) != len(want) {
				t.Fatalf("%s: %d series, %v", m, len(series), err)
			}
			for _, s := range series {
				for i, pt := range s.Points {
					v, ok := want[s.Name][i]
					switch {
					case !ok && pt.V != nil:
						t.Errorf("%s step %d %s bucket %d = %v, want none", m, step, s.Name, i, *pt.V)
					case ok && pt.V == nil:
						t.Errorf("%s step %d %s bucket %d has no value, want %v", m, step, s.Name, i, v)
					case ok && math.Abs(*pt.V-v) > 0.001:
						t.Errorf("%s step %d %s bucket %d = %v, want %v", m, step, s.Name, i, *pt.V, v)
					}
				}
			}
		}
		check("net", 10, 650, map[string]map[int]float64{
			"rx_bps": {0: 100, 1: 250, 3: 10, 64: 10},
			"tx_bps": {0: 10, 1: 10, 3: 1, 64: 1},
		})
		check("diskio", 10, 30, map[string]map[int]float64{
			"read_bps":  {1: 4096, 2: 0},
			"write_bps": {1: 0, 2: 8192},
		})
		// A long bucket leaves the restart out instead of losing its value:
		// eth0 (1000+2000+100)/30 s plus eth1 500/10 s.
		check("net", 60, 60, map[string]map[int]float64{
			"rx_bps": {0: 3100.0/30 + 50},
			"tx_bps": {0: 210.0 / 30},
		})
	})
}
