package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Emails about host problems (api-v1 v1.95, migration 0058, spec
// docs/spec-host-problem-emails.md).

// ProblemEmailKeep is how long a ProblemEmail is kept after its last try.
const ProblemEmailKeep = 30 * 24 * time.Hour

// ProblemRecipient is one person who may get emails about an org's hosts.
type ProblemRecipient struct {
	OrgID  uuid.UUID
	UserID uuid.UUID
	Email  string
	// Language is the person's saved one, "" when none is.
	Language string
}

// ProblemEmail is the newest problem on (Kind, Subject) that an email to
// UserID was tried for. SentAt is nil until the provider accepted one.
type ProblemEmail struct {
	UserID    uuid.UUID
	Kind      string
	Subject   string
	ProblemID uuid.UUID
	Tries     int
	TriedAt   time.Time
	SentAt    *time.Time
}

// ProblemEmailStore is implemented by both stores.
type ProblemEmailStore interface {
	// ProblemEmailsOn is the user's switch.
	ProblemEmailsOn(ctx context.Context, userID uuid.UUID) (bool, error)
	SetProblemEmails(ctx context.Context, userID uuid.UUID, on bool) error
	// ListProblemRecipients is the owners and admins of the live orgs in
	// orgIDs whose switch is on, whose address is proven and who are not
	// disabled, by user then org.
	ListProblemRecipients(ctx context.Context, orgIDs []uuid.UUID) ([]ProblemRecipient, error)
	ListProblemEmails(ctx context.Context, userIDs []uuid.UUID) ([]ProblemEmail, error)
	// RecordProblemEmails replaces each row's (user, kind, subject).
	RecordProblemEmails(ctx context.Context, rows []ProblemEmail) error
	// PruneProblemEmails deletes rows last tried before before.
	PruneProblemEmails(ctx context.Context, before time.Time) error
}
