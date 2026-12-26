package backup

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// execer is a connection or a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// simpleProtocol allows several statements in one call.
const simpleProtocol = pgx.QueryExecModeSimpleProtocol

func quoteName(name string) string { return pgx.Identifier{name}.Sanitize() }

func quoteNames(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quoteName(n)
	}
	return strings.Join(quoted, ", ")
}

// restoreLock is an advisory lock of the target database, held until the
// restore's transaction has ended on the server. Whoever takes it next sees
// the outcome.
const restoreLock = `SELECT pg_advisory_xact_lock(7239501862214530)`

// restore replaces the backup's schemas in the database with the backup, in
// one transaction that also takes a safety backup of what is replaced. It
// commits only when all of it was loaded and the row counts match.
func (j job) restore(ctx context.Context) (Result, error) {
	a, err := j.download(ctx)
	if err != nil {
		return Result{}, err
	}
	defer a.close()

	j.step("check")
	if holdsDeploybot(a.m.Tables) {
		return Result{}, failure{reason: ReasonDeploybot}
	}
	db, err := openTarget(ctx, j.db)
	if err != nil {
		return Result{}, err
	}
	defer db.close()
	// A name for the session of this run's own pg_dump. The server may still
	// be ending that session when the run looks for others.
	dumper := "deploybot-backup-" + rand.Text()
	j.db.env = append(slices.Clone(j.db.env), "PGAPPNAME="+dumper)
	db.dumper = dumper
	server, err := db.supported(ctx)
	if err != nil {
		return Result{}, err
	}
	if server/10000 < a.m.Server/10000 {
		return Result{}, failure{reason: ReasonOlder}
	}
	id, err := db.identity(ctx)
	if err != nil {
		return Result{}, err
	}
	replaced := a.m.replaced(id)
	if err := db.checkTarget(ctx, a.m, replaced); err != nil {
		return Result{}, err
	}
	old, err := db.schemaIDs(ctx, replaced)
	if err != nil {
		return Result{}, err
	}
	var present []string
	for _, s := range replaced {
		if old[s] != 0 {
			present = append(present, s)
		}
	}
	if err := db.lock(ctx, present); err != nil {
		return Result{}, err
	}
	if j.marks != "" {
		if err := db.unusedTarget(ctx, a.m.Schemas, j.marks); err != nil {
			return Result{}, err
		}
	}
	before, err := db.fingerprint(ctx, present)
	if err != nil {
		return Result{}, err
	}
	if err := db.rehearse(ctx, a.m, present); err != nil {
		return Result{}, err
	}

	safety, files, err := j.safetyBackup(ctx, db, server, present, old, id)
	if err != nil {
		return Result{}, err
	}

	j.step("replace")
	if err := db.noSessions(ctx); err != nil {
		return Result{}, err
	}
	// Again: a session that ended meanwhile has published its counts only now.
	if j.marks != "" {
		if err := db.unusedTarget(ctx, a.m.Schemas, j.marks); err != nil {
			return Result{}, err
		}
	}
	after, err := db.fingerprint(ctx, present)
	if err != nil {
		return Result{}, err
	}
	if after != before {
		return Result{}, failure{reason: ReasonChanged}
	}
	if err := db.allowViews(ctx, true); err != nil { // a materialized view reads them
		return Result{}, err
	}
	if err := db.drop(ctx, present); err != nil {
		return Result{}, err
	}
	defaults, err := db.clearDefaults(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := db.create(ctx, a.m); err != nil {
		return Result{}, err
	}
	j.step("load")
	if err := a.load(ctx, db.conn.PgConn(), j.tools(server)); err != nil {
		return Result{}, err
	}
	if err := db.run(ctx, defaults); err != nil {
		return Result{}, err
	}
	j.step("compare")
	if _, err := db.tx.Exec(ctx, sessionSettings); err != nil {
		return Result{}, dbFailure(err)
	}
	if err := db.allowViews(ctx, false); err != nil {
		return Result{}, err
	}
	if err := db.compare(ctx, a.m); err != nil {
		return Result{}, err
	}
	if err := db.run(ctx, []string{flushCounts}); err != nil {
		return Result{}, err
	}
	if ctx.Err() != nil {
		return Result{}, failure{reason: ReasonStopped}
	}
	j.step("commit")
	if err := j.commit(ctx, db, safety); err != nil {
		return Result{}, err
	}
	res := Result{Server: server, Manifest: &files.Manifest}
	if j.marks != "" {
		res.Marks = marksAfter(ctx, j.db, a.m.Schemas)
	}
	res.other(added(old))
	if len(present) > 0 {
		res.Dump = &safety.Dump
	}
	res.count(a.m.Tables)
	return res, nil
}

// safetyBackup backs up the schemas that are about to be replaced, uploads
// them and reads both files back. Its manifest is stored even when there is
// nothing to back up: it is what a settle run compares with.
func (j job) safetyBackup(ctx context.Context, db *snapshot, server int, present []string, old map[string]uint32, id string) (Manifest, Files, error) {
	fail := func(err error) (Manifest, Files, error) { return Manifest{}, Files{}, err }
	c := copied{m: Manifest{V: 1, TakenAt: time.Now().UTC().Truncate(time.Second), Server: server}}
	var err error
	if len(present) > 0 {
		if err := db.tx.QueryRow(ctx, `SELECT pg_export_snapshot()`).Scan(&db.id); err != nil {
			return fail(dbFailure(err))
		}
		if c, err = j.copy(ctx, db, server, present); err != nil {
			return fail(err)
		}
		defer c.file.Close()
	}
	c.m.Replaces, c.m.Database = old, id
	sealed, err := j.send(ctx, c)
	if err != nil {
		return fail(err)
	}
	j.step("verify")
	back, err := workFile()
	if err != nil {
		return fail(err)
	}
	defer back.Close()
	if err := j.storage.get(ctx, j.readBack.manifest, back, sealed.File); err != nil {
		return fail(err)
	}
	if len(present) > 0 {
		if err := j.storage.get(ctx, j.readBack.dump, back, c.m.Dump); err != nil {
			return fail(err)
		}
	}
	return c.m, Files{Dump: c.m.Dump, Manifest: sealed.File}, nil
}

// commitWait is how long a commit, or finding out what became of one, may
// take. It does not end with the run's time limit: from here on, stopping
// would only hide the outcome.
const commitWait = 2 * time.Minute

func (j job) commit(ctx context.Context, db *snapshot, safety Manifest) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitWait)
	defer cancel()
	err := db.tx.Commit(ctx)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrTxCommitRollback):
		return failure{reason: ReasonLoad}
	case refused(err):
		return loadFailure(err)
	}
	// The connection broke, so the commit may or may not have happened.
	for {
		restored, err := restoredSince(ctx, j.db, safety)
		if err == nil && restored {
			return nil
		}
		if err == nil {
			return failure{reason: ReasonConnect}
		}
		select {
		case <-ctx.Done():
			return failure{reason: ReasonUnknown}
		case <-time.After(j.storage.pause):
		}
	}
}

// refused reports whether the server answered a commit with an error that
// rolled it back. One that ended the session, or the whole server, says
// nothing about the commit.
func refused(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.SeverityUnlocalized == "ERROR" && !strings.HasPrefix(pg.Code, "57") && !strings.HasPrefix(pg.Code, "08")
}

// settle says whether a restore whose outcome was lost had been committed.
func (j job) settle(ctx context.Context) (Result, error) {
	j.step("download")
	doc, err := j.storage.getDoc(ctx, j.from.manifest)
	if err != nil {
		return Result{}, err
	}
	m, err := openManifest(doc, j.identity)
	if err != nil {
		return Result{}, err
	}
	if len(m.Replaces) == 0 {
		return Result{}, failure{reason: ReasonConfig}
	}
	j.step("check")
	restored, err := restoredSince(ctx, j.db, m)
	if err != nil {
		return Result{}, err
	}
	res := Result{Restored: &restored, Manifest: &doc.File, Server: m.Server}
	res.other(added(m.Replaces))
	if len(m.Schemas) > 0 {
		res.Dump = &m.Dump
	}
	return res, nil
}

// restoredSince reports whether the schemas were replaced since they had the
// ids in the safety manifest m. It waits for a restore that is still ending on
// the server. Another database than the one m is of cannot tell.
func restoredSince(ctx context.Context, t target, m Manifest) (bool, error) {
	db, err := openTarget(ctx, t)
	if err != nil {
		return false, err
	}
	defer db.close()
	id, err := db.identity(ctx)
	if err != nil {
		return false, err
	}
	if id != "" && m.Database != "" && id != m.Database {
		return false, failure{reason: ReasonUnknown}
	}
	old := m.Replaces
	names := make([]string, 0, len(old))
	for s := range old {
		names = append(names, s)
	}
	now, err := db.schemaIDs(ctx, names)
	if err != nil {
		return false, err
	}
	for s, id := range old {
		if now[s] != id {
			return true, nil
		}
	}
	return false, nil
}

// openTarget connects to a database that is to be changed and opens the
// transaction. It holds restoreLock.
func openTarget(ctx context.Context, t target) (*snapshot, error) {
	conn, err := pgx.Connect(ctx, t.url)
	if err != nil {
		return nil, dbFailure(err)
	}
	s := &snapshot{conn: conn}
	err = func() error {
		if _, err := conn.Exec(ctx, sessionSettings); err != nil {
			return err
		}
		// Read committed: each check must see what others did meanwhile.
		if s.tx, err = conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadWrite}); err != nil {
			return err
		}
		_, err := s.tx.Exec(ctx, restoreLock)
		return err
	}()
	if err != nil {
		s.close()
		return nil, dbFailure(err)
	}
	return s, nil
}

// holdsDeploybot recognizes Deploybot's own database. Restoring it would
// replace what this service runs on, or show every organization's data
// elsewhere.
func holdsDeploybot(tables []Table) bool {
	has := func(name string) bool {
		return slices.ContainsFunc(tables, func(t Table) bool { return t.Schema == "app" && t.Name == name })
	}
	return has("instance") && has("database_runs")
}

// replaced is the schemas that a restore of m replaces in a database: its own
// and, when m is that database's safety backup, those that did not exist when
// it was made. Without the second, undoing a restore would leave behind what
// that restore added.
func (m Manifest) replaced(database string) []string {
	out := slices.Clone(m.Schemas)
	if database != "" && m.Database == database {
		out = append(out, added(m.Replaces)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// added is the schemas in ids that did not exist.
func added(ids map[string]uint32) []string {
	var out []string
	for s, id := range ids {
		if id == 0 {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

// identity tells a database from every other one, also on another server. It
// is empty where the user may not read it.
func (s *snapshot) identity(ctx context.Context) (string, error) {
	var allowed bool
	if err := s.tx.QueryRow(ctx, `SELECT has_function_privilege('pg_control_system()', 'EXECUTE')`).Scan(&allowed); err != nil {
		return "", dbFailure(err)
	}
	if !allowed {
		return "", nil
	}
	var id string
	if err := s.tx.QueryRow(ctx, `SELECT format('%s/%s', c.system_identifier, d.oid) FROM pg_control_system() c, pg_database d WHERE d.datname = current_database()`).Scan(&id); err != nil {
		return "", dbFailure(err)
	}
	return id, nil
}

// checkTarget refuses a database that cannot take the backup.
func (s *snapshot) checkTarget(ctx context.Context, m Manifest, replaced []string) error {
	own, err := s.tables(ctx, []string{"app"})
	if err != nil {
		return err
	}
	if holdsDeploybot(own) {
		return failure{reason: ReasonDeploybot}
	}
	if err := s.noSessions(ctx); err != nil {
		return err
	}
	var may bool
	if err := s.tx.QueryRow(ctx, `SELECT has_database_privilege(current_database(), 'CREATE')`).Scan(&may); err != nil {
		return dbFailure(err)
	}
	if !may {
		return failure{reason: ReasonPermission}
	}
	owners, err := s.names(ctx, foreignOwners, replaced)
	if err != nil {
		return err
	}
	if len(owners) > 0 {
		return failure{reason: ReasonOwner, names: owners}
	}
	missing, err := s.names(ctx, `SELECT r FROM unnest($1::text[]) r WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) ORDER BY 1`, m.Roles)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return failure{reason: ReasonRole, names: missing}
	}
	return nil
}

// noSessions refuses a database that somebody else is connected to, or that
// has a prepared transaction: that one has no session, and its writes appear
// when it is committed. Another user's session shows only that it is there,
// which is enough. The run's own pg_dump is nobody else: it has ended by the
// time this looks, and it only read.
func (s *snapshot) noSessions(ctx context.Context) error {
	// A transaction keeps the first list it read.
	if _, err := s.tx.Exec(ctx, `SELECT pg_stat_clear_snapshot()`); err != nil {
		return dbFailure(err)
	}
	own := []string{}
	if s.dumper != "" {
		own = append(own, s.dumper)
	}
	// Only this run's random name is left out; a session without a name counts.
	users, err := s.names(ctx, `
SELECT DISTINCT a.usename FROM pg_stat_activity a JOIN pg_database d ON d.oid = a.datid
WHERE d.datname = current_database() AND a.pid <> pg_backend_pid() AND a.usename IS NOT NULL AND coalesce(a.application_name, '') <> ALL($1::text[]) ORDER BY 1`, own)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return failure{reason: ReasonInUse, names: users}
	}
	// After the sessions: one of them may have prepared it and left.
	owners, err := s.names(ctx, `
SELECT DISTINCT owner FROM pg_prepared_xacts WHERE database = current_database() AND cardinality($1::text[]) = 0 ORDER BY 1`, []string{})
	if err != nil {
		return err
	}
	if len(owners) > 0 {
		return failure{reason: ReasonPrepared, names: owners}
	}
	return nil
}

// foreignOwners names the owners, other than the user, of what is in the
// schemas. An extension's objects are left out, because they are made again,
// and so is what Postgres made for another object: the functions of a range
// type belong to its own superuser. The
// public schema belongs to whoever owns the database.
const foreignOwners = `
WITH ns AS (SELECT oid, nspname, nspowner FROM pg_namespace WHERE nspname = ANY($1)),
obj AS (
  SELECT 'pg_namespace'::regclass AS classid, oid AS objid,
    CASE WHEN nspowner = 'pg_database_owner'::regrole AND pg_has_role('pg_database_owner', 'USAGE') THEN (SELECT oid FROM pg_roles WHERE rolname = current_user) ELSE nspowner END AS owner FROM ns
  UNION ALL SELECT 'pg_class'::regclass, c.oid, c.relowner FROM pg_class c JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_proc'::regclass, p.oid, p.proowner FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT 'pg_type'::regclass, t.oid, t.typowner FROM pg_type t JOIN ns ON ns.oid = t.typnamespace WHERE t.typelem = 0 AND t.typrelid = 0
  UNION ALL SELECT 'pg_operator'::regclass, o.oid, o.oprowner FROM pg_operator o JOIN ns ON ns.oid = o.oprnamespace
  UNION ALL SELECT 'pg_opclass'::regclass, o.oid, o.opcowner FROM pg_opclass o JOIN ns ON ns.oid = o.opcnamespace
  UNION ALL SELECT 'pg_opfamily'::regclass, o.oid, o.opfowner FROM pg_opfamily o JOIN ns ON ns.oid = o.opfnamespace
  UNION ALL SELECT 'pg_collation'::regclass, o.oid, o.collowner FROM pg_collation o JOIN ns ON ns.oid = o.collnamespace
  UNION ALL SELECT 'pg_conversion'::regclass, o.oid, o.conowner FROM pg_conversion o JOIN ns ON ns.oid = o.connamespace
  UNION ALL SELECT 'pg_ts_dict'::regclass, o.oid, o.dictowner FROM pg_ts_dict o JOIN ns ON ns.oid = o.dictnamespace
  UNION ALL SELECT 'pg_ts_config'::regclass, o.oid, o.cfgowner FROM pg_ts_config o JOIN ns ON ns.oid = o.cfgnamespace
  UNION ALL SELECT 'pg_statistic_ext'::regclass, o.oid, o.stxowner FROM pg_statistic_ext o JOIN ns ON ns.oid = o.stxnamespace
)
SELECT DISTINCT r.rolname FROM obj JOIN pg_roles r ON r.oid = obj.owner
WHERE r.rolname <> current_user
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = obj.classid AND d.objid = obj.objid AND d.deptype IN ('e', 'i'))
ORDER BY 1`

// schemaIDs returns each schema's object id, 0 for one that does not exist.
func (s *snapshot) schemaIDs(ctx context.Context, schemas []string) (map[string]uint32, error) {
	ids := map[string]uint32{}
	for _, n := range schemas {
		var id uint32
		err := s.tx.QueryRow(ctx, `SELECT coalesce((SELECT oid FROM pg_namespace WHERE nspname = $1), 0)`, n).Scan(&id)
		if err != nil {
			return nil, dbFailure(err)
		}
		ids[n] = id
	}
	return ids, nil
}

// lock keeps every writer out of the schemas' tables until the end. pg_dump
// can still read them.
func (s *snapshot) lock(ctx context.Context, schemas []string) error {
	if len(schemas) == 0 {
		return nil
	}
	if err := s.checkSchemas(ctx, schemas); err != nil {
		return err
	}
	rows, err := s.tx.Query(ctx, `
SELECT format('%I.%I', n.nspname, c.relname) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = ANY($1) AND c.relkind IN ('r', 'p')
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY 1`, schemas)
	if err != nil {
		return dbFailure(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return dbFailure(err)
	}
	if len(names) == 0 {
		return nil
	}
	if _, err := s.tx.Exec(ctx, `LOCK TABLE ONLY `+strings.Join(names, ", ONLY ")+` IN SHARE MODE`); err != nil {
		return dbFailure(err)
	}
	return nil
}

// fingerprint changes when anybody adds, alters or drops something in the
// schemas. The locks do not stop that for what is not a table. Comments,
// grants on columns and default privileges are not looked at.
func (s *snapshot) fingerprint(ctx context.Context, schemas []string) (string, error) {
	var sum string
	err := s.tx.QueryRow(ctx, `
WITH ns AS (SELECT oid FROM pg_namespace WHERE nspname = ANY($1)),
rel AS (SELECT c.oid, c.xmin FROM pg_class c JOIN ns ON ns.oid = c.relnamespace),
typ AS (SELECT t.oid, t.xmin FROM pg_type t JOIN ns ON ns.oid = t.typnamespace),
obj AS (
  SELECT 'namespace' AS k, n.oid, 0 AS sub, n.xmin FROM pg_namespace n JOIN ns ON ns.oid = n.oid
  UNION ALL SELECT 'class', oid, 0, xmin FROM rel
  UNION ALL SELECT 'attribute', a.attrelid, a.attnum, a.xmin FROM pg_attribute a JOIN rel ON rel.oid = a.attrelid
  UNION ALL SELECT 'attrdef', a.oid, 0, a.xmin FROM pg_attrdef a JOIN rel ON rel.oid = a.adrelid
  UNION ALL SELECT 'index', i.indexrelid, 0, i.xmin FROM pg_index i JOIN rel ON rel.oid = i.indexrelid
  UNION ALL SELECT 'sequence', s.seqrelid, 0, s.xmin FROM pg_sequence s JOIN rel ON rel.oid = s.seqrelid
  UNION ALL SELECT 'trigger', t.oid, 0, t.xmin FROM pg_trigger t JOIN rel ON rel.oid = t.tgrelid
  UNION ALL SELECT 'rewrite', r.oid, 0, r.xmin FROM pg_rewrite r JOIN rel ON rel.oid = r.ev_class
  UNION ALL SELECT 'policy', p.oid, 0, p.xmin FROM pg_policy p JOIN rel ON rel.oid = p.polrelid
  UNION ALL SELECT 'constraint', c.oid, 0, c.xmin FROM pg_constraint c JOIN ns ON ns.oid = c.connamespace
  UNION ALL SELECT 'type', oid, 0, xmin FROM typ
  UNION ALL SELECT 'enum', e.oid, 0, e.xmin FROM pg_enum e JOIN typ ON typ.oid = e.enumtypid
  UNION ALL SELECT 'proc', p.oid, 0, p.xmin FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT 'operator', o.oid, 0, o.xmin FROM pg_operator o JOIN ns ON ns.oid = o.oprnamespace
  UNION ALL SELECT 'opclass', o.oid, 0, o.xmin FROM pg_opclass o JOIN ns ON ns.oid = o.opcnamespace
  UNION ALL SELECT 'opfamily', o.oid, 0, o.xmin FROM pg_opfamily o JOIN ns ON ns.oid = o.opfnamespace
  UNION ALL SELECT 'collation', o.oid, 0, o.xmin FROM pg_collation o JOIN ns ON ns.oid = o.collnamespace
  UNION ALL SELECT 'conversion', o.oid, 0, o.xmin FROM pg_conversion o JOIN ns ON ns.oid = o.connamespace
  UNION ALL SELECT 'statistic', o.oid, 0, o.xmin FROM pg_statistic_ext o JOIN ns ON ns.oid = o.stxnamespace
  UNION ALL SELECT 'ts_parser', o.oid, 0, o.xmin FROM pg_ts_parser o JOIN ns ON ns.oid = o.prsnamespace
  UNION ALL SELECT 'ts_template', o.oid, 0, o.xmin FROM pg_ts_template o JOIN ns ON ns.oid = o.tmplnamespace
  UNION ALL SELECT 'ts_dict', o.oid, 0, o.xmin FROM pg_ts_dict o JOIN ns ON ns.oid = o.dictnamespace
  UNION ALL SELECT 'ts_config', o.oid, 0, o.xmin FROM pg_ts_config o JOIN ns ON ns.oid = o.cfgnamespace
)
SELECT coalesce(encode(sha256(convert_to(string_agg(format('%s:%s:%s:%s', k, oid, sub, xmin), ',' ORDER BY k, oid, sub), 'UTF8')), 'hex'), '') FROM obj`, schemas).Scan(&sum)
	if err != nil {
		return "", dbFailure(err)
	}
	return sum, nil
}

// outside counts what is not in the schemas. Dropping them must not change it.
// pg_toast holds a part of every table, so it goes with them. The catalogs in
// free hold what has no schema: no dump of schemas contains it. What belongs
// to an extension is made again with it, and what belongs to an object, such
// as the cast of a range type, with that.
const outside = `
WITH ns AS (SELECT oid FROM pg_namespace WHERE nspname = ANY($1) OR nspname = 'pg_toast'),
cls AS (SELECT oid FROM pg_class WHERE relnamespace NOT IN (SELECT oid FROM ns)),
typ AS (SELECT oid FROM pg_type WHERE typnamespace NOT IN (SELECT oid FROM ns)),
free AS (
  SELECT 'pg_cast'::regclass AS classid, oid AS objid FROM pg_cast
  UNION ALL SELECT 'pg_transform'::regclass, oid FROM pg_transform
  UNION ALL SELECT 'pg_language'::regclass, oid FROM pg_language
  UNION ALL SELECT 'pg_am'::regclass, oid FROM pg_am
  UNION ALL SELECT 'pg_foreign_data_wrapper'::regclass, oid FROM pg_foreign_data_wrapper
  UNION ALL SELECT 'pg_foreign_server'::regclass, oid FROM pg_foreign_server
  UNION ALL SELECT 'pg_user_mapping'::regclass, umid FROM pg_user_mappings
  UNION ALL SELECT 'pg_event_trigger'::regclass, oid FROM pg_event_trigger
)
SELECT ARRAY[
  (SELECT count(*) FROM cls),
  (SELECT count(*) FROM pg_attribute a JOIN cls ON cls.oid = a.attrelid WHERE NOT a.attisdropped),
  (SELECT count(*) FROM pg_attrdef a JOIN cls ON cls.oid = a.adrelid),
  (SELECT count(*) FROM pg_constraint WHERE connamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_trigger t JOIN cls ON cls.oid = t.tgrelid),
  (SELECT count(*) FROM pg_rewrite r JOIN cls ON cls.oid = r.ev_class),
  (SELECT count(*) FROM pg_policy p JOIN cls ON cls.oid = p.polrelid),
  (SELECT count(*) FROM pg_proc WHERE pronamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM typ),
  (SELECT count(*) FROM pg_operator WHERE oprnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_opclass WHERE opcnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_opfamily WHERE opfnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_ts_config WHERE cfgnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_ts_dict WHERE dictnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_statistic_ext WHERE stxnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM pg_extension WHERE extnamespace NOT IN (SELECT oid FROM ns)),
  (SELECT count(*) FROM free WHERE NOT EXISTS (
    SELECT 1 FROM pg_depend d WHERE d.classid = free.classid AND d.objid = free.objid AND d.deptype IN ('e', 'i'))),
  (SELECT count(*) FROM pg_publication_rel), (SELECT count(*) FROM pg_publication_namespace)
]`

// rehearse drops the schemas and creates the empty new ones, then takes both
// back. It finds what cannot be done, and what else the drop would remove,
// before anything is changed.
func (s *snapshot) rehearse(ctx context.Context, m Manifest, present []string) error {
	var before, after []int64
	if _, err := s.tx.Exec(ctx, `SAVEPOINT rehearsal`); err != nil {
		return dbFailure(err)
	}
	if err := s.tx.QueryRow(ctx, outside, present).Scan(&before); err != nil {
		return dbFailure(err)
	}
	if err := s.drop(ctx, present); err != nil {
		return err
	}
	if err := s.tx.QueryRow(ctx, outside, present).Scan(&after); err != nil {
		return dbFailure(err)
	}
	if !slices.Equal(before, after) {
		return failure{reason: ReasonDependents}
	}
	if err := s.create(ctx, m); err != nil {
		return err
	}
	// Released too: a snapshot cannot be exported inside a savepoint.
	if _, err := s.tx.Exec(ctx, `ROLLBACK TO SAVEPOINT rehearsal; RELEASE SAVEPOINT rehearsal`, simpleProtocol); err != nil {
		return dbFailure(err)
	}
	return nil
}

func (s *snapshot) drop(ctx context.Context, schemas []string) error {
	if len(schemas) == 0 {
		return nil
	}
	if _, err := s.tx.Exec(ctx, `DROP SCHEMA `+quoteNames(schemas)+` CASCADE`); err != nil {
		return dbFailure(err)
	}
	return nil
}

// clearDefaults takes the user's own default privileges for the whole
// database out of effect and returns the statements that bring them back.
// Otherwise the new objects would get them, and the dump, which says what
// differs from Postgres's own defaults, would not take them away.
func (s *snapshot) clearDefaults(ctx context.Context) (restore []string, err error) {
	rows, err := s.tx.Query(ctx, `
WITH kinds (code, usual, word) AS (VALUES ('r', 'r', 'TABLES'), ('S', 's', 'SEQUENCES'), ('f', 'f', 'FUNCTIONS'), ('T', 'T', 'TYPES'), ('n', 'n', 'SCHEMAS')),
mine AS (
  SELECT k.word, f.defaclacl AS acl, acldefault(k.usual::"char", f.defaclrole) AS usual
  FROM pg_default_acl f JOIN kinds k ON k.code = f.defaclobjtype::text
  WHERE f.defaclnamespace = 0 AND f.defaclrole = (SELECT oid FROM pg_roles WHERE rolname = current_user)
),
diff AS (
  SELECT word, true AS added, x.* FROM mine, LATERAL (SELECT * FROM aclexplode(acl) EXCEPT SELECT * FROM aclexplode(usual)) x
  UNION ALL SELECT word, false, x.* FROM mine, LATERAL (SELECT * FROM aclexplode(usual) EXCEPT SELECT * FROM aclexplode(acl)) x
),
named AS (
  SELECT added, format('%s ON %s', privilege_type, word) AS what, is_grantable,
    CASE grantee WHEN 0 THEN 'PUBLIC' ELSE quote_ident(pg_get_userbyid(grantee)) END AS who
  FROM diff
)
SELECT added,
  format('ALTER DEFAULT PRIVILEGES GRANT %s TO %s%s', what, who, CASE WHEN is_grantable THEN ' WITH GRANT OPTION' ELSE '' END),
  format('ALTER DEFAULT PRIVILEGES REVOKE %s FROM %s', what, who)
FROM named ORDER BY added, 2`)
	if err != nil {
		return nil, dbFailure(err)
	}
	type change struct {
		Added         bool
		Grant, Revoke string
	}
	changes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[change])
	if err != nil {
		return nil, dbFailure(err)
	}
	// Revokes come first both ways: a revoke also takes the grant that
	// differs only in its grant option.
	var clear, grants []string
	for _, c := range changes {
		if c.Added {
			clear, grants = append(clear, c.Revoke), append(grants, c.Grant)
		}
	}
	for _, c := range changes {
		if !c.Added {
			clear, restore = append(clear, c.Grant), append(restore, c.Revoke)
		}
	}
	return append(restore, grants...), s.run(ctx, clear)
}

func (s *snapshot) run(ctx context.Context, statements []string) error {
	for _, sql := range statements {
		if _, err := s.tx.Exec(ctx, sql); err != nil {
			return dbFailure(err)
		}
	}
	return nil
}

// create makes the backup's schemas, empty, and its extensions.
func (s *snapshot) create(ctx context.Context, m Manifest) error {
	for _, n := range m.Schemas {
		sql := `CREATE SCHEMA ` + quoteName(n)
		if n == "public" {
			// As a new database has it. The dump holds only what differs.
			sql += `; GRANT USAGE ON SCHEMA public TO PUBLIC`
			var owns bool
			if err := s.tx.QueryRow(ctx, `SELECT pg_has_role('pg_database_owner', 'USAGE')`).Scan(&owns); err != nil {
				return dbFailure(err)
			}
			if owns {
				sql += `; ALTER SCHEMA public OWNER TO pg_database_owner`
			}
		}
		if _, err := s.tx.Exec(ctx, sql, simpleProtocol); err != nil {
			return dbFailure(err)
		}
	}
	return createExtensions(ctx, s.tx, m)
}
