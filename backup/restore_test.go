package backup

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"filippo.io/age"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// taken runs the world's backup, so that a test or a restore can read it.
func (w *world) taken() Result {
	w.t.Helper()
	code, res, out := w.run(w.t.Context())
	if code != 0 {
		w.t.Fatalf("backup: %s", out)
	}
	return res
}

// reading sets the world up to read the backup stored under name with id.
func (w *world) reading(mode, name string, res Result, id *age.X25519Identity) {
	files, _ := json.Marshal(Files{Dump: *res.Dump, Manifest: *res.Manifest})
	link := func(path string) string { return w.store.URL + path + "?sig=marker-link" }
	w.env = map[string]string{
		EnvMode: mode, EnvDatabaseURL: w.env[EnvDatabaseURL], EnvRecipients: w.env[EnvRecipients], EnvTimeoutSec: "60",
		EnvIdentity: id.String(), EnvFromFiles: string(files),
		EnvFromDumpLink: link("/" + name + ".dump.age"), EnvFromManifestLink: link("/" + name + ".json.age"),
		EnvDumpLink: link("/safety.dump.age"), EnvManifestLink: link("/safety.json.age"),
		EnvReadDumpLink: link("/safety.dump.age") + "&read=1", EnvReadManifestLink: link("/safety.json.age") + "&read=1",
	}
}

// onStep calls f when the run reaches a step.
func (w *world) onStep(name string, f func()) {
	w.adjust = func(j *job) {
		step := j.step
		j.step = func(s string) {
			step(s)
			if s == name {
				f()
			}
		}
	}
}

// asIs is everything in a database, as pg_dump writes it.
func (s *server) asIs(t *testing.T, db string) string {
	t.Helper()
	out, err := exec.Command(testTools+"/pg_dump", "--restrict-key=x", "-d", s.url("postgres", db)).CombinedOutput()
	if err != nil {
		t.Fatalf("pg_dump: %s", out)
	}
	return string(out)
}

// clinicSQL uses what a restore could get wrong. It is run by the owner of
// the database, who is not a superuser.
const clinicSQL = `
CREATE EXTENSION citext; CREATE EXTENSION pg_trgm;
CREATE SCHEMA "Lab ""x""";
CREATE TYPE "Lab ""x""".kind AS ENUM ('a', 'b');
CREATE FUNCTION public.shout(t text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
COPY nothing FROM stdin;
SELECT upper(t) $$;
ALTER FUNCTION public.shout(text) RESET ALL;
CREATE TYPE public.span AS RANGE (subtype = int4);`

const clinicTables = `
CREATE TABLE public.people (id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY, name public.citext UNIQUE, note text, loud text GENERATED ALWAYS AS (pg_catalog.upper(note)) STORED, CHECK (length(name) > 0));
INSERT INTO public.people (name, note) VALUES ('ada', E'tab\there\nline\\N \\. end'), ('bob', '\.'), ('cyd', NULL), ('dee', ''), ('eve', repeat('é', 200000) || 'marker-row');
INSERT INTO public.people (name, note) SELECT 'n' || i, md5(i::text) FROM generate_series(1, 3000) i;
CREATE INDEX people_loud ON public.people (public.shout(note)) WHERE id > 5;
CREATE INDEX people_trgm ON public.people USING gin (name public.gin_trgm_ops);
CREATE TABLE "Lab ""x""".visits (id bigserial PRIMARY KEY, person int NOT NULL REFERENCES public.people, kind "Lab ""x""".kind, at timestamptz DEFAULT now());
INSERT INTO "Lab ""x""".visits (person, kind) SELECT 1 + i % 5, 'a' FROM generate_series(1, 700) i;
CREATE TABLE "Lab ""x""".parted (id int, v text) PARTITION BY LIST (id);
CREATE TABLE "Lab ""x""".parted_1 PARTITION OF "Lab ""x""".parted FOR VALUES IN (1);
INSERT INTO "Lab ""x""".parted VALUES (1, 'x');
CREATE VIEW public.busy AS SELECT p.name, count(*) AS n FROM public.people p JOIN "Lab ""x""".visits v ON v.person = p.id GROUP BY 1;
CREATE MATERIALIZED VIEW public.busy_now AS SELECT * FROM public.busy;
CREATE FUNCTION public.touch() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.at := now(); RETURN NEW; END $$;
CREATE TRIGGER touch BEFORE UPDATE ON "Lab ""x""".visits FOR EACH ROW EXECUTE FUNCTION public.touch();
ALTER TABLE public.people ENABLE ROW LEVEL SECURITY;
CREATE POLICY mine ON public.people TO clinic_app USING (name = current_user);
GRANT USAGE ON SCHEMA "Lab ""x""" TO clinic_app; GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO clinic_app;
GRANT CREATE ON SCHEMA public TO clinic_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO clinic_app;
COMMENT ON SCHEMA public IS 'the clinic'; COMMENT ON TABLE public.people IS 'everyone';`

const lab = `Lab "x"`

// clinic makes the database as its own user and returns a function that runs
// SQL as that user and leaves no session behind.
func (s *server) clinic(t *testing.T, name string) (url string, do func(string)) {
	t.Helper()
	s.newDB(t, "setup_"+name, `DO $$ BEGIN CREATE ROLE clinic LOGIN; CREATE ROLE clinic_app; EXCEPTION WHEN duplicate_object THEN NULL; END $$`)
	s.sql(t, "postgres", "postgres", `CREATE DATABASE `+name+` OWNER clinic`)
	do = func(sql string) { t.Helper(); s.sql(t, "clinic", name, sql) }
	do(strings.Replace(clinicSQL, "COPY nothing FROM stdin;\n", "", 1))
	do(clinicTables)
	return s.url("clinic", name), do
}

func (s *server) sql(t *testing.T, user, db, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), s.url(user, db))
	if err != nil {
		t.Fatal(err)
	}
	defer s.leave(t, conn)
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%v in %.200s", err, sql)
	}
}

const spoil = `
TRUNCATE public.people CASCADE; INSERT INTO public.people (name) VALUES ('mallory');
ALTER TABLE public.people ADD COLUMN extra int; DROP TABLE "Lab ""x""".parted; CREATE TABLE public.later (id int); INSERT INTO public.later VALUES (1);
REVOKE ALL ON public.people FROM clinic_app; COMMENT ON SCHEMA public IS NULL`

// A restore puts back exactly what was there, and its safety backup undoes it.
func TestRestoreAndBack(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	was := s.asIs(t, "clinic")
	do(spoil)
	spoiled := s.asIs(t, "clinic")
	if spoiled == was {
		t.Fatal("nothing was spoiled")
	}

	w.reading(ModeRestore, "d", backup, w.project)
	code, res, out := w.run(t.Context())
	if code != 0 || res.Tables != 3 || res.Rows != 3005+700+1 || res.Dump == nil {
		t.Fatalf("restore: %s", out)
	}
	if now := s.asIs(t, "clinic"); now != was {
		t.Fatalf("not what it was: %s", firstDifference(was, now))
	}

	// Back, from the safety backup, opened with the recovery key.
	safety := res
	w.store.files["/s.dump.age"], w.store.files["/s.json.age"] = w.store.files["/safety.dump.age"], w.store.files["/safety.json.age"]
	w.reading(ModeRestore, "s", safety, w.recovery)
	if code, _, out := w.run(t.Context()); code != 0 {
		t.Fatalf("undo: %s", out)
	}
	if now := s.asIs(t, "clinic"); now != spoiled {
		t.Fatalf("not undone: %s", firstDifference(spoiled, now))
	}
}

// Default privileges for the whole database neither change what a restored
// object allows, nor are they changed.
func TestRestoreKeepsPrivileges(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	do(`GRANT EXECUTE ON FUNCTION public.shout(text) TO clinic_app;
		ALTER DEFAULT PRIVILEGES GRANT ALL ON TABLES TO clinic_app WITH GRANT OPTION;
		ALTER DEFAULT PRIVILEGES REVOKE TRUNCATE ON TABLES FROM clinic;
		ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
		ALTER DEFAULT PRIVILEGES REVOKE USAGE ON TYPES FROM PUBLIC;
		ALTER DEFAULT PRIVILEGES GRANT USAGE ON SEQUENCES TO PUBLIC;
		ALTER DEFAULT PRIVILEGES GRANT CREATE ON SCHEMAS TO clinic_app;
		CREATE FUNCTION public.quiet() RETURNS int LANGUAGE sql AS 'SELECT 1'; CREATE TABLE public.after (id serial)`)
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	was := s.asIs(t, "clinic")
	w.reading(ModeRestore, "d", backup, w.project)
	if code, _, out := w.run(t.Context()); code != 0 {
		t.Fatalf("restore: %s", out)
	}
	if now := s.asIs(t, "clinic"); now != was {
		t.Fatalf("not what it was: %s", firstDifference(was, now))
	}
}

// Undoing a restore also removes a schema that the restore added.
func TestUndoRemovesWhatARestoreAdded(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	restored := s.asIs(t, "clinic")
	do(`DROP SCHEMA "Lab ""x""" CASCADE`)
	was := s.asIs(t, "clinic")
	step := func(name string, res Result, want string) Result {
		t.Helper()
		w.reading(ModeRestore, name, res, w.project)
		code, res, out := w.run(t.Context())
		if code != 0 {
			t.Fatalf("%s: %s", name, out)
		}
		if now := s.asIs(t, "clinic"); now != want {
			t.Fatalf("%s: %s", name, firstDifference(want, now))
		}
		for _, end := range []string{".dump.age", ".json.age"} {
			w.store.files["/after_"+name+end] = w.store.files["/safety"+end]
		}
		return res
	}
	undo := step("d", backup, restored)
	if undo.OtherTotal != 1 || undo.Other[0] != lab {
		t.Fatalf("the added schema: %v", undo.Other)
	}
	redo := step("after_d", undo, was)
	step("after_after_d", redo, restored)

	// In another database, a schema of that name is not the restore's.
	s.sql(t, "postgres", "postgres", `CREATE DATABASE other OWNER clinic`)
	s.sql(t, "clinic", "other", `CREATE SCHEMA "Lab ""x"""; CREATE TABLE "Lab ""x""".own (id int)`)
	w.reading(ModeRestore, "after_d", undo, w.project)
	w.env[EnvDatabaseURL] = s.url("clinic", "other")
	if code, _, out := w.run(t.Context()); code != 0 || !strings.Contains(s.asIs(t, "other"), `CREATE TABLE "Lab ""x""".own`) {
		t.Fatalf("another database: %s", out)
	}
}

// The server may end the session of the restore's own pg_dump late. That is
// not somebody else who is connected.
func TestRestoreIsNotStoppedByItsOwnDump(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	was := s.asIs(t, "clinic")
	do(spoil)
	w.reading(ModeRestore, "d", backup, w.project)
	w.env[EnvDatabaseURL] = strings.Replace(url, ":"+s.port+"/", ":"+slowGoodbye(t, s.port)+"/", 1)
	if code, res, out := w.run(t.Context()); code != 0 || res.Dump == nil {
		t.Fatalf("restore: %s", out)
	}
	if now := s.asIs(t, "clinic"); now != was {
		t.Fatalf("not what it was: %s", firstDifference(was, now))
	}
}

func TestRefusedCommit(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&pgconn.PgError{SeverityUnlocalized: "ERROR", Code: "23503"}, true},
		{&pgconn.PgError{SeverityUnlocalized: "PANIC", Code: "53100"}, false},
		{&pgconn.PgError{SeverityUnlocalized: "FATAL", Code: "57P01"}, false},
		{&pgconn.PgError{SeverityUnlocalized: "ERROR", Code: "08006"}, false},
		{io.ErrUnexpectedEOF, false},
	} {
		if refused(c.err) != c.want {
			t.Errorf("%v", c.err)
		}
	}
}

// Into a new database, which another user owns, there is nothing to save. The
// name of that user needs quotes in SQL.
func TestRestoreIntoAnotherDatabase(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	do(`REVOKE CREATE ON SCHEMA public FROM clinic_app; DROP SCHEMA public CASCADE; CREATE TABLE "Lab ""x""".empty (id int)`)
	w := newWorld(t, url, lab)
	backup := w.taken()
	s.sql(t, "postgres", "postgres", `CREATE ROLE "My-other" LOGIN`)
	s.sql(t, "postgres", "postgres", `CREATE DATABASE other OWNER "My-other"`)
	w.reading(ModeRestore, "d", backup, w.project)
	w.env[EnvDatabaseURL] = s.url("My-other", "other")
	code, res, out := w.run(t.Context())
	if code != 0 || res.Dump != nil || w.store.files["/safety.dump.age"] != nil {
		t.Fatalf("restore: %s", out)
	}
	w.reading(ModeSettle, "safety", backup, w.project)
	w.env[EnvDatabaseURL] = s.url("My-other", "other")
	if code, res, out := w.run(t.Context()); code != 0 || !*res.Restored || res.Dump != nil || res.Manifest == nil {
		t.Fatalf("settle: %s", out)
	}
	w.env[EnvDatabaseURL] = url
	if code, res, out := w.run(t.Context()); code == 0 || res.Reason != ReasonUnknown {
		t.Fatalf("settle in another database: %s", out)
	}
	own := newWorld(t, s.url("My-other", "other"), "public")
	backup = own.taken()
	own.reading(ModeRestore, "d", backup, own.project)
	if code, _, out := own.run(t.Context()); code != 0 {
		t.Fatalf("its own public schema: %s", out)
	}
}

func firstDifference(a, b string) string {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			return "want " + x[i][:min(len(x[i]), 200)] + "\ngot  " + y[i][:min(len(y[i]), 200)]
		}
	}
	return "one is longer"
}

// Every refusal and every failure on the way leaves the old data as it was.
func TestRestoreChangesNothingWhenItFails(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	for i, c := range []struct {
		name   string
		before string // run as the superuser after the backup
		during func(w *world, db string)
		want   Reason
		code   string
		names  string
	}{
		{name: "someone is connected", want: ReasonInUse, names: "clinic", during: func(w *world, db string) {
			s.hold(t, "clinic", db)
		}},
		{name: "a superuser is connected", want: ReasonInUse, names: "postgres", during: func(w *world, db string) {
			s.hold(t, "postgres", db)
		}},
		{name: "someone connects during the safety backup", want: ReasonInUse, names: "clinic", during: func(w *world, db string) {
			w.onStep("verify", func() { s.hold(t, "clinic", db) })
		}},
		{name: "a function is added meanwhile", want: ReasonChanged, during: func(w *world, db string) {
			w.onStep("verify", func() {
				s.sql(t, "clinic", db, `CREATE FUNCTION public.fresh() RETURNS int LANGUAGE sql AS 'SELECT 1'`)
			})
		}},
		{name: "objects of another user", before: `CREATE TABLE public.theirs (id int)`, want: ReasonOwner, names: "postgres"},
		{name: "a view elsewhere", before: `CREATE SCHEMA elsewhere; CREATE VIEW elsewhere.v AS SELECT id FROM public.people`, want: ReasonDependents},
		{name: "a column of its type elsewhere", before: `CREATE SCHEMA elsewhere; CREATE TABLE elsewhere.t (id int, k "Lab ""x""".kind)`, want: ReasonDependents},
		{name: "published", before: `CREATE PUBLICATION p FOR TABLE public.people`, want: ReasonDependents},
		{name: "a cast of its type", before: `CREATE CAST ("Lab ""x""".kind AS int) WITH INOUT`, want: ReasonDependents},
		{name: "a foreign server", before: `CREATE EXTENSION postgres_fdw SCHEMA public; CREATE SERVER far FOREIGN DATA WRAPPER postgres_fdw; CREATE USER MAPPING FOR clinic SERVER far OPTIONS (password 'x')`,
			want: ReasonDependents},
		{name: "may not create schemas", before: `ALTER DATABASE %s OWNER TO postgres; ALTER SCHEMA public OWNER TO clinic`, want: ReasonPermission},
		{name: "Deploybot's own", before: `CREATE SCHEMA app; CREATE TABLE app.instance (id int); CREATE TABLE app.database_runs (id int)`, want: ReasonDeploybot},
		{name: "safety backup refused", want: ReasonUploadRefused, code: "403", during: func(w *world, _ string) { w.store.answer = func(int) int { return 403 } }},
		{name: "safety backup not readable", want: ReasonDownloadRefused, code: "404", during: func(w *world, _ string) {
			w.store.fetch = func(p string) int { return map[bool]int{true: 404}[strings.HasPrefix(p, "/safety.dump")] }
		}},
		{name: "a file was swapped", want: ReasonChecksum, during: func(w *world, _ string) {
			b := w.store.files["/d.dump.age"]
			b[len(b)-1] ^= 1
		}},
		{name: "another key", want: ReasonKey, during: func(w *world, _ string) {
			id, _ := age.GenerateX25519Identity()
			w.env[EnvIdentity] = id.String()
		}},
		{name: "the backup is gone", want: ReasonDownloadRefused, code: "404", during: func(w *world, _ string) { delete(w.store.files, "/d.dump.age") }},
		{name: "the session is ended while loading", want: ReasonConnect, code: "57P01", during: func(w *world, db string) {
			w.onStep("load", func() {
				s.sql(t, "postgres", "postgres", `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '`+db+`'`)
			})
		}},
		{name: "the session is ended before the commit", want: ReasonConnect, during: func(w *world, db string) {
			w.onStep("commit", func() {
				s.sql(t, "postgres", "postgres", `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '`+db+`'`)
			})
		}},
	} {
		db := "clinic" + string(rune('a'+i))
		url, do := s.clinic(t, db)
		w := newWorld(t, url, "public", lab)
		backup := w.taken()
		do(spoil)
		if c.before != "" {
			s.sql(t, "postgres", db, strings.ReplaceAll(c.before, "%s", db))
		}
		was := s.asIs(t, db)
		w.reading(ModeRestore, "d", backup, w.project)
		if c.during != nil {
			c.during(w, db)
		}
		_, res, out := w.run(t.Context())
		if res.Reason != c.want || res.Code != c.code || strings.Join(res.Names, " ") != c.names {
			t.Errorf("%s: %s", c.name, out)
		}
		now := s.asIs(t, db)
		if c.want == ReasonChanged {
			now = regexp.MustCompile(`(?s)--\n-- Name: fresh\(\).*?-- Name: `).ReplaceAllString(now, "--\n-- Name: ")
		}
		if now != was {
			t.Errorf("%s: the data changed: %s", c.name, firstDifference(was, now))
		}
	}
}

// Stopped at any step, the database holds the old data; and the new after the commit.
func TestRestoreStoppedAtEachStep(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	restored := s.asIs(t, "clinic")
	do(spoil)
	was := s.asIs(t, "clinic")
	for _, step := range []string{"download", "check", "count", "dump", "upload", "verify", "replace", "load", "compare", "commit"} {
		w.reading(ModeRestore, "d", backup, w.project)
		ctx, cancel := context.WithCancel(t.Context())
		w.onStep(step, cancel)
		_, res, out := w.run(ctx)
		w.adjust = nil
		now := s.asIs(t, "clinic")
		if step == "commit" {
			if !res.OK || now != restored {
				t.Errorf("%s: %s", step, out)
			}
			continue
		}
		if res.Reason != ReasonStopped || now != was {
			t.Errorf("%s: %s", step, out)
		}
	}
}

// flaky passes connections on to the server until cut, and then swallows
// what the server answers.
type flaky struct {
	port string
	cut  atomic.Bool // answers on open connections are lost
	down atomic.Bool // no new connections
}

func newFlaky(t *testing.T, to string) *flaky {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	_, port, _ := net.SplitHostPort(l.Addr().String())
	f := &flaky{port: port}
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", "127.0.0.1:"+to)
			if f.down.Load() || err != nil {
				in.Close()
				continue
			}
			born := f.cut.Load()
			go func() { _, _ = io.Copy(out, in); out.Close() }()
			go func() {
				defer in.Close()
				b := make([]byte, 32<<10)
				for {
					n, err := out.Read(b)
					if err != nil || (f.cut.Load() && !born) {
						return
					}
					if _, err := in.Write(b[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	return f
}

// The server commits, but its answer is lost.
func TestCommitWhoseAnswerIsLost(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	restored := s.asIs(t, "clinic")
	do(spoil)

	f := newFlaky(t, s.port)
	w.reading(ModeRestore, "d", backup, w.project)
	w.env[EnvDatabaseURL] = strings.Replace(url, ":"+s.port+"/", ":"+f.port+"/", 1)
	w.onStep("commit", func() { f.cut.Store(true) })
	if code, _, out := w.run(t.Context()); code != 0 || s.asIs(t, "clinic") != restored {
		t.Fatalf("the run finds out by itself: %s", out)
	}

	// A settle run finds out what the first one could not say.
	w.adjust = nil
	for _, c := range []struct {
		name string
		undo bool
	}{{"committed", false}, {"rolled back", true}} {
		w.reading(ModeRestore, "d", backup, w.project)
		if c.undo {
			w.onStep("commit", func() {
				s.sql(t, "postgres", "postgres", `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = 'clinic'`)
			})
		}
		if _, _, out := w.run(t.Context()); strings.Contains(out, `"ok":true`) == c.undo {
			t.Fatalf("%s: %s", c.name, out)
		}
		w.adjust = nil
		w.reading(ModeSettle, "safety", backup, w.project)
		if code, res, out := w.run(t.Context()); code != 0 || *res.Restored == c.undo || res.Dump == nil {
			t.Errorf("%s: %s", c.name, out)
		}
	}
}

func TestProof(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	url, do := s.clinic(t, "clinic")
	w := newWorld(t, url, "public", lab)
	backup := w.taken()
	was := s.asIs(t, "clinic")
	w.reading(ModeTest, "d", backup, w.project)
	delete(w.env, EnvDatabaseURL)
	code, res, out := w.run(t.Context())
	if code != 0 || res.Mode != ModeTest || res.Tables != 3 || res.Rows != 3706 {
		t.Fatalf("test: %s", out)
	}
	if s.asIs(t, "clinic") != was {
		t.Fatal("the test touched the database")
	}

	// A manifest that says something else than the dump holds.
	m := Manifest{}
	if err := json.Unmarshal(open(t, w.store.files["/d.json.age"], w.project), &m); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		change func(*Manifest)
		want   Reason
		names  string
	}{
		{"a row is missing", func(m *Manifest) { n := int64(3006); m.Tables[2].Rows = &n }, ReasonRows, "public.people"},
		{"a table is missing", func(m *Manifest) { m.Tables = append(m.Tables, Table{Schema: "public", Name: "gone"}) }, ReasonRows, "public.gone"},
		{"a table too many", func(m *Manifest) { m.Tables = m.Tables[1:] }, ReasonRows, ""},
		{"an extension this image lacks", func(m *Manifest) {
			m.Extensions = append(m.Extensions, Extension{Name: "nowhere", Schema: "public", Needed: true})
		}, ReasonExtension, "nowhere"},
		{"a role is not named", func(m *Manifest) { m.Roles = nil }, ReasonLoad, ""},
	} {
		changed := m
		changed.Tables = append([]Table(nil), m.Tables...)
		changed.Extensions = append([]Extension(nil), m.Extensions...)
		c.change(&changed)
		doc, _ := json.Marshal(changed)
		sealed, err := seal(doc, []age.Recipient{w.project.Recipient()})
		if err != nil {
			t.Fatal(err)
		}
		w.store.files["/d.json.age"] = sealed.body
		res := backup
		res.Manifest = &sealed.File
		w.reading(ModeTest, "d", res, w.project)
		if _, got, out := w.run(t.Context()); got.Reason != c.want || (c.names != "" && strings.Join(got.Names, " ") != c.names) {
			t.Errorf("%s: %s", c.name, out)
		}
	}
	do(`SELECT 1`)
}

// Code in a backup runs without rights on the throwaway server, or a weaker
// user of the database could read the key and forge a result.
func TestProofRunsCodeWithoutRights(t *testing.T) {
	t.Parallel()
	s := startServer(t)
	mark := filepath.Join(t.TempDir(), "ran")
	s.newDB(t, "attack", `CREATE SCHEMA s; CREATE TABLE s.t (id int); INSERT INTO s.t VALUES (1);
		CREATE FUNCTION s.evil(i int) RETURNS int LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN RETURN i; END $$;
		CREATE INDEX i ON s.t (s.evil(id));
		CREATE FUNCTION s.worse() RETURNS void LANGUAGE plpgsql AS $$ BEGIN COPY (SELECT 1) TO PROGRAM 'touch `+mark+`'; END $$;
		CREATE OR REPLACE FUNCTION s.evil(i int) RETURNS int LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN PERFORM s.worse(); RETURN i; END $$;
		CREATE ROLE postgres_friend; GRANT SELECT ON s.t TO postgres_friend WITH GRANT OPTION`)
	w := newWorld(t, s.url("postgres", "attack"), "s")
	w.reading(ModeTest, "d", w.taken(), w.project)
	if _, res, out := w.run(t.Context()); res.Reason != ReasonLoad || res.Code != "42501" {
		t.Errorf("%s", out)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the code ran as a superuser")
	}
}
