// Package backup is the program in the deploybot-backup image: one short
// container run that backs up the named schemas of one Postgres database,
// proves that a backup can be restored, or restores one
// (docs/spec-database-backup.md), or runs SQL (docs/spec-sql-runs.md). The API builds the run and reads its result
// line; this file is what the two share.
package backup

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// The run's environment. The API sends the values marked secret as secret
// task values, so the agent redacts them from the log lines it returns.
const (
	EnvMode         = "BACKUP_MODE"          // one of the modes below
	EnvDatabaseURL  = "BACKUP_DATABASE_URL"  // secret
	EnvPassword     = "BACKUP_PASSWORD"      // secret: the URL's password on its own, sent only so that the agent redacts it
	EnvSchemas      = "BACKUP_SCHEMAS"       // JSON array of schema names
	EnvRecipients   = "BACKUP_RECIPIENTS"    // JSON array of age public keys
	EnvDumpLink     = "BACKUP_DUMP_LINK"     // secret: one-file upload link
	EnvManifestLink = "BACKUP_MANIFEST_LINK" // secret: one-file upload link
	EnvTimeoutSec   = "BACKUP_TIMEOUT_SEC"

	// The backup that a test or a restore reads.
	EnvIdentity         = "BACKUP_IDENTITY"           // secret: the age private key that opens it
	EnvFromDumpLink     = "BACKUP_FROM_DUMP_LINK"     // secret: one-file download link
	EnvFromManifestLink = "BACKUP_FROM_MANIFEST_LINK" // secret: one-file download link
	EnvFromFiles        = "BACKUP_FROM_FILES"         // JSON Files, as the backup run reported them

	// Where a restore reads its safety backup back from after uploading it.
	EnvReadDumpLink     = "BACKUP_READ_DUMP_LINK"     // secret: one-file download link
	EnvReadManifestLink = "BACKUP_READ_MANIFEST_LINK" // secret: one-file download link

	// Moving a database to another one. EnvMarks holds the Result.Marks of an
	// earlier run, or what EnvMode says about it.
	EnvMarks = "BACKUP_MARKS"

	// A SQL run (sqlwire.go) reads its statements from the API and puts its
	// answer there. The task and its log hold neither.
	EnvAPILink  = "BACKUP_API_LINK"
	EnvAPIToken = "BACKUP_API_TOKEN" // secret: works for this run only
)

// Values of EnvMarks that are not marks.
const (
	// MarksTake makes a backup refuse a database that somebody is connected
	// to, and report its marks from before the copy.
	MarksTake = "take"
	// MarksEmpty makes a restore refuse a database whose schemas hold
	// anything.
	MarksEmpty = "empty"
)

// The modes. The settings each needs are in parseJob.
const (
	ModeBackup = "backup"
	// ModeTest restores a backup into a Postgres of its own in the container.
	ModeTest = "test"
	// ModeRestore replaces the backup's schemas in the database with the
	// backup. EnvDumpLink and EnvManifestLink take the safety backup.
	ModeRestore = "restore"
	// ModeSettle says which data the database holds after a restore whose
	// outcome was lost. EnvFromManifestLink is that restore's safety manifest.
	// If the storage has no such file, the restore changed nothing. It fails
	// with ReasonUnknown when it reached another database than the restore did.
	ModeSettle = "settle"
	// ModeCheck says whether the schemas are as EnvMarks says and nobody is
	// connected to the database. It changes nothing.
	ModeCheck = "check"
	// ModeQuery runs statements that a person or an agent wrote
	// (docs/spec-sql-runs.md). Its result line says only that the answer was
	// delivered.
	ModeQuery = "query"
)

// Limits both sides check.
const (
	MaxSchemas   = 16
	MaxFileBytes = 5_000_000_000 // one S3 PUT holds at most 5 GB
	MaxTimeout   = 30 * time.Minute
)

// Reason says why a run failed. It is one of these fixed words: the program
// never prints a Postgres or storage message, because one can quote a
// password, a link or a row.
type Reason string

const (
	ReasonConfig        Reason = "config"         // the run's environment is wrong
	ReasonURL           Reason = "url"            // the database URL cannot be used
	ReasonConnect       Reason = "connect"        // the server cannot be reached
	ReasonLogin         Reason = "login"          // the server refused the user
	ReasonVersion       Reason = "version"        // not a Postgres major version this image has
	ReasonSchemaMissing Reason = "schema_missing" // a named schema does not exist
	ReasonHypertable    Reason = "hypertable"     // a named schema holds a TimescaleDB hypertable
	ReasonPermission    Reason = "permission"     // the user may not read everything
	ReasonRowSecurity   Reason = "row_security"   // row-level security would hide rows from the user
	ReasonLocked        Reason = "locked"         // a table stayed locked for a minute
	ReasonDatabase      Reason = "database"       // any other Postgres error, with its code
	ReasonDump          Reason = "dump"           // pg_dump failed
	ReasonCheck         Reason = "check"          // pg_restore could not read the dump back
	ReasonTooBig        Reason = "too_big"        // over MaxFileBytes
	ReasonDisk          Reason = "disk"           // the encrypted file could not be written
	ReasonUpload        Reason = "upload"         // the storage could not be reached or failed
	ReasonUploadRefused Reason = "upload_refused" // the storage refused the link
	ReasonTimeout       Reason = "timeout"        // the run's time limit
	ReasonStopped       Reason = "stopped"        // the container was told to stop

	// Tests and restores. All but ReasonUnknown mean that nothing was changed.
	ReasonDownload        Reason = "download"         // the storage could not be reached or failed
	ReasonDownloadRefused Reason = "download_refused" // the storage refused the link
	ReasonChecksum        Reason = "checksum"         // a stored file is not the one that was uploaded
	ReasonKey             Reason = "key"              // the key does not open the backup
	ReasonServer          Reason = "server"           // the temporary Postgres did not start
	ReasonExtension       Reason = "extension"        // an extension the backup needs cannot be created; named
	ReasonLoad            Reason = "load"             // the backup could not be loaded
	ReasonRows            Reason = "rows"             // tables differ from the manifest; named
	ReasonDeploybot       Reason = "deploybot"        // Deploybot's own database
	ReasonOlder           Reason = "older"            // the target's Postgres is older than the backup's
	ReasonInUse           Reason = "in_use"           // other sessions are connected; their users are named
	ReasonOwner           Reason = "owner"            // the schemas hold objects of other users; named
	ReasonRole            Reason = "role"             // roles that the backup's grants name are missing; named
	ReasonDependents      Reason = "dependents"       // something outside the schemas depends on them
	ReasonChanged         Reason = "changed"          // the schemas were changed during the run
	ReasonUnknown         Reason = "unknown"          // the connection was lost at the commit: settle it

	// A restore into a new database that is not empty, nor as EnvMarks says.
	ReasonNotEmpty Reason = "not_empty"
	// The database does not count writes, so a late one would not be noticed.
	ReasonUncounted Reason = "uncounted"
	// Prepared transactions wait to be committed; their owners are named.
	ReasonPrepared Reason = "prepared"

	// A SQL run could not fetch its statements or deliver its answer.
	ReasonAPI        Reason = "api"         // the API could not be reached or failed
	ReasonAPIRefused Reason = "api_refused" // the API refused the token
)

var reasons = map[Reason]bool{
	ReasonConfig: true, ReasonURL: true, ReasonConnect: true, ReasonLogin: true, ReasonVersion: true,
	ReasonSchemaMissing: true, ReasonHypertable: true, ReasonPermission: true, ReasonRowSecurity: true,
	ReasonLocked: true, ReasonDatabase: true, ReasonDump: true, ReasonCheck: true, ReasonTooBig: true,
	ReasonDisk: true, ReasonUpload: true, ReasonUploadRefused: true, ReasonTimeout: true, ReasonStopped: true,
	ReasonDownload: true, ReasonDownloadRefused: true, ReasonChecksum: true, ReasonKey: true, ReasonServer: true,
	ReasonExtension: true, ReasonLoad: true, ReasonRows: true, ReasonDeploybot: true, ReasonOlder: true, ReasonInUse: true,
	ReasonOwner: true, ReasonRole: true, ReasonDependents: true, ReasonChanged: true, ReasonUnknown: true, ReasonNotEmpty: true,
	ReasonUncounted: true, ReasonPrepared: true, ReasonAPI: true, ReasonAPIRefused: true,
}

// File is one uploaded object as the program wrote it.
type File struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Files are the two objects of one backup.
type Files struct {
	Dump     File `json:"dump"`
	Manifest File `json:"manifest"`
}

// Result is the run's last output line. It holds no row data. It stays well
// under the 2,048 characters the agent keeps of a line.
type Result struct {
	V      int    `json:"v"`
	OK     bool   `json:"ok"`
	Mode   string `json:"mode,omitempty"` // empty for a backup
	Reason Reason `json:"reason,omitempty"`
	// Code is the Postgres error code (SQLSTATE) or the storage's HTTP status.
	Code string `json:"code,omitempty"`
	// Names are the roles, extensions or tables that Reason is about, the
	// first few.
	Names []string `json:"names,omitempty"`
	// Dump and Manifest are the uploaded backup; of a restore, its safety
	// backup, which has no dump when the target held none of the schemas.
	Dump     *File `json:"dump,omitempty"`
	Manifest *File `json:"manifest,omitempty"`
	// Restored is a settle run's answer: whether the database holds the
	// restored data.
	Restored *bool `json:"restored,omitempty"`
	// Marks change with every write to the backed-up schemas. A backup
	// reports them when EnvMarks asks for it, and a restore into a new
	// database when it could still read them after the commit.
	Marks string `json:"marks,omitempty"`
	// Server is server_version_num.
	Server  int   `json:"server,omitempty"`
	Tables  int   `json:"tables,omitempty"`
	Rows    int64 `json:"rows,omitempty"`
	Skipped int   `json:"skipped,omitempty"` // tables whose count passed 60 seconds
	// Other names schemas that hold tables and are not in this backup: the
	// first of OtherTotal. Of a restore and a settle run it names the
	// schemas that did not exist before, which an undo removes.
	Other      []string `json:"other,omitempty"`
	OtherTotal int      `json:"other_total,omitempty"`
	// LargeObjects is how many large objects the database holds. None is in
	// the backup.
	LargeObjects int `json:"large_objects,omitempty"`
}

const (
	resultVersion = 1
	resultPrefix  = "result "
	otherNames    = 10
	maxLine       = 2000
)

func (r *Result) other(schemas []string) {
	r.Other, r.OtherTotal = schemas[:min(len(schemas), otherNames)], len(schemas)
}

// line is the result as the program prints it.
func (r Result) line() string {
	r.V = resultVersion
	for {
		b, err := json.Marshal(r)
		if err == nil && len(b)+len(resultPrefix) <= maxLine {
			return resultPrefix + string(b)
		}
		// Only one of the two is ever set.
		if len(r.Names) > 0 {
			r.Names = r.Names[:len(r.Names)-1]
			continue
		}
		if len(r.Other) == 0 {
			return resultPrefix + string(b)
		}
		r.Other = r.Other[:len(r.Other)-1]
	}
}

// ErrNoResult means the output holds no result line this version can read.
var ErrNoResult = errors.New("backup: no result line")

// ParseResult reads the newest result line of a run's output. The output
// comes from a host, so every field is checked.
func ParseResult(lines []string) (Result, error) {
	for i := len(lines) - 1; i >= 0; i-- {
		body, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), resultPrefix)
		if !ok {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(body))
		var r Result
		if dec.Decode(&r) != nil || !r.valid() {
			return Result{}, ErrNoResult
		}
		return r, nil
	}
	return Result{}, ErrNoResult
}

func (r Result) valid() bool {
	if r.V != resultVersion || r.Tables < 0 || r.Rows < 0 || r.Skipped < 0 || r.LargeObjects < 0 || r.OtherTotal < len(r.Other) || len(r.Other) > otherNames || len(r.Names) > otherNames {
		return false
	}
	if r.Marks != "" && !validSum(r.Marks) {
		return false
	}
	if !r.OK {
		return reasons[r.Reason] && validCode(r.Code)
	}
	if r.Reason != "" || r.Code != "" || len(r.Names) > 0 || (r.Restored != nil) != (r.Mode == ModeSettle) {
		return false
	}
	switch r.Mode {
	case "":
		return r.Dump.valid() && r.Manifest.valid()
	case ModeTest, ModeCheck, ModeQuery:
		return r.Dump == nil && r.Manifest == nil
	case ModeRestore, ModeSettle:
		return (r.Dump == nil || r.Dump.valid()) && r.Manifest.valid()
	}
	return false
}

func (f *File) valid() bool {
	if f == nil || f.Bytes <= 0 || f.Bytes > MaxFileBytes {
		return false
	}
	return validSum(f.SHA256)
}

// validSum accepts a SHA-256 in lower-case hex.
func validSum(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }

// validCode accepts a SQLSTATE, an HTTP status or nothing.
func validCode(s string) bool {
	return len(s) <= 5 && strings.Trim(s, "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// Manifest describes a dump. It is encrypted and stored beside it, and a
// restore or a restore test reads it. Roles are the ones its grants and
// policies name, without grants that each object has by itself.
type Manifest struct {
	V          int         `json:"v"`
	TakenAt    time.Time   `json:"taken_at"`
	Server     int         `json:"server"`
	Dump       File        `json:"dump"`
	Schemas    []string    `json:"schemas"`
	Tables     []Table     `json:"tables"`
	Extensions []Extension `json:"extensions"`
	Roles      []string    `json:"roles"`
	// Replaces is set in a safety backup: the schemas its restore replaces,
	// with the object id each had before, 0 for one that did not exist. The
	// commit changes the id of every one that it drops or creates. Database
	// is the database they are in: only there does restoring the safety
	// backup also drop the schemas that did not exist.
	Replaces map[string]uint32 `json:"replaces,omitempty"`
	Database string            `json:"database,omitempty"`
}

// Table is one table's row count in the dump's snapshot. Rows is nil when
// the count was skipped.
type Table struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Rows   *int64 `json:"rows"`
}

// Extension is an installed extension. Needed is set when something in the
// backed-up schemas depends on it, or it lives in one of them.
type Extension struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Schema  string `json:"schema"`
	Needed  bool   `json:"needed"`
}
