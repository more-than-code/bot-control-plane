package api

import (
	"context"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The connections of a listening port in the host check (api-v1 v1.88,
// docs/spec-host-check.md section 5.3). The agent looks once a minute; a day
// counts as watched with 80% of its looks. Everything is per port.
const (
	watchDays = 30
	// watchFullDay is 80% of the 1,440 minutes of a day.
	watchFullDay = 1152
	// watchEnough is how many watched days "no connection seen" needs.
	watchEnough = 14
)

// Why a port's connections are not measured.
const (
	unmeasuredContainer = "container_network"
	unmeasuredAgentOld  = "agent_too_old"
	// unmeasuredNoReport is a port the agent's latest report does not hold,
	// or an agent that has not reported since it connected.
	unmeasuredNoReport = "not_reported"
)

// hostCheckConnections is what is known of a row's connections, or why they
// are not measured. A row with several ports reads as its least watched one.
type hostCheckConnections struct {
	Measured     bool     `json:"measured"`
	Reason       string   `json:"reason,omitempty"`
	WatchedSince string   `json:"watched_since,omitempty"`
	DaysWatched  *int     `json:"days_watched,omitempty"`
	LastSeenOn   *string  `json:"last_seen_on,omitempty"`
	From         []string `json:"from,omitzero"`
}

// portWatch is what a host's agent reported of its listening ports.
type portWatch struct {
	now      time.Time
	agentOld bool
	latest   map[int]agentws.Listener
	days     map[int][]store.ListenerDay
}

func (s *Server) portWatch(ctx context.Context, host store.Host, now time.Time) (portWatch, error) {
	w := portWatch{now: now, latest: s.Hub.Listeners(host.ID), days: map[int][]store.ListenerDay{}}
	w.agentOld = host.Programs == nil || !host.Programs.ListenerActivity
	days, err := s.Store.ListListenerDays(ctx, host.ID)
	if err != nil {
		return portWatch{}, err
	}
	for _, d := range days {
		w.days[d.Port] = append(w.days[d.Port], d)
	}
	return w, nil
}

// of answers for a row's ports: where they listen, their connections and the
// notes that follow. A container's published port is never measured: Docker
// forwards its traffic without a socket on the host.
func (w portWatch) of(kind string, ports []int) (*string, *hostCheckConnections, []string) {
	if len(ports) == 0 {
		return nil, nil, nil
	}
	listens := w.listensOn(ports)
	unmeasured := func(why string) (*string, *hostCheckConnections, []string) {
		return listens, &hostCheckConnections{Reason: why}, nil
	}
	switch {
	case kind == "container":
		return unmeasured(unmeasuredContainer)
	case w.agentOld:
		return unmeasured(unmeasuredAgentOld)
	}
	var since, last time.Time
	watched := watchDays
	local, private, public, reached := false, false, false, false
	window := store.UTCDay(w.now).AddDate(0, 0, -watchDays)
	for _, port := range ports {
		now, days := w.latest[port], w.days[port]
		if now.Port != 0 && !now.Measured {
			return unmeasured(unmeasuredContainer)
		}
		if now.Port == 0 || len(days) == 0 {
			return unmeasured(unmeasuredNoReport)
		}
		if days[0].Day.After(since) {
			since = days[0].Day
		}
		full := 0
		for _, d := range days {
			if (d.Local || d.Private || d.Public) && d.Day.After(last) {
				last = d.Day
			}
			if d.Day.Before(window) {
				continue
			}
			if d.Looks >= watchFullDay {
				full++
			}
			local, private, public = local || d.Local, private || d.Private, public || d.Public
			reached = reached || d.Public && now.ListensOn == "all"
		}
		watched = min(watched, full)
	}
	out := &hostCheckConnections{Measured: true, WatchedSince: since.Format(time.DateOnly), DaysWatched: &watched, From: []string{}}
	if !last.IsZero() {
		day := last.Format(time.DateOnly)
		out.LastSeenOn = &day
	}
	for _, c := range []struct {
		seen bool
		name string
	}{{local, "local"}, {private, "private"}, {public, "public"}} {
		if c.seen {
			out.From = append(out.From, c.name)
		}
	}
	var notes []string
	if watched >= watchEnough && len(out.From) == 0 {
		notes = append(notes, noteNoConnection)
	}
	if reached {
		notes = append(notes, notePublicListener)
	}
	return listens, out, notes
}

// listensOn is "all" when any port is open beyond loopback, "loopback" when
// every port is on it, nil when the agent did not say.
func (w portWatch) listensOn(ports []int) *string {
	all, loopback := "all", "loopback"
	said := true
	for _, port := range ports {
		switch w.latest[port].ListensOn {
		case all:
			return &all
		case "":
			said = false
		}
	}
	if !said {
		return nil
	}
	return &loopback
}
