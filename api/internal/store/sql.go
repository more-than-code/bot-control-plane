package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// SQL on the databases of projects (api-v1 v1.129, migration 0081, spec
// docs/spec-sql-runs.md). The kinds of a run are backup.QueryRead and so on,
// its states those of a DatabaseRun.

const (
	// SQLRequestTTL is how long a SQL request can be answered.
	SQLRequestTTL = 24 * time.Hour
	// SQLAccessFor is how long an approved access lasts. It is never extended.
	SQLAccessFor = 30 * time.Minute
)

// Kinds of a SQL request.
const (
	SQLRequestAccess = "access" // to read one database
	SQLRequestChange = "change" // to run statements that change data
)

// The login a run uses.
const (
	SQLLoginFull = "full" // of url_ref
	SQLLoginRead = "read" // of read_url_ref
)

var (
	// ErrTooManySQLRequests is a create when the user already has
	// MaxOpenRequests pending SQL requests.
	ErrTooManySQLRequests = errors.New("too many open SQL requests; answer or wait for the ones you have")
	// ErrDatabaseReplaced is a run on a database that a restore or a move is
	// replacing, or is about to.
	ErrDatabaseReplaced = errors.New("a restore or move of this database is waiting or running")
)

// SQLRun is one run of statements.
type SQLRun struct {
	ID         uuid.UUID
	DatabaseID uuid.UUID
	UserID     *uuid.UUID // nil once the account is gone
	// GrantID is the agent's connection that started or proposed the run, nil
	// when there is none and once it is gone. Via says who started it.
	GrantID *uuid.UUID
	// SessionID is the sign-in of a person's run, nil for an agent's.
	SessionID *uuid.UUID
	// RequestHash is the access or the proposal it ran under.
	RequestHash []byte
	Via         string
	Kind        string
	SQL         string // "" for the list of tables
	Login       string
	// SeenHash names the settings and the login's secret at the start.
	SeenHash  string
	State     string
	Wait      string
	HostID    uuid.UUID
	CreatedAt time.Time
	SQLStart
	JobReadAt  *time.Time
	FinishedAt *time.Time
	SQLFinish
	// Cleanup: the host may still have the container.
	Cleanup bool
	// UserEmail, UserName and ClientName are read with the row.
	UserEmail, UserName, ClientName string
}

// Writes reports whether the run may change data, also when it is rolled back
// at the end. Such a run uses the database's full login.
func (r SQLRun) Writes() bool { return SQLWrites(r.Kind) }

// SQLWrites is SQLRun.Writes for a kind of run.
func SQLWrites(kind string) bool { return kind == "try" || kind == "change" }

// Agent reports whether an agent started the run. A change that a person
// approved is the person's own, with the connection that proposed it.
func (r SQLRun) Agent() bool { return r.Via != "console" }

// SQLUnknown is the reason of a change that may or may not be kept
// (backup.ReasonUnknown).
const SQLUnknown = "unknown"

// SQLStart is what a run gets when it starts. JobHash is the SHA-256 of the
// container's one-time token, nil once its answer is in.
type SQLStart struct {
	JobHash    []byte
	TaskID     *uuid.UUID
	StartedAt  *time.Time
	DeadlineAt *time.Time
}

// SQLFinish is a run's outcome. Reason is "" for a good run.
type SQLFinish struct {
	Reason  string
	Code    string
	Message string // Postgres's own text, which can quote a row
	// Statement and Position are where in the text the error is, from 1.
	Statement  int
	Position   int
	Privileged *bool // nil when the program did not get to see the login
	Unguarded  bool
	Statements []SQLStatement
	Result     *SealedResult // written by FinishSQLRun, read by TakeSQLResult only
}

// SQLStatement is what is kept about one statement that succeeded.
type SQLStatement struct {
	Rows     int    `json:"rows"`
	Cut      bool   `json:"cut,omitempty"`
	Affected *int64 `json:"affected,omitempty"`
	MS       int64  `json:"ms"`
}

// SealedResult is the rows of a run, for Until at most.
type SealedResult struct {
	Nonce, Ciphertext []byte
	KeyVersion        int
	Until             time.Time
}

// SQLRequest is one agent connection asking for something on one database.
type SQLRequest struct {
	RequestMeta
	Hash       []byte
	DatabaseID uuid.UUID
	GrantID    uuid.UUID
	Kind       string
	SQL        string // of a change
	Login      string
	// SeenHash is SQLRun.SeenHash of what the person was shown.
	SeenHash string
	// AllowedUntil is set by the approval of an access; EndedAt when it ended
	// before that.
	AllowedUntil *time.Time
	EndedAt      *time.Time
	// The rest is read with the row. Gone: the database was removed.
	DatabaseName string
	Gone         bool
	ClientName   string
	ConnectedAt  time.Time
	LastUsedAt   *time.Time
	GrantRevoked bool
}

// StateAt is the request's state at a time. UnlockEnded is an access that is
// over.
func (r SQLRequest) StateAt(at time.Time) string {
	void := r.GrantRevoked || r.Gone
	switch {
	case r.AllowedUntil != nil && (void || r.EndedAt != nil || !at.Before(*r.AllowedUntil)):
		return UnlockEnded
	case r.State == RequestPending && void:
		return RequestExpired
	}
	return r.RequestMeta.StateAt(at)
}

// OpenErr is nil for a request that can be answered at at.
func (r SQLRequest) OpenErr(at time.Time) error {
	switch r.StateAt(at) {
	case RequestPending:
		return nil
	case RequestExpired:
		return ErrRequestExpired
	default:
		return ErrRequestUsed
	}
}

// SQLStore keeps the SQL runs of databases and the requests about them.
type SQLStore interface {
	// QueueSQLRun adds a waiting run. A database with a waiting or running one
	// is ErrConflict, one that a restore or a move is about to replace, or is
	// replacing, ErrDatabaseReplaced, a removed one ErrNotFound.
	QueueSQLRun(ctx context.Context, run SQLRun) error
	GetSQLRun(ctx context.Context, id uuid.UUID) (SQLRun, error)
	// ListSQLRuns is a database's newest runs of statements, newest first, of
	// one agent connection when grantID is set. The lists of tables are left out.
	ListSQLRuns(ctx context.Context, databaseID uuid.UUID, grantID *uuid.UUID, limit int) ([]SQLRun, error)
	// ListActiveSQLRuns is every waiting and running run, oldest first.
	ListActiveSQLRuns(ctx context.Context) ([]SQLRun, error)
	// CountSQLRuns counts the runs of agents, or of people, since since.
	CountSQLRuns(ctx context.Context, databaseID uuid.UUID, agents bool, since time.Time) (int, error)
	// LoginPrivileged is what the newest run that saw the login of seenHash
	// said about it, nil when none did.
	LoginPrivileged(ctx context.Context, databaseID uuid.UUID, seenHash string) (*bool, error)
	SetSQLRunWait(ctx context.Context, id uuid.UUID, wait string) error
	// StartSQLRun turns a waiting run into a running one. A run that is not
	// waiting is ErrNotFound.
	StartSQLRun(ctx context.Context, id, hostID uuid.UUID, in SQLStart) error
	// RequeueSQLRun turns a running run whose task never reached the host back
	// into a waiting one. Its token is void.
	RequeueSQLRun(ctx context.Context, id uuid.UUID, wait string) error
	// TakeSQLJob is the container's one read: the running run with this token
	// whose text nobody has read. The run then has to end by deadline. Any
	// other token is ErrNotFound.
	TakeSQLJob(ctx context.Context, jobHash []byte, at, deadline time.Time) (SQLRun, error)
	// SQLRunByJob is the running run whose text was read with this token and
	// whose answer is not in, or ErrNotFound.
	SQLRunByJob(ctx context.Context, jobHash []byte, at time.Time) (SQLRun, error)
	SQLRunByTask(ctx context.Context, hostID, taskID uuid.UUID) (SQLRun, error)
	// FinishSQLRun ends a run. With a jobHash it is the container's one write:
	// only a running run whose text was read with that token and whose time is
	// not over. Without one it ends any run that has not ended, and a change
	// whose text was read gets the reason SQLUnknown, whatever in says: it may
	// be kept. Otherwise it is ErrNotFound.
	FinishSQLRun(ctx context.Context, id uuid.UUID, jobHash []byte, in SQLFinish, at time.Time) error
	// TakeSQLResult returns a run's rows once and deletes them. Rows that are
	// gone are ErrNotFound.
	TakeSQLResult(ctx context.Context, id uuid.UUID, at time.Time) (SealedResult, error)
	// SQLRunCleaned records that the container is gone; ListSQLCleanups is
	// every ended run that may still have one.
	SQLRunCleaned(ctx context.Context, id uuid.UUID) error
	ListSQLCleanups(ctx context.Context) ([]SQLRun, error)
	// ForgetSQLResults deletes the rows nobody read in time, PruneSQLRuns the
	// runs that ended before before and have no container.
	ForgetSQLResults(ctx context.Context, at time.Time) error
	PruneSQLRuns(ctx context.Context, before time.Time) error

	// CreateSQLRequest stores a pending request under its id hash. An earlier
	// pending one of the same connection, database and kind expires.
	CreateSQLRequest(ctx context.Context, hash []byte, in SQLRequest) error
	GetSQLRequest(ctx context.Context, hash []byte) (SQLRequest, error)
	// ApproveSQLAccess opens the access of a pending request of userID from at
	// for SQLAccessFor, and ends the one the same connection had.
	ApproveSQLAccess(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) (SQLRequest, error)
	// ApproveSQLChange answers a pending proposal of userID with yes and queues
	// run for it, both or neither, with the errors of QueueSQLRun.
	ApproveSQLChange(ctx context.Context, hash []byte, userID uuid.UUID, run SQLRun, at time.Time) (SQLRequest, error)
	// SQLRunByRequest is the run of an approved proposal, or ErrNotFound.
	SQLRunByRequest(ctx context.Context, hash []byte) (SQLRun, error)
	DeclineSQLRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error
	// OpenSQLAccess is the connection's access to the database that is open at
	// at, or ErrNotFound; ListSQLAccess is all of a database.
	OpenSQLAccess(ctx context.Context, databaseID, grantID uuid.UUID, at time.Time) (SQLRequest, error)
	ListSQLAccess(ctx context.Context, databaseID uuid.UUID, at time.Time) ([]SQLRequest, error)
	// EndSQLAccess ends an open access. One that is not open is ErrNotFound.
	EndSQLAccess(ctx context.Context, hash []byte, at time.Time) error
	// EndUserSQLAccess ends every open access that the user approved and
	// returns them.
	EndUserSQLAccess(ctx context.Context, userID uuid.UUID, at time.Time) ([]SQLRequest, error)
}
