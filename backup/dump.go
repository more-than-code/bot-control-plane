package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"filippo.io/age"
)

// tools are the Postgres programs of one major version.
type tools struct {
	dir string
	cas string // the CA file PGSSLROOTCERT=system reads
}

const systemCAs = "/etc/ssl/certs/ca-certificates.crt"

// env is all the programs get besides a database's settings.
func (t tools) env() []string {
	return []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/nonexistent", "SSL_CERT_FILE=" + t.cas}
}

func (t tools) dumpArgs(snapshotID string, schemas []string) []string {
	args := []string{"--format=custom", "--no-owner", "--no-password", "--lock-wait-timeout=60s", "--strict-names", "--snapshot=" + snapshotID}
	for _, s := range schemas {
		args = append(args, "--schema="+quotePattern(s))
	}
	return args
}

// quotePattern makes pg_dump take a name literally: inside double quotes a
// pattern has no special characters.
func quotePattern(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// sealedFile counts and hashes what is written to w, up to a limit.
type sealedFile struct {
	w     io.Writer
	sum   hash.Hash
	n     int64
	limit int64
}

func newSealedFile(w io.Writer, limit int64) *sealedFile {
	return &sealedFile{w: w, sum: sha256.New(), limit: limit}
}

func (f *sealedFile) Write(p []byte) (int, error) {
	if f.n+int64(len(p)) > f.limit {
		return 0, failure{reason: ReasonTooBig}
	}
	n, err := f.w.Write(p)
	f.sum.Write(p[:n])
	f.n += int64(n)
	if err != nil {
		return n, failure{reason: ReasonDisk}
	}
	return n, nil
}

func (f *sealedFile) file() File {
	return File{Bytes: f.n, SHA256: hex.EncodeToString(f.sum.Sum(nil))}
}

// dump runs pg_dump and sends its output two ways at once: through encryption
// into out, and through pg_restore, which reads the whole archive and writes
// nothing. The plain dump never touches the disk.
func dump(ctx context.Context, t tools, db target, args []string, to []age.Recipient, out io.Writer, limit int64) (File, error) {
	// Ending either side ends the other.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	base := t.env()
	var dumpSays, checkSays tail
	pgDump := exec.CommandContext(ctx, t.dir+"/pg_dump", args...)
	pgDump.Env = append(base[:len(base):len(base)], db.env...)
	pgDump.Stderr = &dumpSays
	check := exec.CommandContext(ctx, t.dir+"/pg_restore", "--file=/dev/null")
	check.Env = base
	check.Stderr = &checkSays

	from, err := pgDump.StdoutPipe()
	if err != nil {
		return File{}, failure{reason: ReasonDump}
	}
	into, err := check.StdinPipe()
	if err != nil {
		return File{}, failure{reason: ReasonCheck}
	}
	sealed := newSealedFile(out, limit)
	enc, err := age.Encrypt(sealed, to...)
	if err != nil {
		return File{}, writeFailure(err, ReasonConfig)
	}
	if err := check.Start(); err != nil {
		return File{}, failure{reason: ReasonCheck}
	}
	if err := pgDump.Start(); err != nil {
		cancel()
		_ = check.Wait()
		return File{}, failure{reason: ReasonDump}
	}

	_, copyErr := io.CopyBuffer(struct{ io.Writer }{io.MultiWriter(enc, checkPipe{into})}, struct{ io.Reader }{from}, make([]byte, 64<<10))
	if copyErr != nil {
		cancel()
	}
	dumpErr := pgDump.Wait()
	_ = into.Close()
	checkErr := check.Wait()

	switch {
	case copyErr != nil:
		return File{}, writeFailure(copyErr, ReasonDump)
	case dumpErr != nil:
		return File{}, dumpFailure(dumpSays.String())
	case checkErr != nil:
		return File{}, failure{reason: ReasonCheck}
	}
	if err := enc.Close(); err != nil {
		return File{}, writeFailure(err, ReasonDisk)
	}
	return sealed.file(), nil
}

// checkPipe names a write to pg_restore that failed.
type checkPipe struct{ w io.Writer }

func (c checkPipe) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if err != nil {
		return n, failure{reason: ReasonCheck}
	}
	return n, nil
}

func writeFailure(err error, otherwise Reason) error {
	var f failure
	if errors.As(err, &f) {
		return f
	}
	if errors.Is(err, syscall.ENOSPC) {
		return failure{reason: ReasonDisk}
	}
	return failure{reason: otherwise}
}

// dumpFailure picks the reason from pg_dump's messages, which are never
// printed. They are English: the programs run with LC_ALL=C.
func dumpFailure(says string) error {
	for _, m := range []struct {
		text   string
		reason Reason
	}{
		{"row-level security", ReasonRowSecurity},
		{"permission denied", ReasonPermission},
		{"may lack SELECT privilege", ReasonPermission},
		{"lock timeout", ReasonLocked},
		{"server version mismatch", ReasonVersion},
		{"no matching schemas", ReasonSchemaMissing},
		{"password authentication failed", ReasonLogin},
		{"connection to server", ReasonConnect},
	} {
		if strings.Contains(says, m.text) {
			return failure{reason: m.reason}
		}
	}
	return failure{reason: ReasonDump}
}

// tail keeps the last 8 KB written to it.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if over := len(t.b) - 8<<10; over > 0 {
		t.b = append(t.b[:0], t.b[over:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b) }

// seal encrypts a small document in memory.
func seal(doc []byte, to []age.Recipient) (sealedDoc, error) {
	bad := failure{reason: ReasonConfig}
	var buf bytes.Buffer
	out := newSealedFile(&buf, MaxFileBytes)
	enc, err := age.Encrypt(out, to...)
	if err != nil {
		return sealedDoc{}, bad
	}
	if _, err := enc.Write(doc); err != nil {
		return sealedDoc{}, bad
	}
	if err := enc.Close(); err != nil {
		return sealedDoc{}, bad
	}
	return sealedDoc{File: out.file(), body: buf.Bytes()}, nil
}

// workFile opens a private temporary file that has no name, so nothing is
// left behind however the program ends.
func workFile() (*os.File, error) {
	f, err := os.CreateTemp("", "backup-")
	if err != nil {
		return nil, failure{reason: ReasonDisk}
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		return nil, failure{reason: ReasonDisk}
	}
	return f, nil
}
