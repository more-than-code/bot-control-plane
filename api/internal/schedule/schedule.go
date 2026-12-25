// Package schedule says when something that repeats is next due. It knows
// nothing about what runs: database backups (api-v1 v1.91) are its first user.
package schedule

import (
	"hash/fnv"
	"time"
)

// How often a rule repeats.
const (
	Off    = "off"
	Hourly = "hourly"
	Daily  = "daily"
	Weekly = "weekly"
)

// Rule is a schedule in UTC. At is the minute of the day (daily and weekly),
// Day the weekday, 0 for Sunday (weekly only). Fields a rule does not use are 0.
type Rule struct {
	Every string
	At    int
	Day   int
}

// Valid reports whether r is a schedule Next understands.
func (r Rule) Valid() bool {
	switch r.Every {
	case Off, Hourly:
		return r.At == 0 && r.Day == 0
	case Daily:
		return validMinute(r.At) && r.Day == 0
	case Weekly:
		return validMinute(r.At) && r.Day >= 0 && r.Day <= 6
	}
	return false
}

func validMinute(m int) bool { return m >= 0 && m < 24*60 }

// Next is the first time after after that r is due, or the zero time when r
// is off. key spreads hourly rules over the hour: the same key always gets
// the same minute. Missed times are not made up: Next always looks forward.
func (r Rule) Next(after time.Time, key string) time.Time {
	after = after.UTC()
	var next time.Time
	var step time.Duration
	switch r.Every {
	case Hourly:
		next = after.Truncate(time.Hour).Add(offset(key))
		step = time.Hour
	case Daily, Weekly:
		midnight := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, time.UTC)
		next = midnight.Add(time.Duration(r.At) * time.Minute)
		step = 24 * time.Hour
		if r.Every == Weekly {
			next = next.AddDate(0, 0, r.Day-int(after.Weekday()))
			step = 7 * 24 * time.Hour
		}
	default:
		return time.Time{}
	}
	if !next.After(after) {
		next = next.Add(step)
	}
	return next
}

// offset is key's minute of the hour.
func offset(key string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return time.Duration(h.Sum32()%60) * time.Minute
}
