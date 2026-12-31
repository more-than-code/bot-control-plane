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

// Run kinds (test and restore since v1.92, migration 0056; check since
// v1.93, migration 0057).
const (
	RunBackup = "backup"
	// RunTest restores a backup into a Postgres of the run's own.
	RunTest = "test"
	// RunRestore replaces schemas of the database with a backup. Its own
	// file is the safety backup of what it replaced.
	RunRestore = "restore"
	// RunCheck looks whether anybody wrote to a database since the backup of
	// its final move began. It stores nothing.
	RunCheck = "check"
)

// StepSettle is a restore whose outcome was lost: its next task only finds
// out which data the database holds.
const StepSettle = "settle"

// How often a database's newest backup is tested.
const (
	TestOff    = "off"
	TestWeekly = "weekly"
)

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
// URLKey name the env key that holds the connection URL, ReadURLSet and
// ReadURLKey the one of a login that can only read, both "" without one.
type DatabaseSettings struct {
	HostID         uuid.UUID
	URLSet         string
	URLKey         string
	ReadURLSet     string
	ReadURLKey     string
	Network        string
	Networks       []string
	Schemas        []string
	Schedule       schedule.Rule
	KeepHourlyDays int
	KeepDailyDays  int
	// Test is TestOff or TestWeekly.
	Test string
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
	// SourceChangedAt is the last change of the secret, host, networks or
	// schemas: for a while after it nothing old is deleted. A network counts
	// because the same host name can be another database there.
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
	// JobsOff: the project turned database jobs off (api-v1 v1.152). Read, never
	// written.
	JobsOff bool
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
		if old.URLSet != in.URLSet || old.URLKey != in.URLKey || old.HostID != in.HostID ||
			old.Network != in.Network || !slices.Equal(old.Networks, in.Networks) || !slices.Equal(old.Schemas, in.Schemas) {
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
	// SourceRunID is the backup that a test or a restore reads, nil once that
	// run's row is gone. SourceAt is when it was made, nil for a backup.
	SourceRunID *uuid.UUID
	SourceAt    *time.Time
	// Step is "" or StepSettle.
	Step string
	// Held is the services a restore stops. Holding is true until they were
	// started again: nobody else may start them meanwhile.
	Held    []HeldService
	Holding bool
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

// What became of a held service.
const (
	// HeldStopped: this restore stopped it, or was about to.
	HeldStopped = "stopped"
	// HeldStarted: started again.
	HeldStarted = "started"
	// HeldNotStarted: the host could not start it again.
	HeldNotStarted = "not_started"
	// HeldIdle: it was not running.
	HeldIdle = "idle"
	// HeldLeft: it stays stopped, because its database moved.
	HeldLeft = "left"
)

// HeldService is one container of a catalog entry that a restore stops.
// State is "" before that.
type HeldService struct {
	EntryID  uuid.UUID `json:"entry_id"`
	Name     string    `json:"name"`
	HostID   uuid.UUID `json:"host_id"`
	HostName string    `json:"host_name"`
	State    string    `json:"state,omitempty"`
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
	Reason string
	Code   string
	// Names is the roles, extensions or tables that Reason is about.
	Names          []string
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

// RequestTypeRestore and RequestTypeMove are the requests to restore a backup
// and to move a database, in the same list.
const (
	RequestTypeRestore = "restore"
	RequestTypeMove    = "move"
)

const (
	// DatabaseRequestSetup asks to add a database or change its settings.
	DatabaseRequestSetup = "setup"
	// DatabaseRequestRestore asks to restore a backup into a database.
	DatabaseRequestRestore = "restore"
	// DatabaseRequestMove asks to copy another database into a database.
	DatabaseRequestMove = "move"
)

// DatabaseRequestTTL is how long a database request can be approved.
const DatabaseRequestTTL = 24 * time.Hour

// ErrTooManyDatabaseRequests is a create when the user already has
// MaxOpenRequests open database requests.
var ErrTooManyDatabaseRequests = errors.New("too many open database requests; answer or wait for the ones you have")

// ErrServiceHeld is a run that would stop a service which another run holds.
var ErrServiceHeld = errors.New("another restore or move has already stopped one of these services")

// DatabaseRequest is a proposal about the database Name: Settings to add or
// change it, Restore to restore a backup into it, Move to move another
// database into it.
type DatabaseRequest struct {
	RequestMeta
	Kind     string
	Name     string
	Settings DatabaseSettings
	Restore  *DatabaseRestore
	Move     *DatabaseMoveAsk
}

// DatabaseRestore names the backup, and the services suggested to be stopped.
type DatabaseRestore struct {
	RunID    uuid.UUID `json:"run_id"`
	Services []string  `json:"services"`
}

// DatabaseMoveAsk names the database to move, how, and the services suggested
// to be stopped, which are of that database's project.
type DatabaseMoveAsk struct {
	SourceID uuid.UUID `json:"source_id"`
	Mode     string    `json:"mode"`
	Services []string  `json:"services"`
}

// Modes of a move.
const (
	// MoveRehearsal copies while the services keep running.
	MoveRehearsal = "rehearsal"
	// MoveFinal stops them first, and they stay stopped after a good move.
	MoveFinal = "final"
)

// DatabaseMove copies the database SourceID into TargetID (migration 0057):
// a backup of the source, a restore into the target and, when it is final, a
// check of the source, each a run of its own. The backup run holds the
// services until the move ends. State is a run's, without RunQueued. Marks are
// backup.Result.Marks.
type DatabaseMove struct {
	ID           uuid.UUID
	SourceID     uuid.UUID
	TargetID     uuid.UUID
	Mode         string
	BackupRunID  uuid.UUID
	RestoreRunID uuid.UUID
	CheckRunID   uuid.UUID
	SourceMarks  string
	TargetMarks  string
	CreatedAt    time.Time
	RequestedBy  *uuid.UUID
	Via          string
	State        string
	Reason       string
	FinishedAt   *time.Time
}

// Has reports whether run is one of the move's own.
func (m DatabaseMove) Has(run uuid.UUID) bool {
	return run == m.BackupRunID || run == m.RestoreRunID || run == m.CheckRunID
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
	// ListHostDatabases is the live databases with their settings on a host, of
	// projects only, nil for any, by project and name (api-v1 v1.151).
	ListHostDatabases(ctx context.Context, hostID uuid.UUID, projects []uuid.UUID) ([]Database, error)
	// GetDatabase is one database of a live project, or ErrNotFound.
	GetDatabase(ctx context.Context, projectID uuid.UUID, name string) (Database, error)
	// DatabaseByID also finds a removed one.
	DatabaseByID(ctx context.Context, id uuid.UUID) (Database, error)
	// PutDatabase stores in.Merged of the row with its project and name, and
	// reports whether it is new. A deleted project is ErrNotFound.
	PutDatabase(ctx context.Context, in Database) (Database, bool, error)
	// RemoveDatabase removes the database and its waiting run. The row stays
	// until its files are gone (PruneDatabases). A restore that waits in
	// StepSettle ends as failed with reason unknown instead: it has files and
	// holds services.
	RemoveDatabase(ctx context.Context, projectID uuid.UUID, name string, by uuid.UUID, at time.Time) error
	// ListScheduledDatabases is every live database whose schedule is on and
	// whose project has not turned database jobs off.
	ListScheduledDatabases(ctx context.Context) ([]Database, error)
	// ListGoneDatabases is every removed database, or database of a removed
	// project, with a file that may be in the storage.
	ListGoneDatabases(ctx context.Context) ([]Database, error)
	// ListBackedUpDatabases is every database, removed ones too, with a file that
	// may be in the storage (api-v1 v1.144).
	ListBackedUpDatabases(ctx context.Context) ([]Database, error)
	// SetNextRun moves the schedule on.
	SetNextRun(ctx context.Context, id uuid.UUID, next time.Time) error

	// QueueRun adds a waiting run. A database that has a waiting or running
	// one, or is in a running move that run is not part of, is ErrConflict, a
	// removed one ErrNotFound. A service in run.Held that another run holds is
	// ErrServiceHeld.
	QueueRun(ctx context.Context, run DatabaseRun) error
	// GetRun is one run, or ErrNotFound.
	GetRun(ctx context.Context, id uuid.UUID) (DatabaseRun, error)
	// ListRuns is a database's newest runs of kind, "" for any, newest first.
	ListRuns(ctx context.Context, databaseID uuid.UUID, kind string, limit int) ([]DatabaseRun, error)
	// LastEndedTest is a database's newest restore test that ended, for a
	// reason other than those in except, or ErrNotFound.
	LastEndedTest(ctx context.Context, databaseID uuid.UUID, except []string) (DatabaseRun, error)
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
	// it may have a container and, unless it is a test or a check, files. A
	// run that is not waiting is ErrNotFound.
	StartRun(ctx context.Context, id, hostID uuid.UUID, in RunStart) error
	// RequeueRun turns a running run back into a waiting one: its task never
	// reached the host, so there is no container and no file.
	RequeueRun(ctx context.Context, id uuid.UUID, wait string) error
	// UnsettleRun turns a running restore whose outcome is not known into a
	// waiting one in StepSettle. It keeps its files, container and services,
	// and the first reason it is given.
	UnsettleRun(ctx context.Context, id uuid.UUID, reason, wait string) error
	// SetRunHeld stores what became of a run's held services.
	SetRunHeld(ctx context.Context, id uuid.UUID, held []HeldService, holding bool) error
	// ListHoldingRuns is every ended run that still holds services.
	ListHoldingRuns(ctx context.Context) ([]DatabaseRun, error)
	// EntryHeld is the run that holds a catalog entry, or ErrNotFound.
	EntryHeld(ctx context.Context, entryID uuid.UUID) (DatabaseRun, error)
	// FinishRun ends a waiting or running run: good when in.Reason is "".
	// An ended run is ErrNotFound.
	FinishRun(ctx context.Context, id uuid.UUID, in RunFinish, at time.Time) error
	// RunFilesGone and RunCleaned record that a run's files or container are gone.
	RunFilesGone(ctx context.Context, id uuid.UUID) error
	RunCleaned(ctx context.Context, id uuid.UUID) error
	// ListRunCleanups is every ended run whose container may still be on its host.
	ListRunCleanups(ctx context.Context) ([]DatabaseRun, error)
	// PruneDatabases deletes what nothing needs any more: runs that ended
	// before before and have neither file nor container and hold no service,
	// moves that ended before before, then gone databases whose runs (also of SQL) have none
	// of these and whose moves have ended and hold nothing, then retired
	// storages without a run. The log tail of an older run that keeps its file
	// is cleared.
	PruneDatabases(ctx context.Context, before time.Time) error

	// CreateDatabaseRequest stores a pending request, as CreateValueRequest
	// does: one open request per user, project and name.
	CreateDatabaseRequest(ctx context.Context, hash []byte, in DatabaseRequest) error
	GetDatabaseRequest(ctx context.Context, hash []byte) (DatabaseRequest, error)
	// ApproveDatabaseRequest marks a pending request of userID approved and
	// stores in as PutDatabase does, both or neither.
	ApproveDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, in Database) (Database, bool, error)
	// ApproveRestoreRequest marks a pending restore request of userID approved
	// and queues run as QueueRun does, both or neither.
	ApproveRestoreRequest(ctx context.Context, hash []byte, userID uuid.UUID, run DatabaseRun) error
	// ApproveMoveRequest marks a pending move request of userID approved,
	// starts move and queues its backup run, all or nothing. A waiting or
	// running run or move of either database is ErrConflict.
	ApproveMoveRequest(ctx context.Context, hash []byte, userID uuid.UUID, move DatabaseMove, backup DatabaseRun) error
	DeclineDatabaseRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error

	// GetMove is one move, or ErrNotFound.
	GetMove(ctx context.Context, id uuid.UUID) (DatabaseMove, error)
	// MoveOfRun is the move that a run is part of, or ErrNotFound.
	MoveOfRun(ctx context.Context, runID uuid.UUID) (DatabaseMove, error)
	// LastMoveInto is the newest move into a database, or ErrNotFound.
	LastMoveInto(ctx context.Context, targetID uuid.UUID) (DatabaseMove, error)
	// ListRunningMoves is every running move, oldest first.
	ListRunningMoves(ctx context.Context) ([]DatabaseMove, error)
	// MoveMarks is what the target was like after the last move from source
	// loaded it, or "": it was never loaded, or a good final move made it the
	// live database.
	MoveMarks(ctx context.Context, sourceID, targetID uuid.UUID) (string, error)
	// SetMoveMarks stores the marks that the backup or the restore of a
	// running move reported. Any other run is ErrNotFound.
	SetMoveMarks(ctx context.Context, runID uuid.UUID, marks string) error
	// FinishMove ends a running move: good when reason is "". An ended one is
	// ErrNotFound.
	FinishMove(ctx context.Context, id uuid.UUID, reason string, at time.Time) error
}
