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
// was rolled back, with every step of a sequence, and with every object that
// fingerprint sees made, altered or dropped. A TRUNCATE alters the table.
// Reading, VACUUM and ANALYZE change nothing. Counts that a crash of the server
// or a pg_stat_reset() set back look like a write, because both change the
// time of the last reset.
func (s *snapshot) marks(ctx context.Context, schemas []string) (string, error) {
	if err := s.counted(ctx); err != nil {
		return "", err
	}
	objects, err := s.fingerprint(ctx, schemas)
	if err != nil {
		return "", err
	}
	var sum string
	err = s.tx.QueryRow(ctx, `
SELECT encode(sha256(convert_to(concat_ws('/', $2::text,
  (SELECT 'server ' || extract(epoch FROM stats_reset) FROM pg_stat_bgwriter),
  (SELECT 'database ' || extract(epoch FROM stats_reset) FROM pg_stat_database WHERE datname = current_database()),
  string_agg(format('%s:%s:%s:%s:%s', c.oid, pg_stat_get_tuples_inserted(c.oid), pg_stat_get_tuples_updated(c.oid), pg_stat_get_tuples_deleted(c.oid),
    CASE WHEN c.relkind = 'S' THEN pg_sequence_last_value(c.oid) END), ',' ORDER BY c.oid)), 'UTF8')), 'hex')
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = ANY($1) AND c.relkind IN ('r', 'm', 'S')`, schemas, objects).Scan(&sum)
	if err != nil {
		return "", dbFailure(err)
	}
	return sum, nil
}

// counted refuses a database where Postgres does not count writes, for
// everybody or for some user. A superuser who turned it off in their own
// session cannot be seen.
func (s *snapshot) counted(ctx context.Context) error {
	var on bool
	err := s.tx.QueryRow(ctx, `
SELECT current_setting('track_counts')::bool AND NOT EXISTS (
  SELECT 1 FROM pg_db_role_setting r, unnest(r.setconfig) c
  WHERE (r.setdatabase = 0 OR r.setdatabase = (SELECT oid FROM pg_database WHERE datname = current_database()))
    AND CASE WHEN c LIKE 'track\_counts=%' THEN NOT split_part(c, '=', 2)::bool END)`).Scan(&on)
	if err != nil {
		return dbFailure(err)
	}
	if !on {
		return failure{reason: ReasonUncounted}
	}
	return nil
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
// says: then nobody touched them since a restore loaded them. An extension and
// default privileges are settings of a schema, not something in it.
func (s *snapshot) unusedTarget(ctx context.Context, schemas []string, marks string) error {
	var empty bool
	err := s.tx.QueryRow(ctx, `
SELECT NOT EXISTS (
  SELECT 1 FROM pg_depend o JOIN pg_namespace n ON n.oid = o.refobjid
  WHERE o.refclassid = 'pg_namespace'::regclass AND n.nspname = ANY($1)
    AND o.classid NOT IN ('pg_extension'::regclass, 'pg_default_acl'::regclass)
    AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = o.classid AND d.objid = o.objid AND d.deptype = 'e'))`, schemas).Scan(&empty)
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
