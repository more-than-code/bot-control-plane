package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Reports about Deploybot itself (api-v1 v1.115, migration 0071, spec
// docs/spec-support-agent.md, step 1). Sending, adding and deleting go through
// the kit's feedback.Sender over each store's FeedbackReports; these are the
// reads the kit has no words for.

// SentReport is a report a person sent. Its text is redacted.
type SentReport struct {
	// ID is the report's id from the browser, unique for its user only.
	ID         string
	Kind       string
	Title      string
	Details    string
	Client     string
	Route      string
	AppVersion string
	Source     string
	// Reference is Defect Drainer's code for the report, or "".
	Reference string
	ItemID    string
	CreatedAt time.Time
	Deleted   bool
}

// FoundReport is a report with who sent it, for the server's owner only.
type FoundReport struct {
	SentReport
	UserID    uuid.UUID
	UserName  string
	UserEmail string
}

// ReportStore is implemented by both stores.
type ReportStore interface {
	// GetReport is the user's report, deleted or not, or ErrNotFound.
	GetReport(ctx context.Context, userID uuid.UUID, id string) (SentReport, error)
	// ListReports is the user's reports that are not deleted, newest first,
	// at most limit, and the cursor of the next page or nil.
	ListReports(ctx context.Context, userID uuid.UUID, limit int, cursor *Cursor) ([]SentReport, *Cursor, error)
	// ReportsByCode is every report with this code, newest first. Codes are
	// Defect Drainer's: almost always one.
	ReportsByCode(ctx context.Context, code string) ([]FoundReport, error)
}
