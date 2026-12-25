package backup

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Marks tell whether anybody wrote to the schemas of a database between two
// runs. A move uses them twice: the old database must not change after its
// last copy, and the new one is overwritten only while it is as the move left
// it.

// flushCounts makes Postgres publish the session's write counts right after
// its next commit instead of up to a second later.
const flushCounts = `SELECT pg_stat_force_next_flush()`

// marks changes with every row that is written, also by a transaction that
// was rolled back, and with every object that is made, altered or dropped.
// A TRUNCATE alters the table. Reading, VACUUM and ANALYZE change nothing. Lost
// counts, as after a crash of the server, look like a write.
func (s *snapshot) marks(ctx context.Context, schemas []string) (string, error) {
	objects, err := s.fingerprint(ctx, schemas)
	if err != nil {
		return "", err
	}
	var sum string
	err = s.tx.QueryRow(ctx, `
SELECT encode(sha256(convert_to($2 || coalesce(string_agg(format('%s:%s:%s:%s', c.oid,
  pg_stat_get_tuples_inserted(c.oid), pg_stat_get_tuples_updated(c.oid), pg_stat_get_tuples_deleted(c.oid)), ',' ORDER BY c.oid), ''), 'UTF8')), 'hex')
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = ANY($1) AND c.relkind IN ('r', 'm')`, schemas, objects).Scan(&sum)
	if err != nil {
		return "", dbFailure(err)
	}
	return sum, nil
}

// withMarks calls fn with a session that only reads the catalog.
func withMarks(ctx context.Context, t target, fn func(*snapshot) error) error {
	conn, err := pgx.Connect(ctx, t.url)
	if err != nil {
		return dbFailure(err)
	}
	s := &snapshot{conn: conn}
	defer s.close()
	if _, err := conn.Exec(ctx, sessionSettings); err != nil {
		return dbFailure(err)
	}
	// Read committed: the counts must be as new as the list of sessions.
	if s.tx, err = conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly}); err != nil {
		return dbFailure(err)
	}
	return fn(s)
}

// unused refuses a database that somebody is connected to and returns its
// marks. A session's counts are published before it leaves the list, so the
// marks hold everything that ended sessions wrote.
func unused(ctx context.Context, t target, schemas []string) (marks string, err error) {
	err = withMarks(ctx, t, func(s *snapshot) error {
		if err := s.noSessions(ctx); err != nil {
			return err
		}
		marks, err = s.marks(ctx, schemas)
		return err
	})
	return marks, err
}

// check refuses a database that was written to since j.marks were read, or
// that somebody is connected to now: what they wrote may not be counted yet.
func (j job) check(ctx context.Context) error {
	j.step("check")
	return withMarks(ctx, j.db, func(s *snapshot) error {
		used := s.noSessions(ctx)
		now, err := s.marks(ctx, j.schemas)
		if err != nil {
			return err
		}
		if now != j.marks {
			return failure{reason: ReasonChanged}
		}
		return used
	})
}

// marksAfter reads the marks of what a restore just loaded. Without them the
// restore is still good; only loading over it again needs an empty database.
func marksAfter(ctx context.Context, t target, schemas []string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	var marks string
	_ = withMarks(ctx, t, func(s *snapshot) (err error) {
		marks, err = s.marks(ctx, schemas)
		return err
	})
	return marks
}

// unusedTarget refuses schemas that hold anything, unless they are as marks
// says: then nobody touched them since a restore loaded them.
func (s *snapshot) unusedTarget(ctx context.Context, schemas []string, marks string) error {
	var empty bool
	err := s.tx.QueryRow(ctx, `
WITH ns AS (SELECT oid FROM pg_namespace WHERE nspname = ANY($1)),
obj AS (
  SELECT 'pg_class'::regclass AS classid, c.oid AS objid FROM pg_class c JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_proc'::regclass, p.oid FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT 'pg_type'::regclass, t.oid FROM pg_type t JOIN ns ON ns.oid = t.typnamespace
)
SELECT NOT EXISTS (SELECT 1 FROM obj WHERE NOT EXISTS (
  SELECT 1 FROM pg_depend d WHERE d.classid = obj.classid AND d.objid = obj.objid AND d.deptype IN ('e', 'i')))`, schemas).Scan(&empty)
	if err != nil {
		return dbFailure(err)
	}
	if empty {
		return nil
	}
	if marks != MarksEmpty {
		now, err := s.marks(ctx, schemas)
		if err != nil {
			return err
		}
		if now == marks {
			return nil
		}
	}
	return failure{reason: ReasonNotEmpty}
}
