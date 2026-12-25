package backup

import (
	"context"
	"maps"
	"testing"

	"github.com/jackc/pgx/v5"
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
	s = startServer(t)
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
	live, err := pgx.Connect(t.Context(), m.from)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close(context.Background())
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
	live.Close(t.Context())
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
	m, _, do := newMove(t)
	// In this order: a DELETE after the TRUNCATE would write nothing.
	for _, late := range []struct{ name, sql string }{
		{"insert", `INSERT INTO public.people (name) VALUES ('late')`},
		{"update", `UPDATE "Lab ""x""".visits SET kind = 'b' WHERE id = 1`},
		{"delete", `DELETE FROM "Lab ""x""".parted`},
		{"truncate", `TRUNCATE "Lab ""x""".parted`},
		{"new table", `CREATE TABLE public.late (id int)`},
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
	conn, err := pgx.Connect(t.Context(), m.from)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if code, late := m.look(res.Marks); code == 0 || late.Reason != ReasonInUse {
		t.Fatalf("%+v", late)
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
	for _, sql := range []string{`CREATE TYPE public.mood AS ENUM ('ok')`, `CREATE FUNCTION public.one() RETURNS int LANGUAGE sql AS 'SELECT 1'`, `CREATE SEQUENCE public.n`} {
		s.sql(t, "clinic", "fresh", `DROP SCHEMA public CASCADE; DROP SCHEMA IF EXISTS "Lab ""x""" CASCADE; CREATE SCHEMA public;`+sql)
		if code, res := m.load(MarksEmpty); code == 0 || res.Reason != ReasonNotEmpty {
			t.Fatalf("%s: %+v", sql, res)
		}
	}
}
