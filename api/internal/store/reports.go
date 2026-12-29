package store

import (
	"context"
	"errors"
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
	// Additions are what the person added later, oldest first, and Pictures
	// the ids of the small copies of the pictures that went with the report
	// (v1.136), in the order sent. Only ListReports fills them.
	Additions []ReportAddition
	Pictures  []uuid.UUID
}

// ReportAddition is a note a person added to a report, redacted, or "" when
// only pictures were added.
type ReportAddition struct {
	Note      string
	CreatedAt time.Time
	Pictures  []uuid.UUID
}

// NewReportPicture is a small copy to keep (api-v1 v1.136, migration 0084). ID
// is also the file's name in storage, Size that of the sealed file, and FileKey
// the sealed key that opens it: never logged or answered.
type NewReportPicture struct {
	ID      uuid.UUID
	Size    int
	FileKey string
}

// ReportPictureLimits are the most bytes the copies may take together.
type ReportPictureLimits struct{ Person, All int64 }

// What SaveReportPictures answers when it kept nothing.
var (
	// ErrPicturesKept: this report or addition has its copies already, or it is
	// deleted or was never stored.
	ErrPicturesKept       = errors.New("no pictures to keep")
	ErrPicturesPersonFull = errors.New("the person's copies are at their limit")
	ErrPicturesFull       = errors.New("the server's copies are at their limit")
)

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
	// at most limit, with their additions, and the cursor of the next page or
	// nil.
	ListReports(ctx context.Context, userID uuid.UUID, limit int, cursor *Cursor) ([]SentReport, *Cursor, error)
	// ReportsByCode is every report with this code, newest first. Codes are
	// Defect Drainer's: almost always one.
	ReportsByCode(ctx context.Context, code string) ([]FoundReport, error)
	ReportPictureStore
}

// ReportPictureStore holds what is known of the small copies (api-v1 v1.136);
// the files themselves are in storage.
type ReportPictureStore interface {
	// SaveReportPictures keeps all of pictures, for the report or, with an
	// additionID, for that addition, or none of them and says why.
	SaveReportPictures(ctx context.Context, userID uuid.UUID, reportID, additionID string, pictures []NewReportPicture, limits ReportPictureLimits, at time.Time) error
	// ReportPictureKey is the sealed key of the user's own picture, or
	// ErrNotFound.
	ReportPictureKey(ctx context.Context, userID uuid.UUID, reportID string, id uuid.UUID) (string, error)
	// DropReportPicture forgets a picture. Its file is to be deleted, but not
	// before since: it may still be arriving.
	DropReportPicture(ctx context.Context, id uuid.UUID, since time.Time) error
	// FilesToDelete are at most limit files that no picture needs any more.
	FilesToDelete(ctx context.Context, now time.Time, limit int) ([]uuid.UUID, error)
	// FilesDeleted takes files off that list.
	FilesDeleted(ctx context.Context, ids []uuid.UUID) error
}
