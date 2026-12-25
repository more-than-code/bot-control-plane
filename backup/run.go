package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
)

// job is a checked run.
type job struct {
	db           target
	schemas      []string
	recipients   []age.Recipient
	dumpLink     string
	manifestLink string
	timeout      time.Duration

	// Fixed outside tests.
	toolsDir   func(major int) string
	countLimit time.Duration
	maxBytes   int64
	upload     uploader
	step       func(string)
}

// majors are the Postgres versions whose programs the image holds.
var majors = []int{17, 18}

func toolsDir(major int) string { return "/usr/lib/postgresql/" + strconv.Itoa(major) + "/bin" }

// Run does one run from its environment and prints a line per step and the
// result line. It returns the exit code. ctx ends when the container is told
// to stop.
func Run(ctx context.Context, getenv func(string) string, stdout io.Writer) int {
	return run(ctx, getenv, stdout, nil)
}

// run is Run; adjust lets a test change a checked job.
func run(ctx context.Context, getenv func(string) string, stdout io.Writer, adjust func(*job)) int {
	j, err := parseJob(getenv)
	var res Result
	if err == nil {
		j.step = func(s string) { fmt.Fprintln(stdout, "step", s) }
		if adjust != nil {
			adjust(&j)
		}
		limited, cancel := context.WithTimeout(ctx, j.timeout)
		res, err = j.backup(limited)
		// A step that failed because time ran out says so.
		if err != nil && ctx.Err() != nil {
			err = failure{reason: ReasonStopped}
		} else if err != nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
			err = failure{reason: ReasonTimeout}
		}
		cancel()
	}
	if err != nil {
		f := failure{reason: ReasonDatabase}
		errors.As(err, &f)
		res = Result{Reason: f.reason, Code: f.code}
		fmt.Fprintln(stdout, res.line())
		return 1
	}
	res.OK = true
	fmt.Fprintln(stdout, res.line())
	return 0
}

func parseJob(getenv func(string) string) (job, error) {
	bad := failure{reason: ReasonConfig}
	j := job{toolsDir: toolsDir, countLimit: 60 * time.Second, maxBytes: MaxFileBytes, upload: newUploader()}
	if getenv(EnvMode) != ModeBackup {
		return job{}, bad
	}
	if json.Unmarshal([]byte(getenv(EnvSchemas)), &j.schemas) != nil || !ValidSchemas(j.schemas) {
		return job{}, bad
	}
	var keys []string
	if json.Unmarshal([]byte(getenv(EnvRecipients)), &keys) != nil || len(keys) < 2 {
		return job{}, bad // the project's key and the recovery key
	}
	for i, k := range keys {
		r, err := age.ParseX25519Recipient(k)
		if err != nil || slices.Contains(keys[:i], k) {
			return job{}, bad
		}
		j.recipients = append(j.recipients, r)
	}
	j.dumpLink, j.manifestLink = getenv(EnvDumpLink), getenv(EnvManifestLink)
	if !validLink(j.dumpLink) || !validLink(j.manifestLink) || j.dumpLink == j.manifestLink {
		return job{}, bad
	}
	sec, err := strconv.Atoi(getenv(EnvTimeoutSec))
	j.timeout = time.Duration(sec) * time.Second
	if err != nil || j.timeout <= 0 || j.timeout > MaxTimeout {
		return job{}, bad
	}
	if j.db, err = parseTarget(getenv(EnvDatabaseURL)); err != nil {
		return job{}, err
	}
	return j, nil
}

// ValidSchemas checks the schema list: 1 to MaxSchemas different names that
// Postgres allows and that are not its own.
func ValidSchemas(names []string) bool {
	if len(names) == 0 || len(names) > MaxSchemas {
		return false
	}
	for i, s := range names {
		if s == "" || len(s) > 63 || !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return false
		}
		if strings.HasPrefix(s, "pg_") || s == "information_schema" || slices.Contains(names[:i], s) {
			return false
		}
	}
	return true
}

func (j job) backup(ctx context.Context) (Result, error) {
	j.step("connect")
	snap, err := openSnapshot(ctx, j.db)
	if err != nil {
		return Result{}, err
	}
	defer snap.close()

	taken := time.Now().UTC().Truncate(time.Second)
	server, err := snap.server(ctx)
	if err != nil {
		return Result{}, err
	}
	if !slices.Contains(majors, server/10000) {
		return Result{}, failure{reason: ReasonVersion, code: strconv.Itoa(server / 10000)}
	}
	if err := snap.harden(ctx); err != nil {
		return Result{}, err
	}
	if err := snap.checkSchemas(ctx, j.schemas); err != nil {
		return Result{}, err
	}

	j.step("count")
	m := Manifest{V: 1, TakenAt: taken, Server: server, Schemas: j.schemas}
	if m.Tables, err = snap.countRows(ctx, j.schemas, j.countLimit); err != nil {
		return Result{}, err
	}
	if m.Extensions, err = snap.extensions(ctx, j.schemas); err != nil {
		return Result{}, err
	}
	if m.Roles, err = snap.roles(ctx, j.schemas); err != nil {
		return Result{}, err
	}
	other, err := snap.otherSchemas(ctx, j.schemas)
	if err != nil {
		return Result{}, err
	}
	large, err := snap.largeObjects(ctx)
	if err != nil {
		return Result{}, err
	}

	j.step("dump")
	file, err := workFile()
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	t := tools{dir: j.toolsDir(server / 10000), cas: systemCAs}
	if m.Dump, err = dump(ctx, t, j.db, t.dumpArgs(snap.id, j.schemas), j.recipients, file, j.maxBytes); err != nil {
		return Result{}, err
	}
	doc, err := json.Marshal(m)
	if err != nil {
		return Result{}, failure{reason: ReasonConfig}
	}
	sealed, manifest, err := seal(doc, j.recipients)
	if err != nil {
		return Result{}, err
	}

	j.step("upload")
	snap.close() // the database is not needed any more
	if err := j.upload.put(ctx, j.dumpLink, file, m.Dump.Bytes); err != nil {
		return Result{}, err
	}
	if err := j.upload.put(ctx, j.manifestLink, bytes.NewReader(sealed), manifest.Bytes); err != nil {
		return Result{}, err
	}

	res := Result{Dump: &m.Dump, Manifest: &manifest, Server: server, Tables: len(m.Tables), LargeObjects: large, OtherTotal: len(other), Other: other[:min(len(other), otherNames)]}
	for _, t := range m.Tables {
		if t.Rows == nil {
			res.Skipped++
			continue
		}
		res.Rows += *t.Rows
	}
	return res, nil
}
