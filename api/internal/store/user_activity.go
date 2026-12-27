package store

import "time"

// How far each user got (api-v1 v1.113, migration 0069, spec
// docs/spec-user-activity.md). The stores answer facts read from records that
// exist for other reasons; the API turns them into words.

// UserProgress is what one account did itself. A nil time is a step not
// reached. Rows that are cleaned up (enrol requests after a day, the grants
// of a password reset, the deploys of a deleted service) are read from the
// audit log, so a step never goes back.
type UserProgress struct {
	EmailConfirmedAt *time.Time
	AgentConnectedAt *time.Time
	ProjectMadeAt    *time.Time
	HostConnectedAt  *time.Time
	ServiceAddedAt   *time.Time
	DeployWorkedAt   *time.Time
	// Hosts counts live hosts of the organizations the account owns or
	// administers.
	Hosts int
	// DeploysOK is every deploy it started that succeeded.
	DeploysOK int
	// LastActionAt is its newest audit row.
	LastActionAt *time.Time
	// Failed is its failed deploys since a given time and since its last
	// deploy that ended well. Refused is its refused actions since then.
	Failed  DeployFailures
	Refused []RefusedAction
}

// DeployFailures are deploys that did not end well. LastOutcome is an
// image_deploys outcome.
type DeployFailures struct {
	Count       int
	LastAt      time.Time
	LastOutcome string
}

// RefusedAction is one audit action refused with one error code.
type RefusedAction struct {
	Action string
	Code   string
	Count  int
	LastAt time.Time
}

// UserActivity is one account in full.
type UserActivity struct {
	User ListedUser
	// Agents are the client names of its AI agents, newest first, repeats
	// left out.
	Agents        []string
	Orgs          int
	Services      int
	DeploysFailed int
	// Hosts holds only the fields a status needs: ID and AlwaysOn.
	Hosts []Host
	// Projects are the live ones it is a member of and the deleted ones it
	// made, newest first.
	Projects []UserProject
	// Days are its audit rows by UTC day, newest day first.
	Days []ActionCount
}

// UserProject is a project of the account. Role is empty when it is no
// longer a member.
type UserProject struct {
	Name     string
	Org      string
	Role     string
	Hosts    int
	Services int
	MadeAt   time.Time
	Deleted  bool
}

// ActionCount is how often one audit action happened on one day through one
// channel. Failed is how many of them were refused or ended with an error.
type ActionCount struct {
	Day    time.Time
	Action string
	Via    string
	Count  int
	Failed int
}

// EmailConfirmedAt is when u's address was confirmed: the audited time, or
// the day it joined for a sign-in that came with a confirmed address.
func EmailConfirmedAt(u ListedUser, audited *time.Time) *time.Time {
	if !u.Verified {
		return nil
	}
	if audited != nil {
		return audited
	}
	joined := u.JoinedAt
	return &joined
}
