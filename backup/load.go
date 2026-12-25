package backup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"

	"filippo.io/age"
	"github.com/jackc/pgx/v5/pgconn"
)

// archive is a downloaded backup: its manifest, and its dump, which stays
// encrypted on the disk.
type archive struct {
	m    Manifest
	file *os.File
	key  age.Identity
}

// download fetches the backup, checks both files against what its run
// reported, and opens it.
func (j job) download(ctx context.Context) (*archive, error) {
	j.step("download")
	doc, err := j.storage.getDoc(ctx, j.from.manifest)
	if err != nil {
		return nil, err
	}
	if doc.File != j.files.Manifest {
		return nil, failure{reason: ReasonChecksum}
	}
	a := &archive{key: j.identity}
	if a.m, err = openManifest(doc, j.identity); err != nil {
		return nil, err
	}
	if a.m.Dump != j.files.Dump || !ValidSchemas(a.m.Schemas) {
		return nil, failure{reason: ReasonChecksum}
	}
	if a.file, err = workFile(); err != nil {
		return nil, err
	}
	if err := j.storage.get(ctx, j.from.dump, a.file, j.files.Dump); err != nil {
		a.close()
		return nil, err
	}
	// Read all of it once, so that nothing is changed for a file that cannot
	// be opened to its end.
	plain, err := a.open()
	if err == nil {
		_, err = io.Copy(io.Discard, plain)
	}
	if err != nil {
		a.close()
		return nil, failure{reason: ReasonKey}
	}
	return a, nil
}

func openManifest(doc sealedDoc, key age.Identity) (Manifest, error) {
	plain, err := age.Decrypt(strings.NewReader(string(doc.body)), key)
	if err != nil {
		return Manifest{}, failure{reason: ReasonKey}
	}
	var m Manifest
	if json.NewDecoder(plain).Decode(&m) != nil || m.V != 1 {
		return Manifest{}, failure{reason: ReasonChecksum}
	}
	return m, nil
}

func (a *archive) close() { _ = a.file.Close() }

func (a *archive) open() (io.Reader, error) {
	return age.Decrypt(io.NewSectionReader(a.file, 0, a.m.Dump.Bytes), a.key)
}

// read runs pg_restore over the dump and gives its output to use.
func (a *archive) read(ctx context.Context, t tools, args []string, use func(io.Reader) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	plain, err := a.open()
	if err != nil {
		return failure{reason: ReasonKey}
	}
	cmd := exec.CommandContext(ctx, t.dir+"/pg_restore", args...)
	cmd.Env = t.env()
	into, err := cmd.StdinPipe()
	if err != nil {
		return failure{reason: ReasonCheck}
	}
	from, err := cmd.StdoutPipe()
	if err != nil {
		return failure{reason: ReasonCheck}
	}
	if err := cmd.Start(); err != nil {
		return failure{reason: ReasonCheck}
	}
	fed := make(chan struct{})
	go func() {
		defer close(fed)
		// pg_restore stops reading when it has what it needs. Its exit code
		// says whether a read that ended early was an error.
		_, _ = io.Copy(into, plain)
		_ = into.Close()
	}()
	useErr := use(from)
	if useErr != nil {
		cancel()
	}
	<-fed
	if err := cmd.Wait(); useErr == nil && err != nil {
		return failure{reason: ReasonCheck}
	}
	return useErr
}

// schemaEntry is the line of a dump's list that creates a schema. The caller
// has created them, because extensions must exist before the rest is loaded.
var schemaEntry = regexp.MustCompile(`^[0-9]+; [0-9]+ [0-9]+ SCHEMA - `)

// list writes the dump's list without its schemas to a file and returns the
// file's name. The caller removes it.
func (a *archive) list(ctx context.Context, t tools) (string, error) {
	f, err := os.CreateTemp("", "backup-list-")
	if err != nil {
		return "", failure{reason: ReasonDisk}
	}
	defer f.Close()
	err = a.read(ctx, t, []string{"--list"}, func(r io.Reader) error {
		in := bufio.NewReader(r)
		for {
			line, err := in.ReadString('\n')
			if !schemaEntry.MatchString(line) {
				if _, err := f.WriteString(line); err != nil {
					return failure{reason: ReasonDisk}
				}
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return failure{reason: ReasonCheck}
			}
		}
	})
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// load runs the dump's SQL in the connection's open transaction. pg_restore
// only turns the dump into SQL: it could not take part in a transaction of
// this program, and psql exits 0 after a load that was cut off.
func (a *archive) load(ctx context.Context, conn *pgconn.PgConn, t tools) error {
	list, err := a.list(ctx, t)
	if err != nil {
		return err
	}
	defer os.Remove(list)
	for _, section := range []string{"pre-data", "data", "post-data"} {
		args := []string{"--section=" + section, "--use-list=" + list, "--no-owner", "--restrict-key=" + restrictKey, "--file=-"}
		if err := a.read(ctx, t, args, func(r io.Reader) error { return runScript(ctx, conn, r, section == "data") }); err != nil {
			return err
		}
	}
	// The dump's SQL has no transaction commands. If one ran all the same,
	// this program would no longer decide what is kept.
	if conn.TxStatus() != 'T' {
		return failure{reason: ReasonLoad}
	}
	return nil
}

// restrictKey ends the two lines that pg_restore writes for psql. They are
// not SQL.
const restrictKey = "deploybot"

// maxSQL is how much SQL between two tables' rows is held in memory.
const maxSQL = 32 << 20

var copyLine = regexp.MustCompile(`^COPY .* FROM stdin;\n$`)

// runScript sends pg_restore's output to the server. Only the data section
// has rows in it, and no function bodies, so there a COPY line is a COPY.
func runScript(ctx context.Context, conn *pgconn.PgConn, r io.Reader, data bool) error {
	in := bufio.NewReaderSize(r, 64<<10)
	var sql strings.Builder
	flush := func() error {
		if sql.Len() == 0 {
			return nil
		}
		err := conn.Exec(ctx, sql.String()).Close()
		sql.Reset()
		return loadFailure(err)
	}
	for {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return failure{reason: ReasonCheck}
		}
		switch {
		case line == `\restrict `+restrictKey+"\n" || line == `\unrestrict `+restrictKey+"\n":
		case data && copyLine.MatchString(line):
			if err := flush(); err != nil {
				return err
			}
			if _, err := conn.CopyFrom(ctx, &copyRows{in: in}, line); err != nil {
				return loadFailure(err)
			}
		default:
			if sql.Len()+len(line) > maxSQL {
				return failure{reason: ReasonLoad}
			}
			sql.WriteString(line)
		}
		if err != nil {
			return flush()
		}
	}
}

// loadFailure is dbFailure for the dump's own SQL.
func loadFailure(err error) error {
	if err == nil {
		return nil
	}
	f := failure{reason: ReasonLoad}
	errors.As(dbFailure(err), &f)
	if f.code != "" && f.reason != ReasonLocked && f.reason != ReasonConnect {
		f.reason = ReasonLoad
	}
	return f
}

// copyRows reads one table's rows, up to the line that ends them.
type copyRows struct {
	in     *bufio.Reader
	rest   []byte // of the reader's buffer: valid until the next read
	inside bool   // the last piece did not end its line
	done   bool
}

func (c *copyRows) Read(p []byte) (int, error) {
	if len(c.rest) == 0 {
		if c.done {
			return 0, io.EOF
		}
		piece, err := c.in.ReadSlice('\n')
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return 0, failure{reason: ReasonCheck} // the end line is missing
		}
		if !c.inside && string(piece) == "\\.\n" {
			c.done = true
			return 0, io.EOF
		}
		c.rest, c.inside = piece, err != nil
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

// compare checks the loaded tables against the manifest: the same tables, and
// the same rows in every table that was counted.
func (s *snapshot) compare(ctx context.Context, m Manifest) error {
	have, err := s.tables(ctx, m.Schemas)
	if err != nil {
		return err
	}
	var wrong []string
	extra := map[[2]string]bool{}
	for _, t := range have {
		extra[[2]string{t.Schema, t.Name}] = true
	}
	for _, want := range m.Tables {
		id := [2]string{want.Schema, want.Name}
		if !extra[id] {
			wrong = append(wrong, want.Schema+"."+want.Name)
			continue
		}
		delete(extra, id)
		if want.Rows == nil {
			continue
		}
		n, err := s.countTable(ctx, want, 0)
		if err != nil {
			return dbFailure(err)
		}
		if n == nil || *n != *want.Rows {
			wrong = append(wrong, want.Schema+"."+want.Name)
		}
	}
	for id := range extra {
		wrong = append(wrong, id[0]+"."+id[1])
	}
	if len(wrong) > 0 {
		slices.Sort(wrong)
		return failure{reason: ReasonRows, names: wrong}
	}
	return nil
}

// createExtensions makes the extensions the backup needs, each in its schema.
func createExtensions(ctx context.Context, db execer, m Manifest) error {
	for _, e := range m.Extensions {
		if !e.Needed {
			continue
		}
		name := quoteName(e.Name)
		sql := fmt.Sprintf(`CREATE EXTENSION IF NOT EXISTS %s SCHEMA %s CASCADE`, name, quoteName(e.Schema))
		if e.Schema != "pg_catalog" {
			sql = fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %s; `, quoteName(e.Schema)) + sql
		}
		if _, err := db.Exec(ctx, sql, simpleProtocol); err != nil {
			f := failure{reason: ReasonExtension, names: []string{e.Name}}
			if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) {
				f.code = pg.Code
			}
			return f
		}
		// One that exists already may be in another schema, where the
		// backup's objects would not find it.
		var schema string
		if err := db.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = $1`, e.Name).Scan(&schema); err != nil {
			return dbFailure(err)
		}
		if schema != e.Schema {
			return failure{reason: ReasonExtension, names: []string{e.Name}}
		}
	}
	return nil
}
