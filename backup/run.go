package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"filippo.io/age"
)

// job is a checked run. A mode leaves what it does not use empty.
type job struct {
	mode       string
	db         target
	schemas    []string
	recipients []age.Recipient
	to         links // where a backup, or a restore's safety backup, goes
	readBack   links
	from       links // the backup that a test or restore reads
	files      Files
	marks      string // EnvMarks
	identity   age.Identity
	timeout    time.Duration
	api        apiLink // a SQL run's

	// Fixed outside tests.
	toolsDir   func(major int) string
	countLimit time.Duration
	maxBytes   int64
	storage    storageClient
	sql        sqlLimits
	step       func(string)
}

// links are the signed links of a backup's two files.
type links struct{ dump, manifest string }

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
		res, err = j.do(limited)
		// A step that failed because time ran out says so, but never hides
		// that the outcome is unknown.
		if f := (failure{}); errors.As(err, &f) && f.reason == ReasonUnknown {
			err = f
		} else if err != nil && ctx.Err() != nil {
			err = failure{reason: ReasonStopped}
		} else if err != nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
			err = failure{reason: ReasonTimeout}
		}
		cancel()
	}
	if err != nil {
		f := failure{reason: ReasonDatabase}
		errors.As(err, &f)
		res = Result{Reason: f.reason, Code: f.code, Names: f.names[:min(len(f.names), otherNames)]}
		fmt.Fprintln(stdout, res.line())
		return 1
	}
	res.OK = true
	if j.mode != ModeBackup {
		res.Mode = j.mode
	}
	fmt.Fprintln(stdout, res.line())
	return 0
}

func (j job) do(ctx context.Context) (Result, error) {
	switch j.mode {
	case ModeTest:
		return j.test(ctx)
	case ModeRestore:
		return j.restore(ctx)
	case ModeSettle:
		return j.settle(ctx)
	case ModeCheck:
		return Result{}, j.check(ctx)
	case ModeQuery:
		return Result{}, j.query(ctx)
	}
	return j.backup(ctx)
}

func parseJob(getenv func(string) string) (job, error) {
	bad := failure{reason: ReasonConfig}
	j := job{mode: getenv(EnvMode), toolsDir: toolsDir, countLimit: 60 * time.Second, maxBytes: MaxFileBytes, storage: newStorageClient(), marks: getenv(EnvMarks),
		sql: sqlLimits{statement: StatementLimit, run: RunLimit, lock: LockLimit}}
	pair := func(dump, manifest string) (links, bool) {
		l := links{dump: getenv(dump), manifest: getenv(manifest)}
		return l, validLink(l.dump) && validLink(l.manifest) && l.dump != l.manifest
	}
	ok := true
	switch j.mode {
	case ModeBackup, ModeCheck:
		ok = json.Unmarshal([]byte(getenv(EnvSchemas)), &j.schemas) == nil && ValidSchemas(j.schemas)
		if j.mode == ModeCheck {
			ok = ok && validSum(j.marks)
		} else {
			ok = ok && (j.marks == "" || j.marks == MarksTake)
		}
	case ModeTest, ModeRestore:
		ok = json.Unmarshal([]byte(getenv(EnvFromFiles)), &j.files) == nil && j.files.Dump.valid() && j.files.Manifest.valid()
		if ok {
			j.from, ok = pair(EnvFromDumpLink, EnvFromManifestLink)
		}
		if ok && j.mode == ModeRestore {
			j.readBack, ok = pair(EnvReadDumpLink, EnvReadManifestLink)
			ok = ok && (j.marks == "" || j.marks == MarksEmpty || validSum(j.marks))
		}
	case ModeSettle:
		j.from.manifest = getenv(EnvFromManifestLink)
		ok = validLink(j.from.manifest)
	case ModeQuery:
		j.api = apiLink{url: getenv(EnvAPILink), token: getenv(EnvAPIToken)}
		ok = j.api.valid()
	default:
		ok = false
	}
	if !ok {
		return job{}, bad
	}
	var err error
	if j.mode == ModeBackup || j.mode == ModeRestore {
		if j.recipients, err = parseRecipients(getenv(EnvRecipients)); err != nil {
			return job{}, err
		}
		if j.to, ok = pair(EnvDumpLink, EnvManifestLink); !ok {
			return job{}, bad
		}
	}
	if j.mode != ModeBackup && j.mode != ModeCheck && j.mode != ModeQuery {
		if j.identity, err = age.ParseX25519Identity(getenv(EnvIdentity)); err != nil {
			return job{}, bad
		}
	}
	sec, err := strconv.Atoi(getenv(EnvTimeoutSec))
	j.timeout = time.Duration(sec) * time.Second
	if err != nil || j.timeout <= 0 || j.timeout > MaxTimeout {
		return job{}, bad
	}
	if j.mode != ModeTest {
		if j.db, err = parseTarget(getenv(EnvDatabaseURL)); err != nil {
			return job{}, err
		}
	}
	return j, nil
}

func parseRecipients(raw string) ([]age.Recipient, error) {
	bad := failure{reason: ReasonConfig}
	var keys []string
	if json.Unmarshal([]byte(raw), &keys) != nil || len(keys) < 2 {
		return nil, bad // the project's key and the recovery key
	}
	var list []age.Recipient
	for i, k := range keys {
		r, err := age.ParseX25519Recipient(k)
		if err != nil || slices.Contains(keys[:i], k) {
			return nil, bad
		}
		list = append(list, r)
	}
	return list, nil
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
	var marks string
	if j.marks == MarksTake {
		// Before the snapshot: a later write is in the marks that are read
		// at the end, whether or not the copy has it.
		var err error
		if marks, err = unused(ctx, j.db, j.schemas); err != nil {
			return Result{}, err
		}
	}
	snap, err := openSnapshot(ctx, j.db)
	if err != nil {
		return Result{}, err
	}
	defer snap.close()

	server, err := snap.supported(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := snap.checkSchemas(ctx, j.schemas); err != nil {
		return Result{}, err
	}
	c, err := j.copy(ctx, snap, server, j.schemas)
	if err != nil {
		return Result{}, err
	}
	defer c.file.Close()
	other, err := snap.otherSchemas(ctx, j.schemas)
	if err != nil {
		return Result{}, err
	}
	large, err := snap.largeObjects(ctx)
	if err != nil {
		return Result{}, err
	}
	snap.close() // the database is not needed any more
	sealed, err := j.send(ctx, c)
	if err != nil {
		return Result{}, err
	}
	res := Result{Dump: &c.m.Dump, Manifest: &sealed.File, Server: server, LargeObjects: large, Marks: marks}
	res.other(other)
	res.count(c.m.Tables)
	return res, nil
}

// count adds up a manifest's tables.
func (r *Result) count(tables []Table) {
	r.Tables = len(tables)
	for _, t := range tables {
		if t.Rows == nil {
			r.Skipped++
			continue
		}
		r.Rows += *t.Rows
	}
}

// copied is a backup that has not been uploaded yet.
type copied struct {
	m    Manifest
	file *os.File // the encrypted dump
}

// copy counts and dumps the schemas in one snapshot. The caller closes the file.
func (j job) copy(ctx context.Context, snap *snapshot, server int, schemas []string) (copied, error) {
	j.step("count")
	c := copied{m: Manifest{V: 1, TakenAt: time.Now().UTC().Truncate(time.Second), Server: server, Schemas: schemas}}
	var err error
	if c.m.Tables, err = snap.countRows(ctx, schemas, j.countLimit); err != nil {
		return copied{}, err
	}
	if c.m.Extensions, err = snap.extensions(ctx, schemas); err != nil {
		return copied{}, err
	}
	if c.m.Roles, err = snap.roles(ctx, schemas); err != nil {
		return copied{}, err
	}
	j.step("dump")
	if c.file, err = workFile(); err != nil {
		return copied{}, err
	}
	t := j.tools(server)
	if c.m.Dump, err = dump(ctx, t, j.db, t.dumpArgs(snap.id, schemas), j.recipients, c.file, j.maxBytes); err != nil {
		c.file.Close()
		return copied{}, err
	}
	return c, nil
}

func (j job) tools(server int) tools { return tools{dir: j.toolsDir(server / 10000), cas: systemCAs} }

// sealedDoc is an encrypted document as it is stored.
type sealedDoc struct {
	File
	body []byte
}

// send uploads the dump, if there is one, and then the manifest.
func (j job) send(ctx context.Context, c copied) (sealedDoc, error) {
	doc, err := json.Marshal(c.m)
	if err != nil {
		return sealedDoc{}, failure{reason: ReasonConfig}
	}
	sealed, err := seal(doc, j.recipients)
	if err != nil {
		return sealedDoc{}, err
	}
	j.step("upload")
	if c.file != nil {
		if err := j.storage.put(ctx, j.to.dump, c.file, c.m.Dump.Bytes); err != nil {
			return sealedDoc{}, err
		}
	}
	return sealed, j.storage.put(ctx, j.to.manifest, bytes.NewReader(sealed.body), sealed.Bytes)
}
