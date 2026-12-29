package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// apiLink is where a SQL run gets its statements and puts its answer. The
// token goes in a header, so it is in no access log.
type apiLink struct{ url, token string }

func (l apiLink) valid() bool {
	u, err := url.Parse(l.url)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		l.token != "" && len(l.token) <= 200 && !strings.ContainsFunc(l.token, func(r rune) bool { return r <= ' ' || r > '~' })
}

// sqlLimits are fixed outside tests.
type sqlLimits struct {
	statement, run, lock time.Duration
	// unchecked sends any statement, to show that a try and a read hold
	// without the list of keywords.
	unchecked bool
}

const (
	sendLimit   = 15 * time.Second
	closeLimit  = 3 * time.Second
	maxQuery    = 256 << 10 // the API's answer with the longest text
	maxRowBytes = 8 << 20   // of one row from Postgres; a run gets 64 MB of memory
	rowBatch    = 50        // rows asked for at a time, so that a big table is not read to its end
	minMajor    = 14
)

// query does one SQL run. What Postgres said is in the answer to the API
// only; the run itself succeeds when that answer was delivered.
func (j job) query(ctx context.Context) error {
	j.step("fetch")
	q, err := j.getQuery(ctx)
	if err != nil {
		return err
	}
	j.step("run")
	a := j.answer(ctx, q)
	a.V = resultVersion
	if ctx.Err() != nil && a.Reason == ReasonTimeout {
		a.Reason = ReasonStopped
	}
	j.step("send")
	body, err := encode(a)
	if err != nil {
		return failure{reason: ReasonConfig}
	}
	// Also when the container is told to stop: a change may have been kept.
	send, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendLimit)
	defer cancel()
	_, err = j.callAPI(send, http.MethodPut, body)
	return err
}

func (j job) getQuery(ctx context.Context) (Query, error) {
	body, err := j.callAPI(ctx, http.MethodGet, nil)
	if err != nil {
		return Query{}, err
	}
	var q Query
	if json.Unmarshal(body, &q) != nil || q.V != resultVersion || !slices.Contains([]string{QueryRead, QueryTry, QueryChange, QueryTables}, q.Kind) {
		return Query{}, failure{reason: ReasonConfig}
	}
	return q, nil
}

func (j job) callAPI(ctx context.Context, method string, body []byte) ([]byte, error) {
	var got []byte
	err := j.storage.retry(ctx, ReasonAPI, ReasonAPIRefused, func() (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, j.api.url, bytes.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+j.api.token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := j.storage.client.Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		got, err = io.ReadAll(io.LimitReader(res.Body, maxQuery))
		return res.StatusCode, err
	})
	return got, err
}

// answer runs q and closes the connection.
func (j job) answer(ctx context.Context, q Query) Answer {
	var pieces []Piece
	if q.Kind != QueryTables {
		var err error
		pieces, err = CheckSQL(q.Kind, q.SQL)
		if bad := (TextError{}); errors.As(err, &bad) {
			if !j.sql.unchecked || bad.Reason != ReasonNotAllowed {
				return Answer{Reason: bad.Reason, Statement: bad.Statement}
			}
			pieces = splitSQL(q.SQL)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, j.sql.run)
	defer cancel()
	conn, err := connectSQL(ctx, j.db)
	if err != nil {
		f := failure{reason: ReasonConnect}
		errors.As(dbFailure(err), &f)
		return Answer{Reason: f.reason, Code: f.code}
	}
	r := &sqlRun{conn: conn, limits: j.sql, kind: q.Kind, rowsLeft: MaxAnswerRows, bytesLeft: MaxAnswerBytes}
	defer r.close()
	if err := r.open(ctx, q); err != nil {
		r.fail(ctx, err, 0)
		return r.a
	}
	if q.Kind == QueryTables {
		if err := r.tables(ctx); err != nil {
			r.fail(ctx, err, 0)
		}
		return r.a
	}
	for i, p := range pieces {
		s, err := r.statement(ctx, p)
		if err == nil {
			err = r.sameTransaction(ctx)
		}
		if err != nil {
			r.fail(ctx, err, i+1)
			if r.a.Position > 0 {
				r.a.Position += p.Offset
			}
			return r.a
		}
		r.a.Statements = append(r.a.Statements, s)
	}
	if q.Kind == QueryChange {
		r.commit(ctx)
	} else {
		// Never a commit: nothing that waits for one may go out. Closing the
		// connection would do it, too, but a pooler could keep it open.
		_, _ = r.own(ctx, "ROLLBACK")
	}
	return r.a
}

func connectSQL(ctx context.Context, t target) (*pgconn.PgConn, error) {
	cfg, err := pgconn.ParseConfig(t.url)
	if err != nil {
		return nil, failure{reason: ReasonURL}
	}
	// The check of the text reads UTF-8, so the server has to as well.
	cfg.RuntimeParams["client_encoding"] = "UTF8"
	cfg.RuntimeParams["application_name"] = "deploybot-sql"
	conn, err := pgconn.ConnectConfig(ctx, cfg)
	if err == nil {
		conn.Frontend().SetMaxBodyLen(maxRowBytes)
	}
	return conn, err
}

// sqlRun is one open connection with its one transaction.
type sqlRun struct {
	conn   *pgconn.PgConn
	limits sqlLimits
	kind   string
	a      Answer
	// started and xid name the transaction (sameTransaction).
	started, xid        []byte
	rowsLeft, bytesLeft int
	busy                bool // a statement has not ended
}

var (
	errEnded      = errors.New("the transaction ended")
	errEncoding   = errors.New("another client encoding")
	errPrivileged = errors.New("the login is privileged")
)

// privilegedSQL asks whether the login is, or can switch to, a role that
// reaches outside the database. Every name is qualified: the login's
// search_path could put something else first.
const privilegedSQL = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_roles r
WHERE (r.rolsuper OR r.rolname OPERATOR(pg_catalog.=) ANY (ARRAY['pg_execute_server_program', 'pg_write_server_files', 'pg_read_server_files']::pg_catalog.name[]))
  AND pg_catalog.pg_has_role(session_user, r.oid, 'MEMBER'))`

// deploybotSQL is holdsDeploybot for a login that may not see every table.
const deploybotSQL = `SELECT pg_catalog.count(*) OPERATOR(pg_catalog.=) 2 FROM pg_catalog.pg_class c, pg_catalog.pg_namespace n
WHERE n.oid OPERATOR(pg_catalog.=) c.relnamespace AND n.nspname OPERATOR(pg_catalog.=) 'app'
  AND c.relname OPERATOR(pg_catalog.=) ANY (ARRAY['instance', 'database_runs']::pg_catalog.name[])`

// deploybotOpenSQL asks whether the login is, or can switch to, a role that
// reads the email address of an account or the hash of a sign-in in a
// Deploybot's database. A column that is not there counts as read.
const deploybotOpenSQL = `SELECT pg_catalog.count(*) OPERATOR(pg_catalog.<>) 2 FROM pg_catalog.pg_class c, pg_catalog.pg_namespace n, pg_catalog.pg_attribute a
WHERE n.oid OPERATOR(pg_catalog.=) c.relnamespace AND a.attrelid OPERATOR(pg_catalog.=) c.oid AND n.nspname OPERATOR(pg_catalog.=) 'app'
  AND (c.relname OPERATOR(pg_catalog.=) 'users' AND a.attname OPERATOR(pg_catalog.=) 'email'
    OR c.relname OPERATOR(pg_catalog.=) 'sessions' AND a.attname OPERATOR(pg_catalog.=) 'token_hash')
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles r
    WHERE pg_catalog.pg_has_role(session_user, r.oid, 'MEMBER') AND pg_catalog.has_column_privilege(r.oid, c.oid, a.attnum, 'SELECT'))`

// guardSQL makes a commit fail: a deferred trigger waits for it. This is the
// third lock of a try, after the list of keywords and sameTransaction.
var guardSQL = []string{
	`CREATE TEMPORARY TABLE deploybot_try_guard (n pg_catalog.int4)`,
	`CREATE FUNCTION pg_temp.deploybot_try_guard() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE EXCEPTION ''a try is never kept''; END'`,
	`CREATE CONSTRAINT TRIGGER deploybot_try_guard AFTER INSERT ON pg_temp.deploybot_try_guard DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION pg_temp.deploybot_try_guard()`,
	`INSERT INTO pg_temp.deploybot_try_guard VALUES (1)`,
}

// open starts the transaction and reads what kind of login this is.
func (r *sqlRun) open(ctx context.Context, q Query) error {
	if v, _ := strconv.Atoi(strings.SplitN(r.conn.ParameterStatus("server_version"), ".", 2)[0]); v > 0 && v < minMajor {
		return failure{reason: ReasonVersion, code: strconv.Itoa(v)}
	}
	begin := "BEGIN READ WRITE"
	if r.kind == QueryRead || r.kind == QueryTables {
		begin = "BEGIN READ ONLY"
	}
	ms := func(d time.Duration) string { return "'" + strconv.FormatInt(d.Milliseconds(), 10) + "'" }
	// The settings end with the transaction. The last one lets the server end
	// it, with its locks, when this program is gone.
	settings := `SELECT pg_catalog.set_config('statement_timeout', ` + ms(r.limits.statement) + `, true),
		pg_catalog.set_config('lock_timeout', ` + ms(r.limits.lock) + `, true),
		pg_catalog.set_config('idle_in_transaction_session_timeout', ` + ms(r.limits.run) + `, true)`
	for _, sql := range []string{begin, settings} {
		if _, err := r.own(ctx, sql); err != nil {
			return dbFailure(err)
		}
	}
	got, err := r.own(ctx, privilegedSQL)
	if err != nil {
		return dbFailure(err)
	}
	if r.a.Privileged = string(got[0]) != "f"; r.a.Privileged && q.RefusePrivileged {
		return errPrivileged
	}
	if q.RefuseDeploybot {
		got, err := r.own(ctx, deploybotSQL)
		if err != nil {
			return dbFailure(err)
		}
		if string(got[0]) != "f" {
			// What the login can read decides, not what the settings call it.
			if got, err = r.own(ctx, deploybotOpenSQL); err != nil {
				return dbFailure(err)
			}
			if string(got[0]) != "f" {
				return failure{reason: ReasonDeploybot}
			}
		}
	}
	if r.kind == QueryTry {
		if err := r.guard(ctx); err != nil {
			return dbFailure(err)
		}
	}
	return r.sameTransaction(ctx)
}

func (r *sqlRun) guard(ctx context.Context) error {
	if _, err := r.own(ctx, "SAVEPOINT deploybot_try_guard"); err != nil {
		return err
	}
	for _, sql := range guardSQL {
		_, err := r.own(ctx, sql)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && r.conn.TxStatus() == 'E' {
			r.a.Unguarded = true
			_, err = r.own(ctx, "ROLLBACK TO SAVEPOINT deploybot_try_guard")
			return err
		}
		if err != nil {
			return err
		}
	}
	_, err := r.own(ctx, "RELEASE SAVEPOINT deploybot_try_guard")
	return err
}

// own runs one of the program's own statements and returns its first row.
func (r *sqlRun) own(ctx context.Context, sql string) ([][]byte, error) {
	res := r.conn.ExecParams(ctx, sql, nil, nil, nil, []int16{pgproto3.TextFormat}).Read()
	if res.Err != nil {
		return nil, res.Err
	}
	if len(res.Rows) == 0 {
		return nil, nil
	}
	return res.Rows[0], nil
}

// markerSQL names the transaction: Postgres fixes both values for one. The
// time is a number, because a statement can change how a time is printed.
// The query also pins the transaction's snapshot, after which Postgres lets
// no read-only transaction become a writing one.
const markerSQL = `SELECT pg_catalog.extract('epoch', pg_catalog.transaction_timestamp()), pg_catalog.pg_current_xact_id_if_assigned(), pg_catalog.current_setting('client_encoding')`

// sameTransaction checks that this is still the transaction that open began.
// "In a transaction" alone does not say so: COMMIT AND CHAIN ends one and
// starts another at once. It also refuses another client encoding: a comment
// could then end elsewhere for the server than for the check of the text.
func (r *sqlRun) sameTransaction(ctx context.Context) error {
	if r.conn.TxStatus() != 'T' {
		return errEnded
	}
	got, err := r.own(ctx, markerSQL)
	if err != nil {
		return err
	}
	if r.started == nil {
		r.started = got[0]
	}
	if r.xid == nil {
		r.xid = got[1] // nil until the transaction writes something
	}
	if !bytes.Equal(got[0], r.started) || !bytes.Equal(got[1], r.xid) {
		return errEnded
	}
	if string(got[2]) != "UTF8" {
		return errEncoding
	}
	return nil
}

// commit keeps a change.
func (r *sqlRun) commit(ctx context.Context) {
	res := r.conn.ExecParams(ctx, "COMMIT", nil, nil, nil, nil).Read()
	var pg *pgconn.PgError
	switch {
	case errors.As(res.Err, &pg) && r.conn.TxStatus() == 'I':
		r.fail(ctx, res.Err, 0) // such as a deferred constraint: Postgres rolled back
	case res.Err != nil:
		r.a.Reason = ReasonUnknown
	case res.CommandTag.String() != "COMMIT":
		r.a.Reason = ReasonEnded
	default:
		r.a.Kept = true
	}
}

// close ends the connection. A statement that still runs is cancelled first:
// Postgres does not notice at once that its client is gone.
func (r *sqlRun) close() {
	ctx, cancel := context.WithTimeout(context.Background(), closeLimit)
	defer cancel()
	if r.conn.IsClosed() {
		select { // pgconn cancels and closes by itself
		case <-r.conn.CleanupDone():
		case <-ctx.Done():
		}
		return
	}
	if r.busy {
		_ = r.conn.CancelRequest(ctx)
	}
	_ = r.conn.Close(ctx)
}

// fail writes down why the run stopped at a statement, 0 for none.
func (r *sqlRun) fail(run context.Context, err error, statement int) {
	r.a.Statement = statement
	var (
		pg  *pgconn.PgError
		f   failure
		big *pgproto3.ExceededMaxBodyLenErr
	)
	switch {
	case errors.Is(err, errPrivileged):
		r.a.Reason = ReasonPrivileged
	case errors.Is(err, errEnded):
		r.a.Reason = ReasonEnded
	case errors.Is(err, errEncoding):
		r.a.Reason = ReasonEncoding
	case errors.As(err, &f):
		r.a.Reason, r.a.Code = f.reason, f.code
	case errors.As(err, &pg):
		r.a.Code = pg.Code
		switch {
		case !validCode(pg.Code):
			r.a.Reason, r.a.Code = ReasonLost, ""
		case strings.HasPrefix(pg.Code, "57P"), pg.Code == "25P03": // the server or an administrator ended the session
			r.a.Reason = ReasonLost
		case errors.Is(err, errSlow):
			r.a.Reason = ReasonStatementTimeout
		default:
			r.a.Reason, r.a.Message = ReasonFailed, cutValue([]byte(pg.Message))
			r.a.Position = int(min(max(pg.Position, 0), MaxSQLChars))
		}
	case run.Err() != nil:
		r.a.Reason = ReasonTimeout
	case errors.Is(err, errSlow):
		r.a.Reason = ReasonStatementTimeout
	case errors.As(err, &big):
		r.a.Reason = ReasonRowTooBig
	default:
		r.a.Reason = ReasonLost
	}
	if r.a.Reason == ReasonFailed && statement == 0 {
		r.a.Position = 0
	}
}

// errSlow marks the error of a statement that reached its time limit.
var errSlow = errors.New("the statement's time limit")

// statement sends one statement alone and collects what it returns, within
// what is left for the run.
func (r *sqlRun) statement(run context.Context, p Piece) (Statement, error) {
	began := time.Now()
	// Postgres's own limit comes first and leaves a clean error; this one
	// holds when the statement lifted that.
	ctx, cancel := context.WithTimeout(run, r.limits.statement+r.limits.statement/20)
	defer cancel()
	s, err := r.exchange(ctx, p)
	s.MS = time.Since(began).Milliseconds()
	var pg *pgconn.PgError
	cancelled := errors.As(err, &pg) && pg.Code == "57014" && time.Since(began) >= r.limits.statement*9/10
	if err != nil && (cancelled || ctx.Err() != nil && run.Err() == nil) {
		err = errors.Join(errSlow, err)
	}
	// An error leaves the transaction open but failed. Anything else means
	// that the statement ended it.
	if errors.As(err, &pg) && r.conn.TxStatus() == 'I' && !r.conn.IsClosed() {
		err = errEnded
	}
	return s, err
}

// exchange speaks the extended protocol itself, because it asks for a few
// rows at a time: a read of a big table stops after enough of them.
func (r *sqlRun) exchange(ctx context.Context, p Piece) (Statement, error) {
	var s Statement
	r.busy = true
	front := r.conn.Frontend()
	front.SendParse(&pgproto3.Parse{Query: p.SQL})
	front.SendBind(&pgproto3.Bind{})
	front.SendDescribe(&pgproto3.Describe{ObjectType: 'P'})
	front.SendExecute(&pgproto3.Execute{MaxRows: rowBatch})
	front.Send(&pgproto3.Flush{})
	if err := r.flush(ctx); err != nil {
		return s, err
	}
	var failed error
	var got, before int64 // rows, and those before the last Execute, whose count Postgres reports alone
	for {
		msg, err := r.conn.ReceiveMessage(ctx)
		if err != nil {
			return s, errors.Join(failed, err)
		}
		done := false
		switch msg := msg.(type) {
		case *pgproto3.RowDescription:
			r.columns(&s, msg)
		case *pgproto3.DataRow:
			got++
			r.row(&s, msg)
		case *pgproto3.PortalSuspended:
			before = got
			// Only a read stops here. In a change the rows that are not
			// fetched would be work that is not done: a select calls its
			// functions row by row.
			if done = s.Cut && r.kind == QueryRead; done {
				break
			}
			next := pgproto3.Execute{MaxRows: rowBatch}
			if s.Cut {
				next.MaxRows = 0 // to its end; the rows are dropped
			}
			front.SendExecute(&next)
			front.Send(&pgproto3.Flush{})
			if err := r.flush(ctx); err != nil {
				return s, err
			}
		case *pgproto3.CommandComplete:
			if s.Affected = affected(string(msg.CommandTag)); s.Affected != nil {
				*s.Affected += before
			}
			done = true
		case *pgproto3.EmptyQueryResponse:
			done = true
		case *pgproto3.ErrorResponse:
			failed = pgconn.ErrorResponseToPgError(msg)
			done = true
		case *pgproto3.CopyInResponse, *pgproto3.CopyOutResponse, *pgproto3.CopyBothResponse:
			return s, errEnded // never on the list; the connection is closed
		case *pgproto3.ReadyForQuery:
			r.busy = false
			return s, failed
		}
		if done {
			front.SendSync(&pgproto3.Sync{})
			if err := r.flush(ctx); err != nil {
				return s, errors.Join(failed, err)
			}
		}
	}
}

func (r *sqlRun) flush(ctx context.Context) error {
	if end, ok := ctx.Deadline(); ok {
		_ = r.conn.Conn().SetWriteDeadline(end)
		defer func() { _ = r.conn.Conn().SetWriteDeadline(time.Time{}) }()
	}
	return r.conn.Frontend().Flush()
}

func (r *sqlRun) columns(s *Statement, d *pgproto3.RowDescription) {
	names := make([]string, len(d.Fields))
	for i, f := range d.Fields {
		names[i] = strings.ToValidUTF8(string(f.Name), "\uFFFD")
	}
	if size := jsonSize(names); size <= r.bytesLeft {
		s.Columns = names
		r.bytesLeft -= size
		return
	}
	s.Cut = true
}

// row keeps a row while there is room. After the first that has none, no
// later row is kept, so the answer has no holes.
func (r *sqlRun) row(s *Statement, d *pgproto3.DataRow) {
	if s.Cut || r.rowsLeft == 0 {
		s.Cut = true
		return
	}
	row := make([]*string, len(d.Values))
	for i, v := range d.Values {
		if v != nil {
			text := cutValue(v)
			row[i] = &text
		}
	}
	size := jsonSize(row)
	if size > r.bytesLeft {
		s.Cut = true
		return
	}
	r.rowsLeft--
	r.bytesLeft -= size
	s.Rows = append(s.Rows, row)
}

// cutValue is a value as the answer shows it.
func cutValue(v []byte) string {
	end := 0
	for range MaxValueChars {
		if end == len(v) {
			break
		}
		_, n := utf8.DecodeRune(v[end:])
		end += n
	}
	s := strings.Map(func(c rune) rune { return c }, string(v[:end])) // each invalid byte becomes one U+FFFD
	if end < len(v) {
		s += cutMark
	}
	return s
}

// affected reads the count of a command tag, such as "INSERT 0 5".
func affected(tag string) *int64 {
	n, err := strconv.ParseInt(tag[strings.LastIndexByte(tag, ' ')+1:], 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

// tablesSQL lists what the login can read, without what belongs to an
// extension and without a partitioned table's parts.
const tablesSQL = `SELECT n.nspname, c.relname, (
	SELECT coalesce(json_agg(a.attname ORDER BY a.attnum), '[]') FROM pg_attribute a
	WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped AND has_column_privilege(c.oid, a.attnum, 'SELECT'))
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND c.relpersistence <> 't' AND NOT c.relispartition
  AND n.nspname <> 'information_schema' AND n.nspname !~ '^(pg_|_timescaledb_)'
  AND has_schema_privilege(n.oid, 'USAGE') AND has_any_column_privilege(c.oid, 'SELECT')
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.deptype = 'e')
ORDER BY 1, 2 LIMIT ` // MaxTables + 1

func (r *sqlRun) tables(ctx context.Context) error {
	if _, err := r.own(ctx, `SELECT pg_catalog.set_config('search_path', 'pg_catalog', true)`); err != nil {
		return dbFailure(err)
	}
	res := r.conn.ExecParams(ctx, tablesSQL+strconv.Itoa(MaxTables+1), nil, nil, nil, nil).Read()
	if res.Err != nil {
		return dbFailure(res.Err)
	}
	for _, row := range res.Rows {
		t := SQLTable{Schema: string(row[0]), Name: string(row[1])}
		if json.Unmarshal(row[2], &t.Columns) != nil {
			return failure{reason: ReasonDatabase}
		}
		size := jsonSize(t)
		if len(r.a.Tables) == MaxTables || size > r.bytesLeft {
			r.a.TablesCut = true
			break
		}
		r.bytesLeft -= size
		r.a.Tables = append(r.a.Tables, t)
	}
	return nil
}
