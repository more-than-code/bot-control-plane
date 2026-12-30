package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Running SQL as a person or an agent (api-v1 v1.129,
// docs/spec-sql-runs.md). A person needs a passkey check of the last five
// minutes. An agent needs an open access to the database, and everything it
// gets is masked here, at the moment it is sent.

const (
	sqlRunList    = 50
	maxSQLMessage = 500

	msgSQLStepUp   = "confirm with your passkey to run SQL"
	msgSQLGoing    = "SQL is already running on this database; try again in a moment"
	msgSQLReplaced = "a restore or a move of this database is waiting or running; run SQL when it is done"
	msgSQLMode     = "mode must be read, try or change"
	msgSQLKeep     = "confirm with your passkey to run this and keep it"
	msgSQLReadOnly = "an agent only reads with this; propose a change with request_sql_change"
	msgSQLAccess   = "no open read access to this database for this connection; ask for one with request_sql_access"
	msgSQLOwn      = "this is Deploybot's own database; an agent reads it only through a read login that cannot read accounts and sign-ins. Ask the person to add one as read_url_ref in the database's settings"
)

// sqlCaller is a person in the console, or an agent with a connection of its
// own, who may run SQL in the route's project: an owner or admin of it. A role
// that is gone also ends the connection's access.
func (s *Server) sqlCaller(w http.ResponseWriter, r *http.Request, action string) (principal, store.Database, bool) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return p, store.Database{}, false
	}
	if p.agent() && p.Session.GrantID == nil {
		writeCode(w, "forbidden", msgSQLAccess)
		return p, store.Database{}, false
	}
	if !p.agent() && !requireConsole(w, p) {
		return p, store.Database{}, false
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		if p.agent() {
			s.endLostAccess(r, p, id)
		}
		s.deny(w, r, p, idPtr(id), nil, nil, action, err)
		return p, store.Database{}, false
	}
	db, ok := s.loadDatabase(w, r, id)
	return p, db, ok
}

// endLostAccess ends the connection's access to the route's database, because
// the person may no longer run SQL there.
func (s *Server) endLostAccess(r *http.Request, p principal, projectID uuid.UUID) {
	db, err := s.Store.GetDatabase(r.Context(), projectID, r.PathValue("name"))
	if err != nil {
		return
	}
	if access, err := s.Store.OpenSQLAccess(r.Context(), db.ID, *p.Session.GrantID, s.now()); err == nil {
		s.endSQLAccess(context.WithoutCancel(r.Context()), access.Hash, "role")
	}
}

// sqlAccess is the connection's open access to db. It holds only while the
// settings and the login are what the person saw: otherwise it ends here. It
// writes the refusal.
func (s *Server) sqlAccess(w http.ResponseWriter, r *http.Request, p principal, db store.Database, seen string) (store.SQLRequest, bool) {
	access, err := s.Store.OpenSQLAccess(r.Context(), db.ID, *p.Session.GrantID, s.now())
	if err == nil && access.SeenHash != seen {
		s.endSQLAccess(context.WithoutCancel(r.Context()), access.Hash, "login_changed")
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeCode(w, "forbidden", msgSQLAccess)
		return access, false
	}
	if err != nil {
		s.fail(w, err)
		return access, false
	}
	return access, true
}

// ownDatabaseShut says whether db is Deploybot's own and an agent would read
// it through its full login, which it never may.
func (s *Server) ownDatabaseShut(ctx context.Context, db store.Database) (bool, error) {
	if login, _ := sqlLogin(db, false); login == store.SQLLoginRead {
		return false, nil
	}
	return s.isOwnDatabase(ctx, db)
}

// handleSQLRun is POST /v1/projects/{id}/databases/{name}/sql {"sql","mode"},
// with a "credential" for mode change: the answer to the prompt "sql_change"
// for this database.
func (s *Server) handleSQLRun(w http.ResponseWriter, r *http.Request) {
	p, db, ok := s.sqlCaller(w, r, audit.ActionSQLRun)
	if !ok {
		return
	}
	var body struct {
		SQL        string          `json:"sql"`
		Mode       string          `json:"mode"`
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	switch {
	case body.Mode != backup.QueryRead && !store.SQLWrites(body.Mode):
		writeCode(w, "bad_request", msgSQLMode)
		return
	case p.agent() && store.SQLWrites(body.Mode):
		s.auditDelegatedDenial(r, p, idPtr(db.ProjectID), idPtr(db.HostID), audit.ActionSQLRun)
		writeCode(w, "forbidden", msgSQLReadOnly)
		return
	}
	if _, err := backup.CheckSQL(body.Mode, body.SQL); err != nil {
		writeCode(w, "bad_request", sqlTextProblem(body.Mode, err))
		return
	}
	s.queueSQL(w, r, p, db, body.Mode, body.SQL, body.Credential)
}

// handleSQLTables is GET /v1/projects/{id}/databases/{name}/tables: it starts
// a run that lists what the login can read. GET /v1/sql-runs/{run_id} has the
// list, like any result.
func (s *Server) handleSQLTables(w http.ResponseWriter, r *http.Request) {
	if p, db, ok := s.sqlCaller(w, r, audit.ActionSQLRun); ok {
		s.queueSQL(w, r, p, db, backup.QueryTables, "", nil)
	}
}

// sqlTextProblem is what a person or an agent can put right in the text.
func sqlTextProblem(kind string, err error) string {
	var text backup.TextError
	if !errors.As(err, &text) {
		return "the text cannot be read"
	}
	if text.Reason != backup.ReasonNotAllowed {
		return sqlReasons[string(text.Reason)]
	}
	start := "does not start with a word"
	if text.Keyword != "" {
		start = "starts with " + strings.ToUpper(text.Keyword)
	}
	takes := "a read takes SELECT, WITH, VALUES, TABLE, SHOW and EXPLAIN"
	if store.SQLWrites(kind) {
		takes = "a change takes statements that read, change data or change tables. Deploybot itself begins and ends the transaction, and settings and COPY are left out"
	}
	return fmt.Sprintf("statement %d %s; %s", text.Statement, start, takes)
}

// queueSQL starts a run for a caller that sqlCaller let in. A person needs a
// passkey check of the last minutes, and for a kept change credential, one
// made for this step.
func (s *Server) queueSQL(w http.ResponseWriter, r *http.Request, p principal, db store.Database, kind, text string, credential []byte) {
	row := store.AuditRow{ProjectID: idPtr(db.ProjectID), HostID: idPtr(db.HostID), Action: audit.ActionSQLRun, Detail: map[string]any{"name": db.Name, "kind": kind}}
	if !p.agent() && kind != backup.QueryChange && !s.passkeyChecked(w, r, p, row, msgSQLStepUp) {
		return
	}
	_, seen, reason, err := s.sqlSeen(r.Context(), db, store.SQLWrites(kind))
	if err != nil {
		s.fail(w, err)
		return
	}
	if reason != "" {
		writeCode(w, "conflict", sqlReason(reason).Msg)
		return
	}
	run := s.newSQLRun(p, db, kind, text, seen)
	if p.agent() {
		access, ok := s.sqlAccess(w, r, p, db, seen)
		if !ok {
			return
		}
		run.RequestHash = access.Hash
		shut, err := s.ownDatabaseShut(r.Context(), db)
		if err != nil {
			s.fail(w, err)
			return
		}
		if shut {
			writeCode(w, "forbidden", msgSQLOwn)
			return
		}
	}
	if kind == backup.QueryChange && (!s.sqlFree(w, r, run) || !s.finishPrompt(w, r, p, purposeSQLChange(db.ProjectID, db.Name), credential, msgSQLKeep)) {
		return
	}
	if s.addSQLRun(w, r, p, run, row) {
		writeOK(w, http.StatusAccepted, map[string]any{"run_id": run.ID})
	}
}

func (s *Server) newSQLRun(p principal, db store.Database, kind, text, seen string) store.SQLRun {
	login, _ := sqlLogin(db, store.SQLWrites(kind))
	run := store.SQLRun{ID: uuid.New(), DatabaseID: db.ID, UserID: idPtr(p.User.ID), Via: "console", Kind: kind, SQL: text, Login: login, SeenHash: seen,
		HostID: db.HostID, CreatedAt: s.now()}
	if p.agent() {
		run.Via, run.GrantID = "mcp", p.Session.GrantID
	} else {
		run.SessionID = idPtr(p.Session.ID)
	}
	return run
}

// addSQLRun stores a waiting run within the hourly limit and audits it as
// row. It writes the refusal.
func (s *Server) addSQLRun(w http.ResponseWriter, r *http.Request, p principal, run store.SQLRun, row store.AuditRow) bool {
	if !s.sqlRunAllowed(w, r, run) || !s.sqlQueued(w, s.Store.QueueSQLRun(r.Context(), run)) {
		return false
	}
	s.auditSQLRun(r, p, run, row)
	return true
}

// sqlRunAllowed holds a database to its runs an hour, for people and for agents
// apart. It writes the refusal.
func (s *Server) sqlRunAllowed(w http.ResponseWriter, r *http.Request, run store.SQLRun) bool {
	n, err := s.Store.CountSQLRuns(r.Context(), run.DatabaseID, run.Agent(), s.now().Add(-time.Hour))
	if err != nil {
		s.fail(w, err)
		return false
	}
	most := limits.Count(s.limitValues(), limits.SQLRuns)
	if n >= most {
		writeRetryLimited(w, 5*time.Minute)
	}
	return n < most
}

// sqlFree reports whether run could be added now. It is asked before a passkey
// answer is used up; adding the run decides. It writes the refusal.
func (s *Server) sqlFree(w http.ResponseWriter, r *http.Request, run store.SQLRun) bool {
	going, err := s.sqlGoing(r.Context(), run.DatabaseID)
	if err != nil {
		s.fail(w, err)
		return false
	}
	if going {
		return s.sqlQueued(w, store.ErrConflict)
	}
	return s.sqlRunAllowed(w, r, run)
}

// sqlQueued reports whether err, from adding a run, is nil. It writes the
// refusal.
func (s *Server) sqlQueued(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgSQLGoing)
	case errors.Is(err, store.ErrDatabaseReplaced):
		writeCode(w, "conflict", msgSQLReplaced)
	case err != nil:
		s.writeErr(w, err, false)
	}
	return err == nil
}

func (s *Server) auditSQLRun(r *http.Request, p principal, run store.SQLRun, row store.AuditRow) {
	row.Detail["run"], row.Detail["login"], row.Detail["via"] = run.ID.String(), run.Login, run.Via
	s.auditOK(context.WithoutCancel(r.Context()), p, row)
	s.wakeDatabases()
}

type sqlRunView struct {
	ID    uuid.UUID `json:"id"`
	Kind  string    `json:"kind"`
	SQL   string    `json:"sql"`
	Via   string    `json:"via"`
	State string    `json:"state"`
	Wait  *noted    `json:"wait"`
	// Reason is why it failed, and Error what Postgres said about it.
	Reason *noted    `json:"reason"`
	Error  *sqlError `json:"error"`
	// Login is full or read. Privileged is null when nobody looked.
	Login      string `json:"login"`
	Privileged *bool  `json:"privileged"`
	Unguarded  bool   `json:"unguarded"`
	// ByName is the person, and ClientName the agent of a run by one.
	ByName     string             `json:"by_name"`
	ByEmail    string             `json:"by_email"`
	ClientName string             `json:"client_name"`
	CreatedAt  time.Time          `json:"created_at"`
	StartedAt  *time.Time         `json:"started_at"`
	FinishedAt *time.Time         `json:"finished_at"`
	Statements []sqlStatementView `json:"statements"`
}

type sqlError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Statement and Position are from 1, 0 when not known. Position counts
	// the characters of the whole text.
	Statement int `json:"statement"`
	Position  int `json:"position"`
}

type sqlStatementView struct {
	RowCount int    `json:"row_count"`
	Cut      bool   `json:"cut"`
	Affected *int64 `json:"affected"`
	MS       int64  `json:"ms"`
}

// viewSQLRun hides forms in what an agent reads; a person's own view has none.
func viewSQLRun(run store.SQLRun, veil sqlVeil) sqlRunView {
	if veil.fullLogin && run.Login == store.SQLLoginFull {
		run.Message = ""
	}
	forms := veil.forms
	v := sqlRunView{
		ID: run.ID, Kind: run.Kind, SQL: maskSQL(run.SQL, forms), Via: run.Via, State: run.State, Wait: note(run.Wait, runWaits), Reason: sqlReason(run.Reason),
		Login: run.Login, Privileged: run.Privileged, Unguarded: run.Unguarded, ByName: run.UserName, ByEmail: run.UserEmail, ClientName: run.ClientName,
		CreatedAt: run.CreatedAt.UTC(), StartedAt: utcPtr(run.StartedAt), FinishedAt: utcPtr(run.FinishedAt), Statements: []sqlStatementView{},
	}
	if run.Code != "" || run.Message != "" || run.Statement != 0 {
		v.Error = &sqlError{Code: run.Code, Message: cutText(maskSQL(run.Message, forms), maxSQLMessage), Statement: run.Statement, Position: run.Position}
	}
	for _, st := range run.Statements {
		v.Statements = append(v.Statements, sqlStatementView{RowCount: st.Rows, Cut: st.Cut, Affected: st.Affected, MS: st.MS})
	}
	return v
}

func cutText(text string, max int) string {
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max]) + "…"
}

type sqlResultView struct {
	Columns []string    `json:"columns"`
	Rows    [][]*string `json:"rows"`
}

// handleSQLRunGet is GET /v1/sql-runs/{run_id}: the state, and once it ended
// the rows. The first answer with rows is the only one: they are deleted.
// Only whoever started the run reads it.
func (s *Server) handleSQLRunGet(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("run_id"))
	if err != nil {
		writeCode(w, "not_found", "not found")
		return
	}
	run, err := s.Store.GetSQLRun(r.Context(), id)
	mine := err == nil && run.UserID != nil && *run.UserID == p.User.ID && run.Agent() == p.agent()
	if p.agent() {
		mine = mine && p.Session.GrantID != nil && run.GrantID != nil && *run.GrantID == *p.Session.GrantID
	} else {
		mine = mine && p.Session.Kind == store.KindConsole
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if !mine {
		writeCode(w, "not_found", "not found")
		return
	}
	db, err := s.Store.DatabaseByID(r.Context(), run.DatabaseID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, db.ProjectID, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(db.ProjectID), nil, nil, audit.ActionSQLRun, err)
		return
	}
	var veil sqlVeil
	if p.agent() {
		if veil, ok = s.agentReads(w, r, p, db); !ok {
			return
		}
	}
	out := struct {
		sqlRunView
		Results   []sqlResultView   `json:"results"`
		Tables    []backup.SQLTable `json:"tables"`
		TablesCut bool              `json:"tables_cut"`
		// RowsGone: the run gave rows, and they were read before or not in
		// time, or another sign-in of the person started the run.
		RowsGone bool `json:"rows_gone"`
	}{sqlRunView: viewSQLRun(run, veil), Results: []sqlResultView{}, Tables: []backup.SQLTable{}}
	if run.FinishedAt != nil {
		var rows *sqlRows
		// The passkey check was made in one sign-in, so only that one gets the
		// rows. An agent is held to its connection above.
		if p.agent() || run.SessionID != nil && *run.SessionID == p.Session.ID {
			if rows, err = s.takeSQLRows(r.Context(), run.ID); err != nil {
				s.fail(w, err)
				return
			}
		}
		out.RowsGone = rows == nil && (len(run.Statements) > 0 || run.Kind == backup.QueryTables && run.Reason == "")
		if rows != nil {
			maskSQLRows(rows, veil.forms)
			for _, st := range rows.Statements {
				v := sqlResultView{Columns: nonNilStrings(st.Columns), Rows: st.Rows}
				if v.Rows == nil {
					v.Rows = [][]*string{}
				}
				out.Results = append(out.Results, v)
			}
			if rows.Tables != nil {
				out.Tables, out.TablesCut = rows.Tables, rows.TablesCut
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeOK(w, http.StatusOK, out)
}

// sqlVeil is what an agent does not see of a run. The zero value hides nothing.
type sqlVeil struct {
	forms []secretForm
	// fullLogin: a run through the full login shows an error without its
	// message. It is set for Deploybot's own database, and while the full
	// login cannot be read to tell.
	fullLogin bool
}

func (s *Server) sqlVeil(ctx context.Context, db store.Database) (v sqlVeil, err error) {
	if v.forms, err = s.projectSecretForms(ctx, db.ProjectID); err != nil {
		return v, err
	}
	_, reason, err := s.databaseURL(ctx, db)
	if err != nil {
		return v, err
	}
	own, err := s.isOwnDatabase(ctx, db)
	v.fullLogin = own || reason != ""
	return v, err
}

// agentReads checks that the connection may read about db now, and is what to
// hide from it. It writes the refusal.
func (s *Server) agentReads(w http.ResponseWriter, r *http.Request, p principal, db store.Database) (sqlVeil, bool) {
	_, seen, _, err := s.sqlSeen(r.Context(), db, false)
	if err != nil {
		s.fail(w, err)
		return sqlVeil{}, false
	}
	if _, ok := s.sqlAccess(w, r, p, db, seen); !ok {
		return sqlVeil{}, false
	}
	veil, err := s.sqlVeil(r.Context(), db)
	if err != nil {
		s.fail(w, err)
		return sqlVeil{}, false
	}
	return veil, true
}

type sqlLoginView struct {
	Which      string `json:"which"` // full or read
	Ref        string `json:"ref"`
	Privileged *bool  `json:"privileged"`
}

func (s *Server) viewSQLLogin(ctx context.Context, db store.Database, writes bool, seen string) (sqlLoginView, error) {
	login, as := sqlLogin(db, writes)
	v := sqlLoginView{Which: login, Ref: as.URLSet + "." + as.URLKey}
	var err error
	if seen != "" {
		v.Privileged, err = s.Store.LoginPrivileged(ctx, db.ID, seen)
	}
	return v, err
}

type sqlAccessView struct {
	// ID is the request's handle, only for the person who allowed it: they can
	// end it.
	ID         string    `json:"id"`
	ClientName string    `json:"client_name"`
	Until      time.Time `json:"until"`
}

// handleSQLRunList is GET /v1/projects/{id}/databases/{name}/sql-runs: the
// newest runs without their rows, and what the SQL page needs beside them. An
// agent sees the runs of its own connection only.
func (s *Server) handleSQLRunList(w http.ResponseWriter, r *http.Request) {
	p, db, ok := s.sqlCaller(w, r, audit.ActionSQLRun)
	if !ok {
		return
	}
	var veil sqlVeil
	var grant *uuid.UUID
	if p.agent() {
		if veil, ok = s.agentReads(w, r, p, db); !ok {
			return
		}
		grant = p.Session.GrantID
	}
	runs, err := s.Store.ListSQLRuns(r.Context(), db.ID, grant, sqlRunList)
	if err != nil {
		s.fail(w, err)
		return
	}
	items := make([]sqlRunView, len(runs))
	for i, run := range runs {
		items[i] = viewSQLRun(run, veil)
	}
	if p.agent() {
		writeOK(w, http.StatusOK, map[string]any{"items": items})
		return
	}
	_, seen, reason, err := s.sqlSeen(r.Context(), db, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	login, err := s.viewSQLLogin(r.Context(), db, false, seen)
	if err != nil {
		s.fail(w, err)
		return
	}
	// The login of a change can be missing while the one for reading is there.
	_, writes, _, err := s.sqlSeen(r.Context(), db, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	changes, err := s.viewSQLLogin(r.Context(), db, true, writes)
	if err != nil {
		s.fail(w, err)
		return
	}
	open, err := s.Store.ListSQLAccess(r.Context(), db.ID, s.now())
	if err != nil {
		s.fail(w, err)
		return
	}
	access := []sqlAccessView{}
	for _, a := range open {
		if a.SeenHash != seen {
			continue // the agent's next step ends it
		}
		v := sqlAccessView{ClientName: a.ClientName, Until: a.AllowedUntil.UTC()}
		if a.UserID == p.User.ID {
			v.ID = requestHandle(a.Hash)
		}
		access = append(access, v)
	}
	if reason == "" {
		if reason, err = s.sqlBlockedNow(r.Context(), db); err != nil {
			s.fail(w, err)
			return
		}
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items, "login": login, "change_login": changes, "access": access, "blocked": sqlReason(reason)})
}

// sqlBlockedNow is sqlBlocked for the database's host as it is now.
func (s *Server) sqlBlockedNow(ctx context.Context, db store.Database) (string, error) {
	host, err := s.Store.GetHost(ctx, db.HostID)
	if errors.Is(err, store.ErrNotFound) {
		return reasonRunHostGone, nil
	}
	if err != nil {
		return "", err
	}
	return s.sqlBlocked(ctx, db, host)
}

// --- masking ---------------------------------------------------------------

// projectSecretForms is every saved secret of the project as it can stand in a
// row: env sets with the private ones of entries, secret files, registry
// tokens and the passwords inside connection URLs. One that does not open is
// left out: masking is the second line, the login the first. When none opens,
// it is the key that is wrong, and the error is errNoneOpens.
func (s *Server) projectSecretForms(ctx context.Context, projectID uuid.UUID) ([]secretForm, error) {
	forms, opened, closed, err := s.openSecretForms(ctx, projectID)
	if err == nil && closed && !opened {
		return nil, errNoneOpens
	}
	return forms, err
}

// openSecretForms also says whether some value opened, and whether some did not.
func (s *Server) openSecretForms(ctx context.Context, projectID uuid.UUID) (forms []secretForm, opened, closed bool, err error) {
	names, err := s.Store.ListEnvKeyNames(ctx, projectID)
	if err != nil {
		return nil, false, closed, err
	}
	var values, other []string
	// left notes a value that was not opened, and stops while none can be.
	left := func(err error) error {
		closed = true
		if keysDown(err) != "" {
			return err
		}
		return nil
	}
	for set := range names {
		mats, err := s.Store.ListEnvMaterial(ctx, projectID, set)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, false, closed, err
		}
		for _, m := range mats {
			if !m.IsSecret || m.NeedsValue {
				continue
			}
			value, err := s.openEnv(ctx, projectID, set, m)
			if err != nil {
				if err := left(err); err != nil {
					return nil, false, closed, err
				}
				continue
			}
			opened = true
			values = append(values, value)
			if strings.Contains(value, "://") {
				other = append(other, urlPassword(value), escapedPassword(value))
			}
		}
	}
	files, err := s.Store.ListFileMaterial(ctx, projectID)
	if err != nil {
		return nil, false, closed, err
	}
	for _, f := range files {
		if !f.IsSecret {
			continue
		}
		if content, err := s.openFile(ctx, projectID, f); err == nil {
			opened = true
			other = append(other, secretFilePieces(content)...)
		} else if err := left(err); err != nil {
			return nil, false, closed, err
		}
	}
	logins, err := s.Store.ListRegistries(ctx, projectID)
	if err != nil {
		return nil, false, closed, err
	}
	for _, l := range logins {
		if auth, err := s.registryAuth(ctx, projectID, l.Host, refreshNever); err == nil {
			opened = true
			other = append(other, secretValues(nil, nil, auth)...)
		} else if err := left(err); err != nil {
			return nil, false, closed, err
		}
	}
	if closed {
		s.logger().Error("a text is masked without a saved value that did not open", "project", projectID.String())
	}
	return mergeSecretForms(envSecretForms(values), secretForms(other)), opened, closed, nil
}

// escapedPassword is the password as it is written in a URL.
func escapedPassword(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil || u.User == nil {
		return ""
	}
	_, password, _ := strings.Cut(u.User.String(), ":")
	return password
}

// maskSQL hides forms in one value. A value that was cut can end in the first
// part of a secret, which goes too.
func maskSQL(text string, forms []secretForm) string {
	if text == "" || len(forms) == 0 {
		return text
	}
	if hidesAll(forms) {
		return redactedMarker
	}
	text = hideForms(text, forms)
	body, cut := strings.CutSuffix(text, "…")
	if !cut {
		return text
	}
	for i := 0; i+secretRedactMin <= len(body); i++ {
		// The forms that start with the end of body come right after it in order.
		end := body[i:]
		if next := formsUpTo(end, forms); next < len(forms) && strings.HasPrefix(forms[next].text, end) {
			return body[:i] + redactedMarker + "…"
		}
	}
	return text
}

func maskSQLRows(rows *sqlRows, forms []secretForm) {
	hide := func(list []string) {
		for i := range list {
			list[i] = maskSQL(list[i], forms)
		}
	}
	for _, st := range rows.Statements {
		hide(st.Columns)
		for _, row := range st.Rows {
			for i, v := range row {
				if v != nil {
					masked := maskSQL(*v, forms)
					row[i] = &masked
				}
			}
		}
	}
	for i := range rows.Tables {
		t := &rows.Tables[i]
		t.Schema, t.Name = maskSQL(t.Schema, forms), maskSQL(t.Name, forms)
		hide(t.Columns)
	}
}
