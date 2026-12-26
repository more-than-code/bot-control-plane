package backup

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// failure is a run error the result line can name.
type failure struct {
	reason Reason
	code   string
	names  []string
}

func (f failure) Error() string { return strings.TrimSpace(string(f.reason) + " " + f.code) }

// target is one database, as the pieces pgx and the Postgres programs need.
// The programs get them as environment variables, never as arguments, which
// every user of the host could read.
type target struct {
	url string
	env []string
}

// fileSettings are URL settings that name a file, which the container lacks.
var fileSettings = []string{"sslcert", "sslkey", "sslcrl", "sslcrldir", "passfile", "service", "servicefile"}

// passedSettings are URL settings handed on; settings of other tools (such as
// Prisma's schema or pgbouncer) are dropped.
var passedSettings = map[string]string{
	"sslmode":         "PGSSLMODE",
	"connect_timeout": "PGCONNECT_TIMEOUT",
	"options":         "PGOPTIONS",
}

func parseTarget(raw string) (target, error) {
	bad := failure{reason: ReasonURL}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil {
		return target{}, bad
	}
	host, user, db := u.Hostname(), u.User.Username(), strings.TrimPrefix(u.Path, "/")
	if host == "" || strings.Contains(u.Host, ",") || user == "" || db == "" {
		return target{}, bad
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	password, _ := u.User.Password()
	env := []string{"PGHOST=" + host, "PGPORT=" + port, "PGUSER=" + user, "PGPASSWORD=" + password, "PGDATABASE=" + db}
	in, out := u.Query(), url.Values{}
	for _, name := range fileSettings {
		if in.Has(name) {
			return target{}, bad
		}
	}
	// The programs trust the image's CAs only when told to, and libpq allows
	// that only with verify-full. pgx uses them by itself.
	mode, root := in.Get("sslmode"), in.Get("sslrootcert")
	if mode == "" && root == "system" {
		mode = "verify-full"
		in.Set("sslmode", mode)
	}
	if mode == "verify-ca" || root != "" && (root != "system" || mode != "verify-full") {
		return target{}, bad
	}
	if mode == "verify-full" {
		env = append(env, "PGSSLROOTCERT=system")
	}
	for name, envName := range passedSettings {
		if v := in.Get(name); v != "" {
			out.Set(name, v)
			env = append(env, envName+"="+v)
		}
	}
	if !out.Has("connect_timeout") {
		out.Set("connect_timeout", "15")
		env = append(env, "PGCONNECT_TIMEOUT=15")
	}
	for _, kv := range env {
		if strings.ContainsRune(kv, 0) {
			return target{}, bad
		}
	}
	clean := url.URL{Scheme: "postgres", User: u.User, Host: net.JoinHostPort(host, port), Path: "/" + db, RawQuery: out.Encode()}
	return target{url: clean.String(), env: env}, nil
}

// dbFailure names a pgx error without its message.
func dbFailure(err error) error {
	var f failure
	if errors.As(err, &f) {
		return f
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return failure{reason: ReasonConnect}
	}
	reason := ReasonDatabase
	switch {
	case strings.HasPrefix(pg.Code, "28"):
		reason = ReasonLogin
	case pg.Code == "3D000", strings.HasPrefix(pg.Code, "57P"): // no such database; shut down or ended by an administrator
		reason = ReasonConnect
	case pg.Code == "55P03":
		reason = ReasonLocked
	case pg.Code == "42501" && strings.Contains(pg.Message, "row-level security"):
		reason = ReasonRowSecurity
	case pg.Code == "42501":
		reason = ReasonPermission
	}
	return failure{reason: reason, code: pg.Code}
}

// snapshot is an open transaction whose snapshot pg_dump shares: a backup's
// is read-only, a restore's holds the locks.
type snapshot struct {
	conn   *pgx.Conn
	tx     pgx.Tx
	id     string
	dumper string // a restore's: the application name of its own pg_dump
}

// With row_security off, a policy that would hide rows is an error, not a
// silently smaller count. pg_dump does the same.
// The keepalives let the server end a session, and its locks, a few minutes
// after the host of this program is gone.
const sessionSettings = `SELECT set_config('row_security', 'off', false), set_config('lock_timeout', '60s', false),
	set_config('statement_timeout', '0', false), set_config('idle_in_transaction_session_timeout', '0', false),
	set_config('tcp_keepalives_idle', '60', false), set_config('tcp_keepalives_interval', '10', false), set_config('tcp_keepalives_count', '6', false),
	set_config('search_path', 'pg_catalog', false)`

// openSnapshot connects and opens the snapshot. The caller closes it.
func openSnapshot(ctx context.Context, t target) (*snapshot, error) {
	conn, err := pgx.Connect(ctx, t.url)
	if err != nil {
		return nil, dbFailure(err)
	}
	s := &snapshot{conn: conn}
	err = func() error {
		if _, err := conn.Exec(ctx, sessionSettings); err != nil {
			return err
		}
		if s.tx, err = conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}); err != nil {
			return err
		}
		return s.tx.QueryRow(ctx, `SELECT pg_export_snapshot()`).Scan(&s.id)
	}()
	if err != nil {
		s.close()
		return nil, dbFailure(err)
	}
	return s, nil
}

func (s *snapshot) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.conn.Close(ctx)
}

// server reads server_version_num.
func (s *snapshot) server(ctx context.Context) (int, error) {
	var text string
	if err := s.tx.QueryRow(ctx, `SELECT current_setting('server_version_num')`).Scan(&text); err != nil {
		return 0, dbFailure(err)
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, failure{reason: ReasonVersion}
	}
	return n, nil
}

// supported reads the server's version, refuses one the image has no programs
// for, and hardens the session.
func (s *snapshot) supported(ctx context.Context) (int, error) {
	server, err := s.server(ctx)
	if err != nil {
		return 0, err
	}
	if !slices.Contains(majors, server/10000) {
		return 0, failure{reason: ReasonVersion, code: strconv.Itoa(server / 10000)}
	}
	return server, s.harden(ctx)
}

// harden sets what only the supported versions have; the caller has checked
// the version. Without the first setting, the owner of a table could swap it
// for a view between listing and counting, and the count would run the view's
// functions as the backup's user. pg_dump protects itself the same way.
func (s *snapshot) harden(ctx context.Context) error {
	if _, err := s.tx.Exec(ctx, `SELECT set_config('transaction_timeout', '0', false)`); err != nil {
		return dbFailure(err)
	}
	return s.allowViews(ctx, false)
}

func (s *snapshot) allowViews(ctx context.Context, yes bool) error {
	kinds := "view, foreign-table"
	if yes {
		kinds = ""
	}
	if _, err := s.tx.Exec(ctx, `SELECT set_config('restrict_nonsystem_relation_kind', $1, false)`, kinds); err != nil {
		return dbFailure(err)
	}
	return nil
}

// checkSchemas refuses a missing schema and one that holds a hypertable.
func (s *snapshot) checkSchemas(ctx context.Context, schemas []string) error {
	var have int
	if err := s.tx.QueryRow(ctx, `SELECT count(*) FROM pg_namespace WHERE nspname = ANY($1)`, schemas).Scan(&have); err != nil {
		return dbFailure(err)
	}
	if have != len(schemas) {
		return failure{reason: ReasonSchemaMissing}
	}
	// The extension, not a schema of that name: anyone may create one. Its
	// own table, not its view: harden refuses every view.
	var timescale, hyper bool
	if err := s.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')`).Scan(&timescale); err != nil {
		return dbFailure(err)
	}
	if !timescale {
		return nil
	}
	if err := s.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM _timescaledb_catalog.hypertable WHERE schema_name = ANY($1))`, schemas).Scan(&hyper); err != nil {
		return dbFailure(err)
	}
	if hyper {
		return failure{reason: ReasonHypertable}
	}
	return nil
}

// ownTables lists tables that hold rows of their own and belong to no extension.
const ownTables = `
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'r' AND c.relpersistence <> 't'
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')`

// tables lists the schemas' tables, not counted yet.
func (s *snapshot) tables(ctx context.Context, schemas []string) ([]Table, error) {
	rows, err := s.tx.Query(ctx, `SELECT n.nspname, c.relname `+ownTables+` AND n.nspname = ANY($1) ORDER BY 1, 2`, schemas)
	if err != nil {
		return nil, dbFailure(err)
	}
	tables, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Table, error) {
		var t Table
		err := r.Scan(&t.Schema, &t.Name)
		return t, err
	})
	if err != nil {
		return nil, dbFailure(err)
	}
	return tables, nil
}

// countRows counts every table in the snapshot. A count over limit is skipped.
func (s *snapshot) countRows(ctx context.Context, schemas []string, limit time.Duration) ([]Table, error) {
	tables, err := s.tables(ctx, schemas)
	if err != nil {
		return nil, err
	}
	for i := range tables {
		if tables[i].Rows, err = s.countTable(ctx, tables[i], limit); err != nil {
			return nil, dbFailure(err)
		}
	}
	return tables, nil
}

// countTable returns nil when the count passed limit; 0 is no limit. The savepoint keeps the
// snapshot usable after that.
func (s *snapshot) countTable(ctx context.Context, t Table, limit time.Duration) (*int64, error) {
	sp, err := s.tx.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sp.Rollback(ctx) }()
	if _, err := sp.Exec(ctx, `SELECT set_config('statement_timeout', $1, true)`, strconv.FormatInt(limit.Milliseconds(), 10)); err != nil {
		return nil, err
	}
	var n int64
	err = sp.QueryRow(ctx, `SELECT count(*) FROM ONLY `+pgx.Identifier{t.Schema, t.Name}.Sanitize()).Scan(&n)
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "57014" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// otherSchemas names the schemas that hold tables and are not backed up.
func (s *snapshot) otherSchemas(ctx context.Context, schemas []string) ([]string, error) {
	names, err := s.names(ctx, `SELECT DISTINCT n.nspname `+ownTables+`
  AND n.nspname <> ALL($1) AND n.nspname <> 'information_schema' AND n.nspname NOT LIKE 'pg\_%' ORDER BY 1`, schemas)
	return names, err
}

// largeObjects counts the database's large objects. They belong to no schema,
// so a dump of schemas leaves them out.
func (s *snapshot) largeObjects(ctx context.Context) (int, error) {
	var n int
	if err := s.tx.QueryRow(ctx, `SELECT count(*) FROM pg_largeobject_metadata`).Scan(&n); err != nil {
		return 0, dbFailure(err)
	}
	return n, nil
}

// extensions lists what is installed and what these schemas depend on.
func (s *snapshot) extensions(ctx context.Context, schemas []string) ([]Extension, error) {
	rows, err := s.tx.Query(ctx, `
WITH ns AS (SELECT oid FROM pg_namespace WHERE nspname = ANY($1)),
obj AS (
  SELECT 'pg_class'::regclass AS classid, c.oid AS objid FROM pg_class c JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_proc'::regclass, p.oid FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT 'pg_type'::regclass, t.oid FROM pg_type t JOIN ns ON ns.oid = t.typnamespace
  UNION ALL SELECT 'pg_operator'::regclass, o.oid FROM pg_operator o JOIN ns ON ns.oid = o.oprnamespace
  UNION ALL SELECT 'pg_constraint'::regclass, x.oid FROM pg_constraint x JOIN ns ON ns.oid = x.connamespace
  UNION ALL SELECT 'pg_attrdef'::regclass, a.oid FROM pg_attrdef a JOIN pg_class c ON c.oid = a.adrelid JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_rewrite'::regclass, r.oid FROM pg_rewrite r JOIN pg_class c ON c.oid = r.ev_class JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_trigger'::regclass, g.oid FROM pg_trigger g JOIN pg_class c ON c.oid = g.tgrelid JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT 'pg_policy'::regclass, y.oid FROM pg_policy y JOIN pg_class c ON c.oid = y.polrelid JOIN ns ON ns.oid = c.relnamespace
),
needed AS (
  SELECT DISTINCT m.refobjid AS ext
  FROM obj
  JOIN pg_depend d ON d.classid = obj.classid AND d.objid = obj.objid
  JOIN pg_depend m ON m.classid = d.refclassid AND m.objid = d.refobjid AND m.deptype = 'e'
  WHERE m.refclassid = 'pg_extension'::regclass
)
SELECT e.extname, e.extversion, n.nspname, e.extnamespace IN (SELECT oid FROM ns) OR e.oid IN (SELECT ext FROM needed)
FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
WHERE e.extname <> 'plpgsql'
ORDER BY 1`, schemas)
	if err != nil {
		return nil, dbFailure(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Extension])
	if err != nil {
		return nil, dbFailure(err)
	}
	return list, nil
}

// roles lists the roles that grants, default privileges and policies name.
// What pg_dump leaves out does not count: the owner's name, and the grants
// that every object of its kind has by itself.
func (s *snapshot) roles(ctx context.Context, schemas []string) ([]string, error) {
	return s.names(ctx, `
WITH ns AS (SELECT oid, nspname, nspacl, nspowner FROM pg_namespace WHERE nspname = ANY($1)),
acl AS (
  SELECT nspacl AS a, nspowner AS owner, acldefault('n', nspowner) AS usual FROM ns
  UNION ALL SELECT c.relacl, c.relowner, acldefault(CASE c.relkind WHEN 'S' THEN 's' ELSE 'r' END::"char", c.relowner) FROM pg_class c JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT t.attacl, c.relowner, NULL::aclitem[] FROM pg_attribute t JOIN pg_class c ON c.oid = t.attrelid JOIN ns ON ns.oid = c.relnamespace
  UNION ALL SELECT p.proacl, p.proowner, acldefault('f', p.proowner) FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT y.typacl, y.typowner, acldefault('T', y.typowner) FROM pg_type y JOIN ns ON ns.oid = y.typnamespace
  UNION ALL SELECT f.defaclacl, f.defaclrole, NULL::aclitem[] FROM pg_default_acl f JOIN ns ON ns.oid = f.defaclnamespace
),
changed AS (
  SELECT owner, x.grantee, x.grantor FROM acl, LATERAL (
    (SELECT * FROM aclexplode(a) EXCEPT SELECT * FROM aclexplode(usual)) UNION ALL (SELECT * FROM aclexplode(usual) EXCEPT SELECT * FROM aclexplode(a))) x
  WHERE a IS NOT NULL
),
named AS (
  SELECT grantee AS oid FROM changed
  UNION SELECT grantor FROM changed WHERE grantor <> owner
  UNION SELECT f.defaclrole FROM pg_default_acl f JOIN ns ON ns.oid = f.defaclnamespace
  UNION SELECT unnest(y.polroles) FROM pg_policy y JOIN pg_class c ON c.oid = y.polrelid JOIN ns ON ns.oid = c.relnamespace
)
SELECT r.rolname FROM named JOIN pg_roles r ON r.oid = named.oid ORDER BY 1`, schemas)
}

func (s *snapshot) names(ctx context.Context, sql string, schemas []string) ([]string, error) {
	rows, err := s.tx.Query(ctx, sql, schemas)
	if err != nil {
		return nil, dbFailure(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, dbFailure(err)
	}
	return slices.Compact(names), nil
}
