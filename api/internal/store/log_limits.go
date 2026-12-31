package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// The age limit of logs (api-v1 v1.153, docs/spec-log-age-limit.md in
// bot-agent).

// The days a limit may have. Agent-protocol v1.44 and the check of migration
// 0092 have the same range: a shorter one would make every app pause too often.
const (
	LogDaysMin = 7
	LogDaysMax = 365
)

// LogCheckGap is how long a host's check counts as the newest news. The agent
// checks once a day and starts two days before a line reaches the limit
// (agent-protocol v1.44), so after three days without a check a line can be
// older than it.
const LogCheckGap = 3 * 24 * time.Hour

// LogLimit is how long a project keeps its logs, and the hour in the time zone
// TZ at which its apps may pause for it.
type LogLimit struct {
	Days int    `json:"days"`
	Hour int    `json:"hour"`
	TZ   string `json:"tz"`
}

// HostLogLimit is one project's limit on a host.
type HostLogLimit struct {
	ProjectID uuid.UUID
	Slug      string
	LogLimit
}

// LogCheck is the last check a host reported, for a project's apps or for its
// web server. At is nil when there was none. Since is from when a limit of Days
// has held, nil after a failed check. Reason is "" after a good check, else the
// agent's word for what failed, and Entry the first service it failed for, or
// "".
type LogCheck struct {
	Days   int
	At     *time.Time
	Since  *time.Time
	Entry  string
	Reason string
}

// Next is the check kept after the host reported in, or false when in is not
// newer: the agent sends its last one on every connection.
func (c LogCheck) Next(in LogCheck) (LogCheck, bool) {
	if in.At == nil || c.At != nil && !in.At.After(*c.At) {
		return c, false
	}
	switch {
	case in.Reason != "":
		in.Since = nil
	case c.Since != nil && c.Days <= in.Days && in.At.Sub(*c.At) <= LogCheckGap:
		in.Since = c.Since
	default:
		in.Since = in.At
	}
	return in, true
}

// HostLogChecks is what one host reported for a project it runs, and for its
// web server.
type HostLogChecks struct {
	HostID uuid.UUID
	Apps   LogCheck
	Web    LogCheck
}

// LogLimitStore keeps the limits, the hosts' checks and the saved lines.
type LogLimitStore interface {
	// SetLogLimit sets a project's limit, or removes it with nil, and reports
	// the limit of before. Removing it forgets the hosts' checks.
	SetLogLimit(ctx context.Context, projectID uuid.UUID, limit *LogLimit) (now Project, before *LogLimit, err error)
	// ListHostLogLimits is the limits of the projects that may deploy to the
	// host, by slug.
	ListHostLogLimits(ctx context.Context, hostID uuid.UUID) ([]HostLogLimit, error)
	// SaveLogCheck keeps a host's check for the project slug, or for its web
	// server when slug is "", and returns the project. saved is false when it is
	// not newer than the kept one. ErrNotFound: the project has no limit, or may
	// not deploy to the host, or the host never had a web server.
	SaveLogCheck(ctx context.Context, hostID uuid.UUID, slug string, in LogCheck) (projectID *uuid.UUID, saved bool, err error)
	// ListLogChecks is every live host the project may deploy to.
	ListLogChecks(ctx context.Context, projectID uuid.UUID) ([]HostLogChecks, error)
	// ForgetLogTails empties the saved lines of deploys with a line older than
	// keepDays, or than the project's limit when that is shorter. The rows stay.
	ForgetLogTails(ctx context.Context, now time.Time, keepDays int) (int64, error)
}
