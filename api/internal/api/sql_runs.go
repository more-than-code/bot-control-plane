package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// How SQL runs (api-v1 v1.129, docs/spec-sql-runs.md). A run is a job task
// with the backup image, as a backup is, and the same sweep starts it. The
// statements and the answer do not go through the task or its log: the program
// reads and writes them at /v1/sql-jobs/current with a one-time token.
// sql_http.go has what people and agents call, sql_requests.go the access of
// an agent.

const (
	// sqlRunKind stands for a SQL run where the code of backups asks for a
	// kind of run. No row has it.
	sqlRunKind  = "sql"
	sqlMemoryMB = 64
	// sqlSuffix ends the name of the container of a SQL run.
	sqlSuffix = "-sql"
	sqlJobURL = "/v1/sql-jobs/current"

	// sqlTaskLimit is the program's own limit for everything it does.
	sqlTaskLimit = backup.RunLimit + 30*time.Second
	// sqlAnswerLimit is how long after reading its statements a container may
	// write the answer.
	sqlAnswerLimit = backup.RunLimit + 30*time.Second
	sqlWaitLimit   = 10 * time.Minute
	sqlRetryPause  = 5 * time.Second
	// sqlResultTTL is a minute short of the promised ten, for the sweep.
	sqlResultTTL = 9 * time.Minute
)

// Reasons of a SQL run that the API finds itself, besides those of a backup.
const (
	reasonSQLChanged  = "login_changed"
	reasonSQLNoAccess = "access_ended"
	reasonSQLAnswer   = "bad_answer"
	reasonSQLRole     = "role_lost"
	reasonSQLSame     = "same_login"
)

// sqlReasons is one sentence for each reason that means something else for a
// SQL run than for a backup, or is only its own. sqlReason has them all.
var sqlReasons = map[string]string{
	reasonRunWaited:   "it could not start within ten minutes",
	reasonMoveGone:    "the database was removed",
	reasonSQLChanged:  "the database's settings or its secret changed before it started; run it again",
	reasonSQLNoAccess: "the agent's read access ended before it started",
	reasonSQLRole:     "the person may no longer run SQL here",
	reasonSQLSame:     "the read login is the same login as the full one; save the URL of another login as the read login, or remove it from the database's settings",
	reasonSQLAnswer:   "the host sent an answer that Deploybot does not accept",

	string(backup.ReasonVersion):          "the server is older than Postgres 14",
	string(backup.ReasonDeploybot):        "this is Deploybot's own database; an agent reads it only through a read login that cannot read accounts and sign-ins",
	string(backup.ReasonTimeout):          "the run took longer than a minute and was ended",
	string(backup.ReasonUnknown):          "the end of the run was lost, so it is not known whether the change was kept; look at the data before you run it again",
	string(backup.ReasonTextEmpty):        "the text holds no statement",
	string(backup.ReasonTextLong):         "the text is longer than 20,000 characters",
	string(backup.ReasonTextMany):         "the text holds more than 20 statements",
	string(backup.ReasonNotAllowed):       "a statement starts with a word that is not allowed here",
	string(backup.ReasonPrivileged):       "the login can reach outside the database (a superuser, or one that may run programs or use files on the database server), and an agent never reads through such a login",
	string(backup.ReasonFailed):           "Postgres refused a statement",
	string(backup.ReasonStatementTimeout): "a statement took longer than 30 seconds and was ended",
	string(backup.ReasonRowTooBig):        "one row is too big to show",
	string(backup.ReasonLost):             "the connection to the database broke before the end",
	string(backup.ReasonEncoding):         "a statement changed the client encoding, so the run stopped; nothing was kept",
	string(backup.ReasonEnded):            "a statement ended the transaction, so the run stopped there; what ran before it may be kept",
}

func sqlReason(code string) *noted {
	if sqlReasons[code] != "" {
		return note(code, sqlReasons)
	}
	return note(code, runReasons)
}

// sqlLogin is the login that reads use, or that writes use, and db with that
// login's secret as its URL.
func sqlLogin(db store.Database, writes bool) (string, store.Database) {
	if db.ReadURLSet == "" || writes {
		return store.SQLLoginFull, db
	}
	db.URLSet, db.URLKey = db.ReadURLSet, db.ReadURLKey
	return store.SQLLoginRead, db
}

// sqlSeen opens the login that sqlLogin picks and names it, with every setting a
// person sees when they allow it: any change gives another hash. reason says
// why there is no URL.
func (s *Server) sqlSeen(ctx context.Context, db store.Database, writes bool) (databaseURL, seen, reason string, err error) {
	login, as := sqlLogin(db, writes)
	databaseURL, reason, err = s.databaseURL(ctx, as)
	if err != nil || reason != "" {
		return "", "", reason, err
	}
	if login == store.SQLLoginRead {
		// Without a value there is no full login to compare with.
		full, missing, err := s.databaseURL(ctx, db)
		if err != nil {
			return "", "", "", err
		}
		if missing == "" && sameLogin(full, databaseURL) {
			return "", "", reasonSQLSame, nil
		}
	}
	networks, err := json.Marshal(nonNilStrings(db.Networks))
	if err != nil {
		return "", "", "", err
	}
	seen, err = s.Secrets.EnvHash(map[string]string{
		"for": "sql access", "database": db.ID.String(), "host": db.HostID.String(), "network": db.Network, "networks": string(networks),
		"url_ref": db.URLSet + "." + db.URLKey, "read_url_ref": db.ReadURLSet + "." + db.ReadURLKey, "login": login, "url": databaseURL,
	})
	return databaseURL, seen, "", err
}

// sameLogin says whether two connection URLs name the same login, or whether
// that cannot be told. A pooler adds the project to the name: "app.project".
func sameLogin(a, b string) bool {
	x, y := urlLogin(a), urlLogin(b)
	return x == "" || y == "" || x == y || strings.HasPrefix(x, y+".") || strings.HasPrefix(y, x+".")
}

// urlLogin is the login that a connection URL names, or "". A user in the
// query wins, as it does for the program.
func urlLogin(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return ""
	}
	if user := u.Query().Get("user"); user != "" {
		return user
	}
	return u.User.Username()
}

// sqlContainer is db under the name that the container of its SQL runs has.
func sqlContainer(db store.Database) store.Database {
	db.Name += sqlSuffix
	return db
}

func sqlOn(hostID uuid.UUID) store.DatabaseRun {
	return store.DatabaseRun{Kind: sqlRunKind, HostID: hostID}
}

// sweepSQL ends SQL runs whose answer never came, starts the waiting ones,
// removes leftover containers and forgets answers nobody read.
func (s *Server) sweepSQL(ctx context.Context) error {
	if err := s.Store.ForgetSQLResults(ctx, s.now()); err != nil {
		return err
	}
	runs, err := s.Store.ListActiveSQLRuns(ctx)
	if err != nil {
		return err
	}
	going := map[runSlot]bool{}
	for _, run := range runs {
		if run.State != store.RunRunning {
			continue
		}
		if !run.DeadlineAt.After(s.now()) {
			reason := reasonRunNoResult
			if run.JobReadAt != nil {
				reason = string(backup.ReasonTimeout)
			}
			s.finishSQL(run, nil, store.SQLFinish{Reason: reason})
			continue
		}
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return err
		}
		going[slotOf(sqlContainer(db))] = true
	}
	for _, run := range runs {
		if run.State == store.RunQueued {
			if err := s.startSQL(ctx, run, going); err != nil {
				return err
			}
		}
	}
	return s.sweepSQLContainers(ctx, going)
}

func (s *Server) startSQL(ctx context.Context, run store.SQLRun, going map[runSlot]bool) error {
	db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
	if err != nil {
		return err
	}
	slot := slotOf(sqlContainer(db))
	if going[slot] || !s.databaseRuns.take(slot) {
		return nil // the container before it is still being removed
	}
	wait, reason, work, err := s.tryStartSQL(ctx, db, run)
	if work != nil {
		going[slot] = true
		s.inSlot(slot, work)
		return nil
	}
	s.databaseRuns.release(slot)
	switch {
	case err != nil:
		// One database's trouble does not hold up the others.
		s.logger().Error("SQL run start failed", "run", run.ID.String(), "sqlstate", dbErrCode(err))
		return nil
	case reason != "":
		s.finishSQL(run, nil, store.SQLFinish{Reason: reason})
		return nil
	case wait != run.Wait:
		err = s.Store.SetSQLRunWait(ctx, run.ID, wait)
	}
	s.wakeLater(sqlRetryPause)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// wakeLater sweeps again after pause: somebody waits for a SQL run.
func (s *Server) wakeLater(pause time.Duration) { time.AfterFunc(pause, s.wakeDatabases) }

// tryStartSQL marks run as running and returns the work that sends it, or
// says why it waits, or why it can never start. The caller holds the slot.
func (s *Server) tryStartSQL(ctx context.Context, db store.Database, run store.SQLRun) (wait, reason string, work func() bool, err error) {
	switch {
	case db.Gone:
		return "", reasonMoveGone, nil, nil
	case s.now().Sub(run.CreatedAt) > sqlWaitLimit:
		return "", reasonRunWaited, nil, nil
	}
	host, err := s.Store.GetHost(ctx, db.HostID)
	if errors.Is(err, store.ErrNotFound) {
		return "", reasonRunHostGone, nil, nil
	}
	if err != nil {
		return "", "", nil, err
	}
	if reason, err = s.sqlBlocked(ctx, db, host); err != nil || reason != "" {
		return "", reason, nil, err
	}
	if ok, err := s.mayStillRunSQL(ctx, db, run); err != nil || !ok {
		return "", reasonSQLRole, nil, err
	}
	databaseURL, seen, reason, err := s.sqlSeen(ctx, db, run.Writes())
	if err != nil || reason != "" {
		return "", reason, nil, err
	}
	if seen != run.SeenHash {
		return "", reasonSQLChanged, nil, nil
	}
	if run.RequestHash != nil {
		access, err := s.Store.GetSQLRequest(ctx, run.RequestHash)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", "", nil, err
		}
		if err != nil || access.StateAt(s.now()) != store.RequestApproved {
			return "", reasonSQLNoAccess, nil, nil
		}
	}
	if wait, err = s.sqlRoom(ctx, host.ID); err != nil || wait != "" {
		return wait, "", nil, err
	}
	token, jobHash, err := secret.NewToken()
	if err != nil {
		return "", "", nil, err
	}
	task, err := s.sqlTask(sqlContainer(db), host, databaseURL, token)
	if err != nil {
		return "", "", nil, err
	}
	now, taskID := s.now(), uuid.New()
	// Getting the image can take minutes the first time. Once the program has
	// its statements it has sqlAnswerLimit.
	deadline := now.Add(time.Duration(task.timeoutSec+resultMarginSec) * time.Second)
	start := store.SQLStart{JobHash: jobHash, TaskID: &taskID, StartedAt: &now, DeadlineAt: &deadline}
	err = s.Store.StartSQLRun(ctx, run.ID, host.ID, start)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", nil, nil // ended meanwhile
	}
	if err != nil {
		return "", "", nil, err
	}
	run.HostID, run.SQLStart, run.State = host.ID, start, store.RunRunning
	return "", "", func() bool { return s.performSQL(context.WithoutCancel(ctx), db, host, run, task) }, nil
}

// mayStillRunSQL says whether the person of a waiting run still has the role
// for it. The run may have waited for minutes.
func (s *Server) mayStillRunSQL(ctx context.Context, db store.Database, run store.SQLRun) (bool, error) {
	if run.UserID == nil {
		return false, nil
	}
	err := authz.Authorize(authz.WithLookup(ctx, s.lookup), *run.UserID, db.ProjectID, authz.CapMembers)
	var denied *authz.Denied
	if errors.As(err, &denied) {
		return false, nil
	}
	return err == nil, err
}

// sqlBlocked is why no SQL can run on db's host now, or "".
func (s *Server) sqlBlocked(ctx context.Context, db store.Database, host store.Host) (string, error) {
	blocks, err := s.runBlocks(ctx, db.ProjectID, db.ProjectSlug, host, db.DatabaseSettings)
	switch {
	case err != nil:
		return "", err
	case len(blocks) > 0:
		return blocks[0], nil
	case s.hostStatus(host) != "online":
		return reasonRunHostOffline, nil
	}
	return "", nil
}

// sqlRoom is what a SQL run on the host waits for, or "". On a small host it
// waits for a backup, a test or a restore; elsewhere it runs beside them.
func (s *Server) sqlRoom(ctx context.Context, hostID uuid.UUID) (string, error) {
	stats, err := s.Store.HostResourceStats(ctx, store.ResourceMem, []uuid.UUID{hostID}, s.now())
	if err != nil {
		return "", err
	}
	if len(stats) > 0 && stats[0].Last < sqlMemoryMB<<20+backupMemoryLeft {
		return waitMemory, nil
	}
	if len(stats) > 0 && stats[0].Long.AvgTotal >= backupSmallHost {
		return "", nil
	}
	runs, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		return "", err
	}
	for _, r := range runs {
		if r.HostID == hostID && r.State == store.RunRunning {
			return waitHostBusy, nil
		}
	}
	return "", nil
}

// sqlGoing says whether SQL is waiting or running on the database, which a
// restore or a move must not touch meanwhile.
func (s *Server) sqlGoing(ctx context.Context, databaseID uuid.UUID) (bool, error) {
	runs, err := s.Store.ListActiveSQLRuns(ctx)
	for _, r := range runs {
		if r.DatabaseID == databaseID {
			return true, err
		}
	}
	return false, err
}

// sqlTask builds the task of a SQL run. It holds the login and where the
// statements are, never the statements.
func (s *Server) sqlTask(db store.Database, host store.Host, databaseURL, token string) (backupTaskFrame, error) {
	link, err := url.Parse(s.AgentWSURL)
	if err != nil || link.Host == "" {
		return backupTaskFrame{}, errors.New("the agent address is not set")
	}
	link = &url.URL{Scheme: strings.Replace(link.Scheme, "ws", "http", 1), Host: link.Host, Path: sqlJobURL}
	img, err := runSpec(db.Name, db.DatabaseSettings, sqlOn(host.ID), sqlTaskLimit)
	if err != nil {
		return backupTaskFrame{}, err
	}
	env := map[string]string{
		backup.EnvMode: backup.ModeQuery, backup.EnvTimeoutSec: strconv.Itoa(int(sqlTaskLimit / time.Second)),
		backup.EnvAPILink: link.String(), backup.EnvAPIToken: token, backup.EnvDatabaseURL: databaseURL,
	}
	hidden := map[string]bool{backup.EnvAPIToken: true, backup.EnvDatabaseURL: true}
	if password := urlPassword(databaseURL); password != "" {
		env[backup.EnvPassword], hidden[backup.EnvPassword] = password, true
	}
	return s.taskFrame(db, host, img, env, hidden)
}

// urlPassword is the password in a connection URL, for redaction, or "".
func urlPassword(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return ""
	}
	if password, _ := u.User.Password(); !strings.ContainsAny(password, "\r\n\x00") {
		return password
	}
	return ""
}

// performSQL sends a started run's task, ends the run if its answer did not,
// and removes the container. It reports whether the run ended.
func (s *Server) performSQL(ctx context.Context, db store.Database, host store.Host, run store.SQLRun, task backupTaskFrame) bool {
	wait, cancel := context.WithTimeout(ctx, time.Duration(task.timeoutSec+resultMarginSec)*time.Second)
	defer cancel()
	res, err := s.Hub.ImageWithID(wait, host, imageKind("deploy"), task.spec, task.timeoutSec, *run.TaskID)
	var call *agentws.CallError
	if errors.As(err, &call) && !call.FromResult {
		reason := refusedRunReason(call.Cause)
		switch {
		case call.MaybeSent, call.Code == "timeout":
			return false
		case call.Agent == "busy":
			s.logSQLErr("SQL run requeue not stored", run, s.Store.RequeueSQLRun(ctx, run.ID, waitHostBusy))
			s.wakeLater(sqlRetryPause)
			return false
		case call.Code == "unavailable":
			reason = reasonRunHostOffline
		}
		// The host never got the task, so there is no container.
		s.finishSQL(run, nil, store.SQLFinish{Reason: reason})
		s.logSQLErr("SQL run cleanup not stored", run, s.Store.SQLRunCleaned(ctx, run.ID))
		return true
	}
	s.finishSQL(run, nil, sqlFinish(takeDeploy(res, err, task.forms)))
	s.Hub.AckResult(run.HostID, *run.TaskID)
	s.cleanSQL(ctx, db, run)
	return true
}

// sqlFinish is the end of a run whose answer never came, from what the host
// says about its container. After an answer it changes nothing.
func sqlFinish(got imageCall) store.SQLFinish {
	fin, _ := runFinish(store.DatabaseRun{Kind: sqlRunKind}, got, false)
	if fin.Reason == "" {
		fin.Reason = reasonRunNoResult
	}
	return store.SQLFinish{Reason: fin.Reason}
}

// finishSQL ends a run unless it has ended. With a jobHash it is the
// container's own write, and ended is false when it may not write.
//
// A change whose statements were read and whose answer never came may be kept:
// only the container knew.
func (s *Server) finishSQL(run store.SQLRun, jobHash []byte, fin store.SQLFinish) (ended bool) {
	err := s.settle(func(ctx context.Context) error {
		if jobHash == nil && run.Kind == backup.QueryChange {
			now, err := s.Store.GetSQLRun(ctx, run.ID)
			if err != nil {
				return err
			}
			if now.JobReadAt != nil {
				fin = store.SQLFinish{Reason: string(backup.ReasonUnknown)}
			}
		}
		err := s.Store.FinishSQLRun(ctx, run.ID, jobHash, fin, s.now())
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		ended = err == nil
		return err
	})
	s.logSQLErr("SQL run result not stored", run, err)
	return ended
}

func (s *Server) logSQLErr(msg string, run store.SQLRun, err error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger().Error(msg, "run", run.ID.String(), "sqlstate", dbErrCode(err))
	}
}

func (s *Server) cleanSQL(ctx context.Context, db store.Database, run store.SQLRun) bool {
	if !s.containerGone(ctx, sqlContainer(db), sqlOn(run.HostID)) {
		return false
	}
	err := s.Store.SQLRunCleaned(ctx, run.ID)
	s.logSQLErr("SQL run cleanup not stored", run, err)
	return err == nil
}

// sweepSQLContainers repeats removals that failed, never while a run in the
// same slot is going, whose container has the same name.
func (s *Server) sweepSQLContainers(ctx context.Context, going map[runSlot]bool) error {
	left, err := s.Store.ListSQLCleanups(ctx)
	if err != nil {
		return err
	}
	for _, run := range left {
		host, err := s.Store.GetHost(ctx, run.HostID)
		if err != nil {
			return err
		}
		if host.RevokedAt == nil && s.hostStatus(host) != "online" {
			continue
		}
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return err
		}
		slot := slotOf(sqlContainer(db))
		if going[slot] || !s.databaseRuns.take(slot) {
			continue
		}
		s.inSlot(slot, func() bool { return s.cleanSQL(context.WithoutCancel(ctx), db, run) })
	}
	return nil
}

// lateSQL settles a SQL run from a result that no waiter took, after an API
// restart for example. The sweep removes the container.
func (s *Server) lateSQL(ctx context.Context, hostID, taskID uuid.UUID, res agentws.LiveResult, callErr error) (found bool, err error) {
	run, err := s.Store.SQLRunByTask(ctx, hostID, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	s.finishSQL(run, nil, sqlFinish(takeDeploy(res, callErr, nil)))
	s.wakeDatabases()
	return true, nil
}

// --- the container's own two calls -----------------------------------------

// sqlJobHash is the hash of the request's one-time token. ok is false after it
// answered. The token travels in this header only.
func sqlJobHash(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !requestIDPattern.MatchString(token) {
		writeCode(w, "not_found", "not found")
		return nil, false
	}
	return secret.Hash(token), true
}

// sqlQuery is what the container of run is told to do. The API reads its
// answer against this and never against anything the host says.
func sqlQuery(run store.SQLRun) backup.Query {
	return backup.Query{V: 1, Kind: run.Kind, SQL: run.SQL, RefusePrivileged: run.Agent(), RefuseDeploybot: run.Agent()}
}

// handleSQLJobGet is GET /v1/sql-jobs/current: the statements of the run whose
// token this is, once.
func (s *Server) handleSQLJobGet(w http.ResponseWriter, r *http.Request) {
	hash, ok := sqlJobHash(w, r)
	if !ok {
		return
	}
	now := s.now()
	run, err := s.Store.TakeSQLJob(r.Context(), hash, now, now.Add(sqlAnswerLimit))
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.wakeLater(sqlAnswerLimit + time.Second)
	body, err := json.Marshal(sqlQuery(run))
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// sqlRows is what is sealed until the person or the agent reads it.
type sqlRows struct {
	Statements []backup.Statement `json:"statements,omitempty"`
	Tables     []backup.SQLTable  `json:"tables,omitempty"`
	TablesCut  bool               `json:"tables_cut,omitempty"`
}

// handleSQLJobPut is PUT /v1/sql-jobs/current: the answer, once. It ends the
// run, also when the answer is not one the program could have sent.
func (s *Server) handleSQLJobPut(w http.ResponseWriter, r *http.Request) {
	hash, ok := sqlJobHash(w, r)
	if !ok {
		return
	}
	run, err := s.Store.SQLRunByJob(r.Context(), hash, s.now())
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, backup.MaxAnswerBody))
	var tooLong *http.MaxBytesError
	if err != nil && !errors.As(err, &tooLong) {
		writeCode(w, "bad_request", "the body was cut off") // it may send it again
		return
	}
	fin, err := s.sqlAnswer(run, body, err)
	if err != nil {
		s.logger().Error("SQL answer not sealed", "run", run.ID.String())
		writeCode(w, "error", "internal error")
		return
	}
	if !s.finishSQL(run, hash, fin) {
		writeCode(w, "not_found", "not found")
		return
	}
	if run.RequestHash != nil && (fin.Reason == string(backup.ReasonPrivileged) || fin.Reason == string(backup.ReasonDeploybot)) {
		s.endSQLAccess(context.WithoutCancel(r.Context()), run.RequestHash, "login")
	}
	w.WriteHeader(http.StatusNoContent)
}

// sqlAnswer is the end of run that its container's answer gives. readErr says
// that the body was too long.
func (s *Server) sqlAnswer(run store.SQLRun, body []byte, readErr error) (store.SQLFinish, error) {
	a, err := backup.ParseAnswer(body, sqlQuery(run))
	if readErr != nil || err != nil {
		if run.Kind == backup.QueryChange {
			return store.SQLFinish{Reason: string(backup.ReasonUnknown)}, nil
		}
		return store.SQLFinish{Reason: reasonSQLAnswer}, nil
	}
	fin := store.SQLFinish{Reason: string(a.Reason), Code: a.Code, Message: strings.ToValidUTF8(strings.ReplaceAll(a.Message, "\x00", ""), ""),
		Statement: a.Statement, Position: a.Position, Unguarded: a.Unguarded}
	if a.Privileged || loginKnown[a.Reason] {
		fin.Privileged = &a.Privileged
	}
	for _, st := range a.Statements {
		fin.Statements = append(fin.Statements, store.SQLStatement{Rows: len(st.Rows), Cut: st.Cut, Affected: st.Affected, MS: st.MS})
	}
	if len(a.Statements)+len(a.Tables) == 0 {
		return fin, nil
	}
	rows, err := json.Marshal(sqlRows{Statements: a.Statements, Tables: a.Tables, TablesCut: a.TablesCut})
	if err != nil {
		return fin, err
	}
	nonce, ciphertext, err := s.Secrets.Seal(seal.SQLResultAAD(run.ID.String()), rows)
	fin.Result = &store.SealedResult{Nonce: nonce, Ciphertext: ciphertext, Until: s.now().Add(sqlResultTTL)}
	return fin, err
}

// loginKnown is the reasons after which the program has looked at the login.
var loginKnown = map[backup.Reason]bool{
	"": true, backup.ReasonFailed: true, backup.ReasonStatementTimeout: true, backup.ReasonRowTooBig: true, backup.ReasonEnded: true,
	backup.ReasonEncoding: true,
}

// takeSQLRows opens and deletes the rows of a run. They are gone when nil.
func (s *Server) takeSQLRows(ctx context.Context, runID uuid.UUID) (*sqlRows, error) {
	sealed, err := s.Store.TakeSQLResult(ctx, runID, s.now())
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.Secrets.Open(seal.SQLResultAAD(runID.String()), sealed.Nonce, sealed.Ciphertext)
	if err != nil {
		return nil, errDecrypt
	}
	var rows sqlRows
	if err := json.Unmarshal(plain, &rows); err != nil {
		return nil, fmt.Errorf("SQL result of run %s cannot be read", runID)
	}
	return &rows, nil
}
