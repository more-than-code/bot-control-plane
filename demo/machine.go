package demo

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"sync"
	"time"
)

// machine is what the page tells about the server the demo runs on
// (docs/spec-host-provider.md, "Demo"). It reads what Deploybot has stored,
// never the server itself, and keeps one copy for all visitors.
type machine struct {
	host     hostReader
	time     machineTiming
	visiting func() (ready, visited bool)
	log      *slog.Logger

	mu      sync.Mutex
	card    *hostCard
	cardAt  time.Time // when card was read
	load    hostLoad
	loadAt  time.Time
	cardDue time.Time
	loadDue time.Time
	disk    *int64 // size of the main disk
	diskDue time.Time
}

type machineTiming struct {
	tick  time.Duration // between looks at what is due
	card  time.Duration // between reads of what the server is
	load  time.Duration // between reads of how busy it is, during visits
	disk  time.Duration // between reads of the disk's size
	retry time.Duration // after a failed read of what the server is
	stale time.Duration // a card older than this is left out
	old   time.Duration // a load older than this is left out
}

var liveMachineTiming = machineTiming{
	tick: 2 * time.Second, card: 10 * time.Minute, load: 30 * time.Second, disk: 24 * time.Hour,
	retry: time.Minute, stale: 30 * time.Minute, old: 2 * time.Minute,
}

// hostReader is what machine asks of Deploybot (deploybot implements it).
type hostReader interface {
	hostCard(ctx context.Context) (*hostCard, error)
	diskBytes(ctx context.Context) (*int64, error)
	metrics(ctx context.Context, metric string, span time.Duration) (reading, error)
}

// hostCard is all that leaves the demo server about its host. The host's name,
// address, kernel, id and policy are left out on purpose.
type hostCard struct {
	Provider    *string    `json:"provider"`
	Region      *string    `json:"region"`
	Place       *hostPlace `json:"place"`
	CPUs        *int       `json:"cpus"`
	CPUModel    *string    `json:"cpu_model"`
	CPUMHz      *int       `json:"cpu_mhz"`
	MemoryBytes *int64     `json:"memory_bytes"`
	DiskBytes   *int64     `json:"disk_bytes"`
	OSName      *string    `json:"os_name"`
	Online      bool       `json:"online"`
	hostLoad
}

type hostPlace struct {
	City    string `json:"city"`
	Country string `json:"country"`
}

// hostLoad is how busy the whole server is, null outside a visit.
type hostLoad struct {
	CPU    *float64 `json:"cpu_percent"`
	Memory *float64 `json:"memory_percent"`
	Disk   *float64 `json:"disk_percent"`
}

func newMachine(h hostReader, t machineTiming, visiting func() (ready, visited bool), log *slog.Logger) *machine {
	return &machine{host: h, time: t, visiting: visiting, log: log}
}

// run reads what is due until ctx ends.
func (m *machine) run(ctx context.Context) {
	t := time.NewTicker(m.time.tick)
	defer t.Stop()
	for {
		m.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *machine) look(ctx context.Context) {
	ready, visited := m.visiting()
	if !ready {
		return
	}
	now := time.Now()
	if !now.Before(m.cardDue) {
		m.readCard(ctx)
	}
	if !now.Before(m.diskDue) {
		m.readDisk(ctx)
	}
	if visited && !now.Before(m.loadDue) {
		m.readLoad(ctx)
	}
}

func (m *machine) readCard(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	card, err := m.host.hostCard(ctx)
	if err != nil {
		m.cardDue = time.Now().Add(m.time.retry)
		m.log.Warn("the demo's server could not be read", "err", err)
		return
	}
	m.cardDue = time.Now().Add(m.time.card)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.card, m.cardAt = card, time.Now()
}

// readDisk runs once a day: each call leaves a refused entry in the audit log,
// because the tool also asks for Docker's usage, which the demo account may not
// see.
func (m *machine) readDisk(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	size, err := m.host.diskBytes(ctx)
	if err != nil {
		m.diskDue = time.Now().Add(m.time.card)
		m.log.Warn("the size of the demo server's disk could not be read", "err", err)
		return
	}
	m.diskDue = time.Now().Add(m.time.disk)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.disk = size
}

func (m *machine) readLoad(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	m.loadDue = time.Now().Add(m.time.load)
	var load hostLoad
	for _, r := range []struct {
		metric, series string
		into           **float64
	}{{"cpu", "usage_percent", &load.CPU}, {"mem", "used_percent", &load.Memory}, {"disk", "used_percent", &load.Disk}} {
		all, err := m.host.metrics(ctx, r.metric, time.Hour)
		if err != nil {
			m.log.Warn("the demo's server load could not be read", "metric", r.metric, "err", err)
			continue
		}
		*r.into = newestPercent(all.Series, r.series, time.Now().Add(-m.time.old))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load, m.loadAt = load, time.Now()
}

// shown is the card for one visitor, with the load only during their visit, or
// nil when there is nothing recent to show.
func (m *machine) shown(visit bool) *hostCard {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.card == nil || time.Since(m.cardAt) > m.time.stale {
		return nil
	}
	out := *m.card
	out.DiskBytes = m.disk
	if visit && time.Since(m.loadAt) <= m.time.old {
		out.hostLoad = m.load
	}
	return &out
}

// newestPercent is the last reading of one series, to one decimal, or nil when
// there is none after since.
func newestPercent(all []series, name string, since time.Time) *float64 {
	for _, s := range all {
		if s.Name != name {
			continue
		}
		for i := len(s.Points) - 1; i >= 0 && !s.Points[i].At.Before(since); i-- {
			if v := s.Points[i].Value; v != nil {
				p := math.Round(min(max(*v, 0), 100)*10) / 10
				return &p
			}
		}
	}
	return nil
}

// hostCard reads the demo's own host through a seat's project. It is nil when
// the host has not reported what it is made of.
func (d *deploybot) hostCard(ctx context.Context) (*hostCard, error) {
	var out struct {
		Items []struct {
			ID     string    `json:"id"`
			Status string    `json:"status"`
			Specs  *hostCard `json:"specs"`
		} `json:"items"`
	}
	if err := d.call(ctx, "list_hosts", map[string]any{"project_id": d.projectID(seatSlug(1))}, &out); err != nil {
		return nil, err
	}
	for _, h := range out.Items {
		if h.ID != d.cfg.HostID {
			continue
		}
		if h.Specs != nil {
			h.Specs.Online = h.Status == "online"
			h.Specs.hostLoad = hostLoad{}
		}
		return h.Specs, nil
	}
	return nil, errors.New("list_hosts: the demo's host is not in the answer")
}

// diskBytes is the stored size of the host's main disk, nil when there is none.
func (d *deploybot) diskBytes(ctx context.Context) (*int64, error) {
	var out struct {
		Disks []struct {
			Path  string `json:"path"`
			Total *int64 `json:"total"`
		} `json:"disks"`
	}
	if err := d.call(ctx, "host_disk_usage", map[string]any{"host_id": d.cfg.HostID}, &out); err != nil {
		return nil, err
	}
	for _, disk := range out.Disks {
		if disk.Path == "/" {
			return disk.Total, nil
		}
	}
	return nil, nil
}

// reading is one metric over a time, in steps of Step seconds.
type reading struct {
	Step   int      `json:"step"`
	Series []series `json:"series"`
}

type series struct {
	Name   string  `json:"name"`
	Points []point `json:"points"`
}

// point is one [time, value] pair; the value is null where nothing was read.
type point struct {
	At    time.Time
	Value *float64
}

func (p *point) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[2]any{&p.At, &p.Value})
}

func (p point) MarshalJSON() ([]byte, error) { return json.Marshal([2]any{p.At, p.Value}) }

// metrics reads one metric of the demo's own host over the last span, which is
// 1 hour to 7 days. It asks the API only, never the host.
func (d *deploybot) metrics(ctx context.Context, metric string, span time.Duration) (out reading, err error) {
	err = d.call(ctx, "query_metrics", map[string]any{
		"host_id": d.cfg.HostID, "metric": metric, "from": time.Now().Add(-span).UTC().Format(time.RFC3339),
	}, &out)
	return out, err
}
