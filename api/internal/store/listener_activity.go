package store

import "time"

// ListenerActivityKeep is how long the days of a listening port are kept
// (api-v1 v1.88).
const ListenerActivityKeep = 90 * 24 * time.Hour

// ListenerLook is one agent report of a measured listening port: whether a
// connection from this host, a private network or the internet was open
// (agent-protocol v1.37).
type ListenerLook struct {
	Port                   int
	Local, Private, Public bool
}

// ListenerDay is one port's looks of one UTC day, added up.
type ListenerDay struct {
	Port                   int
	Day                    time.Time
	Looks                  int
	Local, Private, Public bool
}

// UTCDay is the start of at's UTC day.
func UTCDay(at time.Time) time.Time {
	return at.UTC().Truncate(24 * time.Hour)
}
