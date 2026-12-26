package backup

import (
	"io"
	"maps"
	"net"
	"strings"
	"testing"
	"time"
)

// move sets the world up like an API that moves the clinic to a new database.
type move struct {
	*world
	from, to string
	backup   map[string]string // the environment of a backup
	copied   Result
}

func (m *move) copy(marks string) (int, Result) {
	m.t.Helper()
	m.env = maps.Clone(m.backup)
	m.env[EnvMarks] = marks
	code, res, _ := m.run(m.t.Context())
	if code == 0 {
		m.copied = res
	}
	return code, res
}

func (m *move) load(marks string) (int, Result) {
	m.t.Helper()
	m.reading(ModeRestore, "d", m.copied, m.project)
	m.env[EnvDatabaseURL], m.env[EnvMarks] = m.to, marks
	code, res, _ := m.run(m.t.Context())
	return code, res
}

func (m *move) look(marks string) (int, Result) {
	m.t.Helper()
	m.env = map[string]string{EnvMode: ModeCheck, EnvDatabaseURL: m.from, EnvSchemas: m.backup[EnvSchemas], EnvTimeoutSec: "60", EnvMarks: marks}
	code, res, _ := m.run(m.t.Context())
	return code, res
}

func newMove(t *testing.T) (m *move, s *server, do func(string)) {
	t.Helper()
	s = startServer(t, "max_prepared_transactions=2")
	url, do := s.clinic(t, "clinic")
	s.sql(t, "postgres", "postgres", `CREATE DATABASE fresh OWNER clinic`)
	w := newWorld(t, url, "public", lab)
	return &move{world: w, from: url, to: s.url("clinic", "fresh"), backup: w.env}, s, do
}

func TestMove(t *testing.T) {
	t.Parallel()
	m, s, do := newMove(t)
	was := s.asIs(t, "clinic")

	// Two rehearsals while the services run, then the last copy.
	live := s.hold(t, "clinic", "clinic")
	if code, res := m.copy(""); code != 0 || res.Marks != "" {
		t.Fatalf("%+v", res)
	}
	code, first := m.load(MarksEmpty)
	if code != 0 || first.Marks == "" {
		t.Fatalf("%+v", first)
	}
	if code, res := m.load(MarksEmpty); code == 0 || res.Reason != ReasonNotEmpty {
		t.Fatalf("a second rehearsal without marks: %+v", res)
	}
	code, second := m.load(first.Marks)
	if code != 0 || second.Marks == "" || second.Marks == first.Marks {
		t.Fatalf("%+v", second)
	}
	if code, res := m.copy(MarksTake); code == 0 || res.Reason != ReasonInUse {
		t.Fatalf("somebody is connected: %+v", res)
	}
	s.leave(t, live)
	code, last := m.copy(MarksTake)
	if code != 0 || last.Marks == "" {
		t.Fatalf("%+v", last)
	}
	if code, res := m.load(second.Marks); code != 0 {
		t.Fatalf("%+v", res)
	}
	if now := s.asIs(t, "fresh"); now != was {
		t.Fatal(firstDifference(was, now))
	}
	// Reading, VACUUM and ANALYZE are no writes, and the copy itself is none.
	do(`VACUUM ANALYZE`)
	do(`SELECT count(*) FROM public.people`)
	if code, res := m.look(last.Marks); code != 0 || res.Mode != ModeCheck {
		t.Fatalf("%+v", res)
	}
}

// Whatever is written to the old database after the last copy is noticed.
func TestLateWritesAreNoticed(t *testing.T) {
	t.Parallel()
	m, s, do := newMove(t)
	// In this order: a DELETE after the TRUNCATE would write nothing.
	for _, late := range []struct{ name, sql string }{
		{"insert", `INSERT INTO public.people (name) VALUES ('late')`},
		{"update", `UPDATE "Lab ""x""".visits SET kind = 'b' WHERE id = 1`},
		{"delete", `DELETE FROM "Lab ""x""".parted`},
		{"truncate", `TRUNCATE "Lab ""x""".parted`},
		{"new table", `CREATE TABLE public.late (id int)`},
		{"sequence", `SELECT nextval(pg_get_serial_sequence('public.people', 'id'))`},
		{"trigger", `CREATE TRIGGER late BEFORE UPDATE ON public.people FOR EACH ROW EXECUTE FUNCTION suppress_redundant_updates_trigger()`},
		{"second trigger", `CREATE TRIGGER later BEFORE UPDATE ON public.people FOR EACH ROW EXECUTE FUNCTION suppress_redundant_updates_trigger()`},
		{"default", `ALTER TABLE public.people ALTER name SET DEFAULT 'a'`},
		{"changed default", `ALTER TABLE public.people ALTER name SET DEFAULT 'b'`},
		{"enum value", `ALTER TYPE "Lab ""x""".kind ADD VALUE 'late'`},
		{"replace function", `CREATE OR REPLACE FUNCTION public.shout(t text) RETURNS text LANGUAGE sql IMMUTABLE AS 'SELECT t'`},
	} {
		code, res := m.copy(MarksTake)
		if code != 0 {
			t.Fatalf("%s: %+v", late.name, res)
		}
		do(late.sql)
		if code, res := m.look(res.Marks); code == 0 || res.Reason != ReasonChanged {
			t.Errorf("%s: %+v", late.name, res)
		}
	}
	// Written between the marks and the copy: the copy has it, and the move
	// fails all the same. A write that is not in the copy cannot be missed.
	m.onStep("count", func() { do(`INSERT INTO public.people (name) VALUES ('during')`) })
	code, res := m.copy(MarksTake)
	m.adjust = nil
	if code != 0 {
		t.Fatalf("%+v", res)
	}
	if code, late := m.look(res.Marks); code == 0 || late.Reason != ReasonChanged {
		t.Fatalf("%+v", late)
	}
	// Somebody who is connected may have written what is not counted yet.
	_, res = m.copy(MarksTake)
	s.hold(t, "clinic", "clinic")
	if code, late := m.look(res.Marks); code == 0 || late.Reason != ReasonInUse {
		t.Fatalf("%+v", late)
	}
}

// A session that Postgres is still ending counts as connected, so the tests
// wait for the sessions they ended themselves. Without that wait a test fails
// now and then on a busy machine.
func TestEndedSessionsAreWaitedFor(t *testing.T) {
	t.Parallel()
	m, s, _ := newMove(t)
	code, res := m.copy(MarksTake)
	if code != 0 {
		t.Fatalf("%+v", res)
	}
	slow := &server{port: slowGoodbye(t, s.port)}
	m.from = slow.url("clinic", "clinic")
	slow.sql(t, "clinic", "clinic", `SELECT 1`)
	for _, after := range []string{"a statement", "a run"} {
		if code, res := m.look(res.Marks); code != 0 {
			t.Errorf("after %s: %+v", after, res)
		}
	}
}

// slowGoodbye passes connections on to a server, which hears of the end of
// each one late.
func slowGoodbye(t *testing.T, to string) (port string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", "127.0.0.1:"+to)
			if err != nil {
				in.Close()
				continue
			}
			go func() { _, _ = io.Copy(in, out); in.Close() }()
			go func() {
				defer out.Close()
				b := make([]byte, 32<<10)
				for {
					n, err := in.Read(b)
					if err != nil || string(b[:n]) == "X\x00\x00\x00\x04" { // Terminate
						time.Sleep(300 * time.Millisecond)
						return
					}
					if _, err := out.Write(b[:n]); err != nil {
						return
					}
				}
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(l.Addr().String())
	return port
}

// When the write counts cannot be trusted, the move does not go on.
func TestMoveNeedsTheCounts(t *testing.T) {
	t.Parallel()
	m, s, do := newMove(t)
	write := func() { do(`UPDATE public.people SET name = name`) } // only the counts show it

	// Set back to 0 before the marks and again after the write.
	for name, forget := range map[string]func(){
		"crash": func() { s.crash(t) },
		"reset": func() { s.sql(t, "postgres", "clinic", `SELECT pg_stat_reset()`) },
	} {
		forget()
		code, res := m.copy(MarksTake)
		if code != 0 {
			t.Fatalf("%s: %+v", name, res)
		}
		write()
		forget()
		if code, late := m.look(res.Marks); code == 0 || late.Reason != ReasonChanged {
			t.Errorf("%s: %+v", name, late)
		}
	}

	_, good := m.copy(MarksTake)
	for _, off := range []string{"DATABASE clinic SET track_counts = off", "ROLE clinic SET track_counts = 'false'", "ROLE clinic IN DATABASE clinic SET track_counts = 0"} {
		s.sql(t, "postgres", "postgres", "ALTER "+off)
		if code, res := m.look(good.Marks); code == 0 || res.Reason != ReasonUncounted {
			t.Errorf("%s: %+v", off, res)
		}
		if code, res := m.copy(MarksTake); code == 0 || res.Reason != ReasonUncounted {
			t.Errorf("%s: %+v", off, res)
		}
		s.sql(t, "postgres", "postgres", "ALTER "+strings.Split(off, " SET ")[0]+" RESET track_counts")
	}
	if code, res := m.look(good.Marks); code != 0 {
		t.Fatalf("%+v", res)
	}

	// It has no session, and its rows appear when it is committed.
	do(`BEGIN; UPDATE public.people SET name = name; PREPARE TRANSACTION 'late'`)
	for name, run := range map[string]func() (int, Result){
		"copy": func() (int, Result) { return m.copy(MarksTake) },
		"look": func() (int, Result) { return m.look(good.Marks) },
	} {
		if code, res := run(); code == 0 || res.Reason != ReasonPrepared || len(res.Names) != 1 || res.Names[0] != "clinic" {
			t.Errorf("%s: %+v", name, res)
		}
	}
	do(`COMMIT PREPARED 'late'`)
	if code, res := m.look(good.Marks); code == 0 || res.Reason != ReasonChanged {
		t.Fatalf("%+v", res)
	}
}

// A new database that somebody used is not overwritten.
func TestMoveKeepsWhatTheTargetHolds(t *testing.T) {
	t.Parallel()
	m, s, _ := newMove(t)
	m.copy("")
	s.sql(t, "clinic", "fresh", `CREATE EXTENSION citext`) // an extension alone is nothing of theirs
	code, loaded := m.load(MarksEmpty)
	if code != 0 {
		t.Fatalf("%+v", loaded)
	}
	s.sql(t, "clinic", "fresh", `INSERT INTO public.people (name) VALUES ('new life')`)
	was := s.asIs(t, "fresh")
	if code, res := m.load(loaded.Marks); code == 0 || res.Reason != ReasonNotEmpty {
		t.Fatalf("%+v", res)
	}
	if now := s.asIs(t, "fresh"); now != was {
		t.Fatal(firstDifference(was, now))
	}
	for _, sql := range []string{`CREATE TYPE public.mood AS ENUM ('ok')`, `CREATE FUNCTION public.one() RETURNS int LANGUAGE sql AS 'SELECT 1'`, `CREATE SEQUENCE public.n`,
		`CREATE COLLATION public.c FROM "C"`, `CREATE TEXT SEARCH CONFIGURATION public.words (COPY = simple)`, `CREATE OPERATOR public.=== (LEFTARG = int, RIGHTARG = int, FUNCTION = int4eq)`} {
		s.sql(t, "clinic", "fresh", `DROP SCHEMA public CASCADE; DROP SCHEMA IF EXISTS "Lab ""x""" CASCADE; CREATE SCHEMA public;`+sql)
		if code, res := m.load(MarksEmpty); code == 0 || res.Reason != ReasonNotEmpty {
			t.Fatalf("%s: %+v", sql, res)
		}
	}
	// Default privileges are nothing of theirs either.
	s.sql(t, "clinic", "fresh", `DROP SCHEMA public CASCADE; CREATE SCHEMA public; ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO PUBLIC`)
	code, loaded = m.load(MarksEmpty)
	if code != 0 {
		t.Fatalf("%+v", loaded)
	}
	// Used by somebody who came and left during the safety backup.
	m.onStep("verify", func() {
		s.sql(t, "clinic", "fresh", `SELECT nextval(pg_get_serial_sequence('public.people', 'id'))`)
	})
	if code, res := m.load(loaded.Marks); code == 0 || res.Reason != ReasonNotEmpty {
		t.Fatalf("%+v", res)
	}
}
