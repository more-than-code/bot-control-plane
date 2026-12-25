// Package backup is the program in the deploybot-backup image: one short
// container run that dumps, checks, encrypts and uploads the named schemas of
// one Postgres database (docs/spec-database-backup.md). The API builds the
// run and reads its result line; this file is what the two share.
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
	EnvMode         = "BACKUP_MODE"          // ModeBackup
	EnvDatabaseURL  = "BACKUP_DATABASE_URL"  // secret
	EnvPassword     = "BACKUP_PASSWORD"      // secret: the URL's password on its own, sent only so that the agent redacts it
	EnvSchemas      = "BACKUP_SCHEMAS"       // JSON array of schema names
	EnvRecipients   = "BACKUP_RECIPIENTS"    // JSON array of age public keys
	EnvDumpLink     = "BACKUP_DUMP_LINK"     // secret: one-file upload link
	EnvManifestLink = "BACKUP_MANIFEST_LINK" // secret: one-file upload link
	EnvTimeoutSec   = "BACKUP_TIMEOUT_SEC"
)

// ModeBackup is the only mode of api-v1 v1.91.
const ModeBackup = "backup"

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
)

var reasons = map[Reason]bool{
	ReasonConfig: true, ReasonURL: true, ReasonConnect: true, ReasonLogin: true, ReasonVersion: true,
	ReasonSchemaMissing: true, ReasonHypertable: true, ReasonPermission: true, ReasonRowSecurity: true,
	ReasonLocked: true, ReasonDatabase: true, ReasonDump: true, ReasonCheck: true, ReasonTooBig: true,
	ReasonDisk: true, ReasonUpload: true, ReasonUploadRefused: true, ReasonTimeout: true, ReasonStopped: true,
}

// File is one uploaded object as the program wrote it.
type File struct {
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Result is the run's last output line. It holds no row data. It stays well
// under the 2,048 characters the agent keeps of a line.
type Result struct {
	V      int    `json:"v"`
	OK     bool   `json:"ok"`
	Reason Reason `json:"reason,omitempty"`
	// Code is the Postgres error code (SQLSTATE) or the storage's HTTP status.
	Code     string `json:"code,omitempty"`
	Dump     *File  `json:"dump,omitempty"`
	Manifest *File  `json:"manifest,omitempty"`
	// Server is server_version_num.
	Server  int   `json:"server,omitempty"`
	Tables  int   `json:"tables,omitempty"`
	Rows    int64 `json:"rows,omitempty"`
	Skipped int   `json:"skipped,omitempty"` // tables whose count passed 60 seconds
	// Other names schemas that hold tables and are not in this backup: the
	// first OtherNames of OtherTotal.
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

// line is the result as the program prints it.
func (r Result) line() string {
	r.V = resultVersion
	for {
		b, err := json.Marshal(r)
		if err == nil && (len(b)+len(resultPrefix) <= maxLine || len(r.Other) == 0) {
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
	if r.V != resultVersion || r.Tables < 0 || r.Rows < 0 || r.Skipped < 0 || r.LargeObjects < 0 || r.OtherTotal < len(r.Other) || len(r.Other) > otherNames {
		return false
	}
	if !r.OK {
		return reasons[r.Reason] && validCode(r.Code)
	}
	return r.Reason == "" && r.Code == "" && r.Dump.valid() && r.Manifest.valid()
}

func (f *File) valid() bool {
	if f == nil || f.Bytes <= 0 || f.Bytes > MaxFileBytes || len(f.SHA256) != 64 {
		return false
	}
	return strings.Trim(f.SHA256, "0123456789abcdef") == ""
}

// validCode accepts a SQLSTATE, an HTTP status or nothing.
func validCode(s string) bool {
	return len(s) <= 5 && strings.Trim(s, "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// Manifest describes a dump. It is encrypted and stored beside it, and a
// restore or a restore test reads it.
type Manifest struct {
	V          int         `json:"v"`
	TakenAt    time.Time   `json:"taken_at"`
	Server     int         `json:"server"`
	Dump       File        `json:"dump"`
	Schemas    []string    `json:"schemas"`
	Tables     []Table     `json:"tables"`
	Extensions []Extension `json:"extensions"`
	Roles      []string    `json:"roles"`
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
