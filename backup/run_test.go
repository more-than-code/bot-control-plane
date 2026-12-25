package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
)

const testTools = "/usr/lib/postgresql/18/bin"

// server is a throwaway Postgres 18. The shared test database is not used:
// pg_dump reads the whole catalog and would trip over other tests' changes.
type server struct{ port string }

func startServer(t *testing.T) *server {
	t.Helper()
	if _, err := os.Stat(testTools + "/initdb"); err != nil {
		t.Skip("needs the Postgres 18 programs (scripts/cloud-setup.sh)")
	}
	if os.Geteuid() == 0 {
		t.Skip("Postgres does not start as root")
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	l.Close()
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	if out, err := exec.Command(testTools+"/initdb", "-D", data, "-U", "postgres", "-A", "trust", "-N", "-E", "UTF8", "--locale=C.UTF-8").CombinedOutput(); err != nil {
		t.Fatalf("initdb: %s", out)
	}
	opts := "-c fsync=off -c listen_addresses=127.0.0.1 -c unix_socket_directories= -p " + port
	if out, err := exec.Command(testTools+"/pg_ctl", "-D", data, "-w", "-l", filepath.Join(dir, "log"), "-o", opts, "start").CombinedOutput(); err != nil {
		t.Fatalf("start: %s", out)
	}
	t.Cleanup(func() { _ = exec.Command(testTools+"/pg_ctl", "-D", data, "-m", "immediate", "stop").Run() })
	return &server{port: port}
}

func (s *server) url(user, db string) string {
	return "postgres://" + user + ":marker-password@127.0.0.1:" + s.port + "/" + db + "?sslmode=disable"
}

// newDB makes an empty database and runs sql in it as the superuser.
func (s *server) newDB(t *testing.T, name, sql string) *pgx.Conn {
	t.Helper()
	admin, err := pgx.Connect(t.Context(), s.url("postgres", "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(context.Background())
	if _, err := admin.Exec(t.Context(), `CREATE DATABASE `+name); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), s.url("postgres", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
	return conn
}

// storage keeps what is PUT to it. answer, when set, may refuse a request.
type storage struct {
	*httptest.Server
	mu     sync.Mutex
	files  map[string][]byte
	puts   int
	answer func(put int) int
}

func newStorage(t *testing.T) *storage {
	s := &storage{files: map[string][]byte{}}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.puts++
		if s.answer != nil {
			if code := s.answer(s.puts); code != 0 {
				if code/100 == 3 {
					w.Header().Set("Location", s.URL+"/elsewhere?sig=1")
				}
				w.WriteHeader(code)
				return
			}
		}
		if err != nil || r.Method != http.MethodPut || int64(len(body)) != r.ContentLength {
			w.WriteHeader(400)
			return
		}
		s.files[r.URL.Path] = body
	}))
	t.Cleanup(s.Close)
	return s
}

type world struct {
	t                 *testing.T
	project, recovery *age.X25519Identity
	store             *storage
	env               map[string]string
	adjust            func(*job)
}

func newWorld(t *testing.T, dbURL string, schemas ...string) *world {
	w := &world{t: t, store: newStorage(t)}
	var err error
	if w.project, err = age.GenerateX25519Identity(); err != nil {
		t.Fatal(err)
	}
	if w.recovery, err = age.GenerateX25519Identity(); err != nil {
		t.Fatal(err)
	}
	keys, _ := json.Marshal([]string{w.project.Recipient().String(), w.recovery.Recipient().String()})
	names, _ := json.Marshal(schemas)
	w.env = map[string]string{
		EnvMode: ModeBackup, EnvDatabaseURL: dbURL, EnvSchemas: string(names), EnvRecipients: string(keys),
		EnvDumpLink: w.store.URL + "/d.dump.age?sig=marker-link", EnvManifestLink: w.store.URL + "/d.json.age?sig=marker-link",
		EnvTimeoutSec: "60",
	}
	return w
}

func (w *world) run(ctx context.Context) (int, Result, string) {
	w.t.Helper()
	var out bytes.Buffer
	code := run(ctx, func(k string) string { return w.env[k] }, &out, func(j *job) {
		j.toolsDir = func(int) string { return testTools }
		j.upload.client.Transport = w.store.Client().Transport
		j.upload.pause = time.Millisecond
		if w.adjust != nil {
			w.adjust(j)
		}
	})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	res, err := ParseResult(lines)
	if err != nil {
		w.t.Fatalf("no result in %q", out.String())
	}
	if len(lines) > 40 || strings.Contains(out.String(), "marker") {
		w.t.Fatalf("output is too long or holds a value it must not: %q", out.String())
	}
	if (code == 0) != res.OK {
		w.t.Fatalf("exit %d with %+v", code, res)
	}
	return code, res, out.String()
}

func open(t *testing.T, body []byte, id age.Identity) []byte {
	t.Helper()
	r, err := age.Decrypt(bytes.NewReader(body), id)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

const shopSQL = `
CREATE ROLE shop_owner LOGIN; CREATE ROLE shop_reader; CREATE ROLE shop_policy;
CREATE EXTENSION pgcrypto; CREATE EXTENSION citext; CREATE EXTENSION pg_trgm;
CREATE SCHEMA "Shop ""x"".*" AUTHORIZATION shop_owner; CREATE SCHEMA left_out; CREATE TABLE left_out.t (id int);
CREATE SCHEMA plain;
CREATE TABLE plain.empty (id int);
SET ROLE shop_owner;
CREATE TABLE "Shop ""x"".*".items (id int PRIMARY KEY, name public.citext, note text DEFAULT 'marker-row');
INSERT INTO "Shop ""x"".*".items SELECT i, 'n' || i, repeat(md5(i::text), 20) || 'marker-row' FROM generate_series(1, 5000) i;
CREATE TABLE "Shop ""x"".*".parted (id int) PARTITION BY RANGE (id);
CREATE TABLE "Shop ""x"".*".parted_1 PARTITION OF "Shop ""x"".*".parted FOR VALUES FROM (0) TO (100);
INSERT INTO "Shop ""x"".*".parted SELECT generate_series(1, 7);
GRANT SELECT ON "Shop ""x"".*".items TO shop_reader;
CREATE POLICY p ON "Shop ""x"".*".items TO shop_policy USING (true);
RESET ROLE;
GRANT USAGE ON SCHEMA plain TO shop_owner; GRANT SELECT ON plain.empty TO shop_owner;`

const shop = `Shop "x".*`

func TestBackupRestoresWithEitherKey(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.newDB(t, "shop", shopSQL)
	w := newWorld(t, s.url("shop_owner", "shop"), shop, "plain")
	code, res, _ := w.run(t.Context())
	if code != 0 || res.Tables != 3 || res.Rows != 5007 || res.Skipped != 0 || res.Server/10000 != 18 {
		t.Fatalf("result %+v", res)
	}
	if res.OtherTotal != 1 || len(res.Other) != 1 || res.Other[0] != "left_out" {
		t.Fatalf("other schemas %v", res.Other)
	}
	sealed := w.store.files["/d.dump.age"]
	if bytes.Contains(sealed, []byte("PGDMP")) || int64(len(sealed)) != res.Dump.Bytes {
		t.Fatalf("stored %d bytes, reported %d, or not encrypted", len(sealed), res.Dump.Bytes)
	}

	var m Manifest
	if err := json.Unmarshal(open(t, w.store.files["/d.json.age"], w.recovery), &m); err != nil {
		t.Fatal(err)
	}
	if m.Dump != *res.Dump || len(m.Tables) != 3 || *m.Tables[0].Rows != 5000 {
		t.Fatalf("manifest %+v", m)
	}
	needed := map[string]bool{}
	for _, e := range m.Extensions {
		needed[e.Name] = e.Needed
	}
	if len(needed) != 3 || !needed["citext"] || needed["pgcrypto"] || needed["pg_trgm"] {
		t.Fatalf("extensions %+v", m.Extensions)
	}
	if got := strings.Join(m.Roles, " "); got != "postgres shop_owner shop_policy shop_reader" {
		t.Fatalf("roles %q", got)
	}

	for name, id := range map[string]age.Identity{"project_key": w.project, "recovery_key": w.recovery} {
		back := s.newDB(t, name, `CREATE EXTENSION citext`)
		file := filepath.Join(t.TempDir(), "dump")
		if err := os.WriteFile(file, open(t, sealed, id), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(testTools+"/pg_restore", "--exit-on-error", "--no-owner", "-d", s.url("postgres", name), file).CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", name, out)
		}
		var n int
		if err := back.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM "Shop ""x"".*".items) + (SELECT count(*) FROM "Shop ""x"".*".parted)`).Scan(&n); err != nil || n != 5007 {
			t.Fatalf("%s: %d rows, %v", name, n, err)
		}
	}
}

// The counts and the dump come from one snapshot, whatever is written meanwhile.
func TestRowsWrittenDuringTheRunAreInNeither(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	conn := s.newDB(t, "busy", `CREATE SCHEMA s; CREATE TABLE s.t (id int); INSERT INTO s.t SELECT generate_series(1, 10)`)
	w := newWorld(t, s.url("postgres", "busy"), "s")
	w.adjust = func(j *job) {
		step := j.step
		j.step = func(name string) {
			step(name)
			if name == "dump" {
				if _, err := conn.Exec(t.Context(), `INSERT INTO s.t SELECT generate_series(11, 20)`); err != nil {
					t.Error(err)
				}
			}
		}
	}
	if code, res, _ := w.run(t.Context()); code != 0 || res.Rows != 10 {
		t.Fatalf("result %+v", res)
	}
	file := filepath.Join(t.TempDir(), "dump")
	if err := os.WriteFile(file, open(t, w.store.files["/d.dump.age"], w.project), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(testTools+"/pg_restore", "--data-only", "-f", "-", file).Output()
	if err != nil || strings.Contains(string(out), "\n11\n") || !strings.Contains(string(out), "\n10\n") {
		t.Fatalf("the dump does not match the snapshot (%v)", err)
	}
}

func TestEmptySchema(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.newDB(t, "hollow", `CREATE SCHEMA s`)
	if code, res, _ := newWorld(t, s.url("postgres", "hollow"), "s").run(t.Context()); code != 0 || res.Tables != 0 || res.Rows != 0 {
		t.Fatalf("result %+v", res)
	}
}

func TestSlowCountIsSkipped(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.newDB(t, "slow", `CREATE SCHEMA s; CREATE TABLE s.a (id int); CREATE TABLE s.b (id int); INSERT INTO s.b VALUES (1);
		INSERT INTO s.a SELECT generate_series(1, 3000000)`)
	w := newWorld(t, s.url("postgres", "slow"), "s")
	w.adjust = func(j *job) { j.countLimit = 20 * time.Millisecond }
	code, res, _ := w.run(t.Context())
	if code != 0 || res.Skipped != 1 || res.Rows != 1 || res.Tables != 2 {
		t.Fatalf("result %+v", res)
	}
}

func TestDatabaseRefusals(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	conn := s.newDB(t, "refuse", `CREATE ROLE weak LOGIN; CREATE ROLE nologin_user;
		CREATE SCHEMA s; CREATE TABLE s.t (id int); GRANT USAGE ON SCHEMA s TO weak;
		CREATE SCHEMA rls; CREATE TABLE rls.t (id int); GRANT USAGE ON SCHEMA rls TO weak; GRANT SELECT ON rls.t TO weak;
		ALTER TABLE rls.t ENABLE ROW LEVEL SECURITY; CREATE POLICY p ON rls.t USING (id > 5);
		CREATE SCHEMA seq; CREATE SEQUENCE seq.n; GRANT USAGE ON SCHEMA seq TO weak;`)
	for _, c := range []struct {
		name, user, schema string
		want               Reason
		code               string
	}{
		{"missing schema", "postgres", "nope", ReasonSchemaMissing, ""},
		{"no right to read", "weak", "s", ReasonPermission, "42501"},
		{"hidden rows", "weak", "rls", ReasonRowSecurity, "42501"},
		{"only pg_dump sees it", "weak", "seq", ReasonPermission, ""},
		{"no login", "nologin_user", "s", ReasonLogin, "28000"},
	} {
		w := newWorld(t, s.url(c.user, "refuse"), c.schema)
		if _, res, _ := w.run(t.Context()); res.Reason != c.want || res.Code != c.code {
			t.Errorf("%s: %+v, want %s %s", c.name, res, c.want, c.code)
		}
		if w.store.puts != 0 {
			t.Errorf("%s: something was uploaded", c.name)
		}
	}
	if _, res, _ := newWorld(t, "postgres://u:marker-password@127.0.0.1:1/x", "s").run(t.Context()); res.Reason != ReasonConnect {
		t.Errorf("closed port: %+v", res)
	}
	if _, err := conn.Exec(t.Context(), `CREATE SCHEMA timescaledb_information; CREATE VIEW timescaledb_information.hypertables AS SELECT 's'::name AS hypertable_schema`); err != nil {
		t.Fatal(err)
	}
	if _, res, _ := newWorld(t, s.url("postgres", "refuse"), "s").run(t.Context()); res.Reason != ReasonHypertable {
		t.Errorf("hypertable: %+v", res)
	}
	if code, res, _ := newWorld(t, s.url("postgres", "refuse"), "rls").run(t.Context()); code != 0 {
		t.Errorf("another schema beside the hypertable: %+v", res)
	}
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	s.newDB(t, "fails", `CREATE SCHEMA s; CREATE TABLE s.t (id int, v text); INSERT INTO s.t SELECT i, md5(i::text) FROM generate_series(1, 20000) i`)
	fake := func(name, script string) func(*job) {
		return func(j *job) {
			dir := t.TempDir()
			for _, tool := range []string{"pg_dump", "pg_restore"} {
				if tool == name {
					if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Symlink(filepath.Join(testTools, tool), filepath.Join(dir, tool)); err != nil {
					t.Fatal(err)
				}
			}
			j.toolsDir = func(int) string { return dir }
		}
	}
	for _, c := range []struct {
		name   string
		adjust func(*job)
		answer func(int) int
		want   Reason
		code   string
	}{
		{"a dump cut short", fake("pg_dump", testTools+`/pg_dump "$@" | head -c 100000`), nil, ReasonCheck, ""},
		{"pg_dump fails after its output", fake("pg_dump", testTools+`/pg_dump "$@"; echo marker-detail >&2; exit 1`), nil, ReasonDump, ""},
		{"pg_restore stops early", fake("pg_restore", "exit 1"), nil, ReasonCheck, ""},
		{"programs missing", func(j *job) { j.toolsDir = func(int) string { return "/nonexistent" } }, nil, ReasonCheck, ""},
		{"too big", func(j *job) { j.maxBytes = 50_000 }, nil, ReasonTooBig, ""},
		{"time limit", func(j *job) { fake("pg_dump", "exec sleep 30")(j); j.timeout = 500 * time.Millisecond }, nil, ReasonTimeout, ""},
		{"link refused", nil, func(int) int { return 403 }, ReasonUploadRefused, "403"},
		{"redirect not followed", nil, func(int) int { return 307 }, ReasonUploadRefused, "307"},
		{"storage down", nil, func(int) int { return 503 }, ReasonUpload, "503"},
		{"manifest refused", nil, func(n int) int { return map[bool]int{true: 403}[n > 1] }, ReasonUploadRefused, "403"},
	} {
		w := newWorld(t, s.url("postgres", "fails"), "s")
		w.adjust, w.store.answer = c.adjust, c.answer
		began := time.Now()
		if _, res, _ := w.run(t.Context()); res.Reason != c.want || res.Code != c.code {
			t.Errorf("%s: %+v, want %s %s", c.name, res, c.want, c.code)
		}
		if time.Since(began) > 10*time.Second {
			t.Errorf("%s took %s", c.name, time.Since(began))
		}
	}

	w := newWorld(t, s.url("postgres", "fails"), "s")
	w.store.answer = func(n int) int { return map[bool]int{true: 503}[n == 1] }
	if code, res, _ := w.run(t.Context()); code != 0 || w.store.puts != 3 {
		t.Errorf("one storage error: %+v after %d puts", res, w.store.puts)
	}

	ctx, cancel := context.WithCancel(t.Context())
	w = newWorld(t, s.url("postgres", "fails"), "s")
	w.adjust = func(j *job) {
		j.step = func(name string) {
			if name == "dump" {
				cancel()
			}
		}
	}
	if _, res, _ := w.run(ctx); res.Reason != ReasonStopped {
		t.Errorf("stopped: %+v", res)
	}
}
