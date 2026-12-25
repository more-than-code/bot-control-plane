package store

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
)

// Database backups (api-v1 v1.91, migration 0055, spec
// docs/spec-database-backup.md).

// How a backup reaches the database.
const (
	// DatabaseNetworkHost: Postgres listens on the host itself.
	DatabaseNetworkHost = "host"
	// DatabaseNetworkProject: Postgres is a container of the project.
	DatabaseNetworkProject = "project"
)

// Ranges of keep (rule "keep" of the spec).
const (
	KeepHourlyDaysMax = 7
	KeepDailyDaysMax  = 90
)

// RunBackup is the only run kind of v1.91.
const RunBackup = "backup"

// What started a run.
const (
	RunBySchedule = "schedule"
	RunByPerson   = "manual"
)

// Run states.
const (
	RunQueued    = "queued"
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
)

var databaseNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)

// ValidDatabaseName is the name rule: it becomes part of a container name,
// so the agent's own suffixes are refused.
func ValidDatabaseName(name string) bool {
	return databaseNameRe.MatchString(name) && !strings.HasSuffix(name, "-") &&
		!strings.HasSuffix(name, "-prev") && !strings.HasSuffix(name, "-old")
}

// BackupEntryPrefix starts the entry name of every backup run. No catalog
// entry may use it, and no list of containers shows such a container.
const BackupEntryPrefix = "deploybot-backup-"

// BackupStorage is where an organization's backups go. The secret is sealed.
// RecoveryRecipient is the public half of the organization's recovery key.
type BackupStorage struct {
	ID                uuid.UUID
	OrgID             uuid.UUID
	Endpoint          string
	Region            string
	Bucket            string
	KeyID             string
	Nonce             []byte
	Ciphertext        []byte
	KeyVersion        int
	RecoveryRecipient string
	CreatedAt         time.Time
	CreatedBy         uuid.UUID
}

// DatabaseSettings is what a person sets on a project's database. URLSet and
// URLKey name the secret that holds the connection URL.
type DatabaseSettings struct {
	HostID         uuid.UUID
	URLSet         string
	URLKey         string
	Network        string
	Networks       []string
	Schemas        []string
	Schedule       schedule.Rule
	KeepHourlyDays int
	KeepDailyDays  int
}

// Database is one database of a project. Recipient is the public half of its
// own key. Nonce, Ciphertext and KeyVersion seal the private half. The key is
// made once and kept until the last file it opens is gone.
type Database struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	DatabaseSettings
	Recipient  string
	Nonce      []byte
	Ciphertext []byte
	KeyVersion int
	NextRunAt  *time.Time
	// ScheduledSince is when the schedule was last switched on.
	ScheduledSince *time.Time
	// SourceChangedAt is the last change of the secret, host, or schemas: for
	// a while after it nothing old is deleted.
	SourceChangedAt *time.Time
	CreatedAt       time.Time
	CreatedBy       uuid.UUID
	UpdatedAt       time.Time
	UpdatedBy       uuid.UUID
	// OrgID and ProjectSlug are read with the row, never written.
	OrgID       uuid.UUID
	ProjectSlug string
	// Gone: the database or its project was removed. Read, never written.
	Gone bool
}

// Merged is the row a PutDatabase of in leaves: old's identity and key with
// in's settings, or in itself when there is no old row. A new database gets
// its first backup at once.
func (in Database) Merged(old *Database) Database {
	out, at := in, in.UpdatedAt
	if old != nil {
		out = *old
		out.DatabaseSettings = in.DatabaseSettings
		out.UpdatedAt, out.UpdatedBy = in.UpdatedAt, in.UpdatedBy
		if old.URLSet != in.URLSet || old.URLKey != in.URLKey || old.HostID != in.HostID || !slices.Equal(old.Schemas, in.Schemas) {
			out.SourceChangedAt = &at
		}
		if old.Schedule == in.Schedule {
			return out
		}
	}
	if in.Schedule.Every == schedule.Off {
		out.NextRunAt, out.ScheduledSince = nil, nil
		return out
	}
	if old == nil || old.ScheduledSince == nil {
		out.ScheduledSince = &at
	}
	next := at
	if old != nil {
		next = in.Schedule.Next(at, old.ID.String())
	}
	out.NextRunAt = &next
	return out
}

// DatabaseRun is one run of a database.
type DatabaseRun struct {
	ID         uuid.UUID
	DatabaseID uuid.UUID
	Kind       string
	Trigger    string
	State      string
	// Wait says why a queued run has not started, "" for no reason yet.
	Wait   string
	HostID uuid.UUID
	RunStart
	CreatedAt   time.Time
	RequestedBy *uuid.UUID
	Via         string
	FinishedAt  *time.Time
	RunFinish
	// Stored: a file of this run may be in the storage.
	Stored bool
	// Cleanup: a container of this run may be on the host.
	Cleanup bool
}

// RunStart is what a run gets when it starts.
type RunStart struct {
	StorageID  *uuid.UUID
	ObjectKey  string
	TaskID     *uuid.UUID
	StartedAt  *time.Time
	LimitSec   int
	DeadlineAt *time.Time
}

// RunFinish is a run's outcome. Reason is "" for a good run.
type RunFinish struct {
	Reason         string
	Code           string
	Bytes          int64
	SHA256         string
	ManifestBytes  int64
	ManifestSHA256 string
	ServerVersion  int
	Tables         int
	Rows           int64
	Skipped        int
	OtherSchemas   []string
	OtherTotal     int
	// LargeObjects is how many the database holds; none is in the backup.
	LargeObjects int
	LogTail      []string
}

// RequestTypeDatabase is a database request in the open-requests list.
const RequestTypeDatabase = "database"

// DatabaseRequestSetup asks to add a database or change its settings.
const DatabaseRequestSetup = "setup"

// DatabaseRequestTTL is how long a database request can be approved.
const DatabaseRequestTTL = 24 * time.Hour

// ErrTooManyDatabaseRequests is a create when the user already has
// MaxOpenRequests open database requests.
var ErrTooManyDatabaseRequests = errors.New("too many open database requests; answer or wait for the ones you have")

// DatabaseRequest is an agent's proposal to add or change the database Name.
type DatabaseRequest struct {
	RequestMeta
	Kind     string
	Name     string
	Settings DatabaseSettings
}

// DatabaseStore keeps the backup storage of organizations, the databases of
// projects, their runs and the requests about them.
type DatabaseStore interface {
	// GetBackupStorage is the organization's current storage, or ErrNotFound.
	GetBackupStorage(ctx context.Context, orgID uuid.UUID) (BackupStorage, error)
	// BackupStorageByID is a storage, current or retired.
	BackupStorageByID(ctx context.Context, id uuid.UUID) (BackupStorage, error)
	// SetBackupStorage makes in the organization's storage and retires the
	// one before it.
	SetBackupStorage(ctx context.Context, in BackupStorage) error
	// RetireBackupStorage leaves the organization without a storage. Without
	// one it is ErrNotFound.
	RetireBackupStorage(ctx context.Context, orgID uuid.UUID, at time.Time) error

	// ListDatabases is a project's databases by name.
	ListDatabases(ctx context.Context, projectID uuid.UUID) ([]Database, error)
	// GetDatabase is one database of a live project, or ErrNotFound.
	GetDatabase(ctx context.Context, projectID uuid.UUID, name string) (Database, error)
	// DatabaseByID also finds a removed one.
	DatabaseByID(ctx context.Context, id uuid.UUID) (Database, error)
	// PutDatabase stores in.Merged of the row with its project and name, and
	// reports whether it is new. A deleted project is ErrNotFound.
	PutDatabase(ctx context.Context, in Database) (Database, bool, error)
	// RemoveDatabase removes the database and its waiting run. The row stays
	// until its files are gone (PruneDatabases).
	RemoveDatabase(ctx context.Context, projectID uuid.UUID, name string, by uuid.UUID, at time.Time) error
	// ListScheduledDatabases is every live database whose schedule is on.
	ListScheduledDatabases(ctx context.Context) ([]Database, error)
	// ListGoneDatabases is every removed database, or database of a removed
	// project, with a file that may be in the storage.
	ListGoneDatabases(ctx context.Context) ([]Database, error)
	// SetNextRun moves the schedule on.
	SetNextRun(ctx context.Context, id uuid.UUID, next time.Time) error

	// QueueRun adds a waiting run. A database that has a waiting or running
	// one is ErrConflict, a removed one ErrNotFound.
	QueueRun(ctx context.Context, run DatabaseRun) error
	// ListRuns is a database's newest runs, newest first.
	ListRuns(ctx context.Context, databaseID uuid.UUID, limit int) ([]DatabaseRun, error)
	// ListActiveRuns is every waiting and running run, oldest first.
	ListActiveRuns(ctx context.Context) ([]DatabaseRun, error)
	// ListStoredRuns is a database's finished runs whose file may be in the
	// storage, newest first.
	ListStoredRuns(ctx context.Context, databaseID uuid.UUID) ([]DatabaseRun, error)
	// CountManualRuns counts the runs people or agents asked for since since.
	CountManualRuns(ctx context.Context, databaseID uuid.UUID, since time.Time) (int, error)
	// RunByTask is the run whose task is taskID on hostID, or ErrNotFound.
	RunByTask(ctx context.Context, hostID, taskID uuid.UUID) (DatabaseRun, error)
	// SetRunWait says why a waiting run has not started.
	SetRunWait(ctx context.Context, id uuid.UUID, wait string) error
	// StartRun turns a waiting run into a running one on hostID; from now on
	// it may have a container and files. A run that is not waiting is
	// ErrNotFound.
	StartRun(ctx context.Context, id, hostID uuid.UUID, in RunStart) error
	// RequeueRun turns a running run back into a waiting one: its task never
	// reached the host, so there is no container and no file.
	RequeueRun(ctx context.Context, id uuid.UUID, wait string) error
	// FinishRun ends a waiting or running run: good when in.Reason is "".
	// An ended run is ErrNotFound.
	FinishRun(ctx context.Context, id uuid.UUID, in RunFinish, at time.Time) error
	// RunFilesGone and RunCleaned record that a run's files or container are gone.
	RunFilesGone(ctx context.Context, id uuid.UUID) error
	RunCleaned(ctx context.Context, id uuid.UUID) error
	// ListRunCleanups is every ended run whose container may still be on its host.
	ListRunCleanups(ctx context.Context) ([]DatabaseRun, error)
	// PruneDatabases deletes what nothing needs any more: runs that ended
	// before before and have neither file nor container, then gone databases
	// whose runs have neither, then retired storages without a run. The log
	// tail of an older run that keeps its file is cleared.
	PruneDatabases(ctx context.Context, before time.Time) error

	// CreateDatabaseRequest stores a pending request, as CreateValueRequest
	// does: one open request per user, project and name.
	CreateDatabaseRequest(ctx context.Context, hash []byte, in DatabaseRequest) error
	GetDatabaseRequest(ctx context.Context, hash []byte) (DatabaseRequest, error)
	// ApproveDatabaseRequest marks a pending request of userID approved and
	// stores in as PutDatabase does, both or neither.
	ApproveDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, in Database) (Database, bool, error)
	DeclineDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
}
