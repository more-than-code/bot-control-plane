package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
	"github.com/more-than-code/product-kit/server/ratelimit"
)

// SQL requests (api-v1 v1.129, docs/spec-sql-runs.md, "Agents"): an agent asks
// to read one database, and the person allows its own connection to do so for
// 30 minutes, with a passkey, on the page /sql/<id>.

const (
	sqlPage = "/sql/"
	// sqlProbeWait is how long a request waits for the check of its login.
	sqlProbeWait = 40 * time.Second
	sqlProbePoll = 300 * time.Millisecond

	msgSQLKind        = "kind must be access"
	msgSQLReason      = "say why in reason: at most 200 characters of plain text"
	msgSQLPrivileged  = "the database's login can reach outside the database (a superuser, or one that may run programs or use files on the database server), so no agent reads through it. Ask the person to add a login that can only read as read_url_ref in the database's settings, then ask again"
	msgSQLProbeSlow   = "the check of the login is still going; the first one on a host also fetches a program. Ask again in a minute"
	msgSQLProbeFailed = "the database cannot be read now: "
	msgSQLSeen        = "the database's settings or its secret changed since the agent asked; have it ask again"
	msgSQLAllow       = "confirm with your passkey to let the agent read"
)

var sqlRequestRule = ratelimit.Rule{Kind: "sql-request", Window: time.Hour, Limit: 20}

func purposeSQLRequest(hash []byte) string { return purposeSQL + hex.EncodeToString(hash) }

// requestHandle names a request to the person who made it (requestHandlePattern).
func requestHandle(hash []byte) string { return "h-" + hex.EncodeToString(hash) }

// handleSQLRequestCreate is POST /v1/projects/{id}/sql-requests {"kind",
// "database","reason"}, for an agent with a connection of its own. It opens
// nothing until the person approves it.
func (s *Server) handleSQLRequestCreate(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, authz.CapMembers); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, audit.ActionSQLAccessRequest, err)
		return
	}
	if !p.agent() || p.Session.GrantID == nil {
		writeCode(w, "forbidden", "only an agent connected over MCP asks for this; you can run SQL on the database's SQL page")
		return
	}
	prefix, ok := consolePagePrefix(s.ConsoleOrigin, sqlPage)
	if !ok {
		writeCode(w, "unavailable", errPasskeysOrigin)
		return
	}
	var body struct {
		Kind     string `json:"kind"`
		Database string `json:"database"`
		Reason   string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	switch {
	case body.Kind != store.SQLRequestAccess:
		writeCode(w, "bad_request", msgSQLKind)
		return
	case reason == "" || !reasonOK(reason):
		writeCode(w, "bad_request", msgSQLReason)
		return
	}
	db, err := s.Store.GetDatabase(r.Context(), id, body.Database)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if ok, wait := s.limitAllow(r.Context(), &s.sqlLimits, sqlRequestRule, p.User.ID.String()); !ok {
		writeRetryLimited(w, wait)
		return
	}
	seen, ok := s.sqlLoginForAgents(w, r, p, db)
	if !ok {
		return
	}
	plain, hash, err := secret.NewToken()
	if err != nil {
		s.logger().Error("SQL request id failed")
		writeCode(w, "error", "internal error")
		return
	}
	now := s.now()
	expires := now.Add(store.SQLRequestTTL)
	login, _ := sqlLogin(db)
	err = s.Store.CreateSQLRequest(r.Context(), hash, store.SQLRequest{
		RequestMeta: store.RequestMeta{UserID: p.User.ID, ProjectID: id, Reason: reason, CreatedAt: now, ExpiresAt: expires},
		DatabaseID:  db.ID, GrantID: *p.Session.GrantID, Kind: store.SQLRequestAccess, Login: login, SeenHash: seen,
	})
	if errors.Is(err, store.ErrTooManySQLRequests) {
		writeCode(w, "conflict", err.Error())
		return
	}
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), p, store.AuditRow{
		ProjectID: idPtr(id), Action: audit.ActionSQLAccessRequest,
		Detail: map[string]any{"name": db.Name, "request": auditRequestRef(hash), "login": login},
	})
	writeOK(w, http.StatusCreated, map[string]any{
		"request_id": plain, "url": prefix + plain, "code": unlockCode(hash), "expires_at": expires.UTC(),
	})
}

// sqlLoginForAgents checks that agents may read db through the login that
// reads use, and names that login. When no run has seen the login it starts
// one and waits for it. It writes the refusal.
func (s *Server) sqlLoginForAgents(w http.ResponseWriter, r *http.Request, p principal, db store.Database) (seen string, ok bool) {
	shut, err := s.ownDatabaseShut(r.Context(), db)
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	if shut {
		writeCode(w, "forbidden", msgSQLOwn)
		return "", false
	}
	_, seen, reason, err := s.sqlSeen(r.Context(), db)
	if err == nil && reason == "" {
		reason, err = s.sqlBlockedNow(r.Context(), db)
	}
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	if reason != "" {
		writeCode(w, "conflict", msgSQLProbeFailed+sqlReason(reason).Msg)
		return "", false
	}
	privileged, err := s.Store.LoginPrivileged(r.Context(), db.ID, seen)
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	if privileged != nil && !*privileged {
		return seen, true // every run looks again
	}
	probe := s.newSQLRun(p, db, backup.QueryTables, "", seen)
	row := store.AuditRow{ProjectID: idPtr(db.ProjectID), HostID: idPtr(db.HostID), Action: audit.ActionSQLRun, Detail: map[string]any{"name": db.Name, "kind": probe.Kind}}
	if !s.addSQLRun(w, r, p, probe, row) {
		return "", false
	}
	probe, err = s.waitSQLRun(r.Context(), probe.ID)
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	if _, err := s.Store.TakeSQLResult(r.Context(), probe.ID, s.now()); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return "", false
	}
	switch {
	case probe.FinishedAt == nil:
		writeCode(w, "conflict", msgSQLProbeSlow)
	case probe.Reason == string(backup.ReasonPrivileged):
		writeCode(w, "forbidden", msgSQLPrivileged)
	case probe.Reason == string(backup.ReasonDeploybot):
		writeCode(w, "forbidden", msgSQLOwn)
	case probe.Reason != "":
		writeCode(w, "conflict", msgSQLProbeFailed+sqlReason(probe.Reason).Msg)
	default:
		return seen, true
	}
	return "", false
}

// waitSQLRun waits up to sqlProbeWait for the run to end and returns it as it
// then is.
func (s *Server) waitSQLRun(ctx context.Context, id uuid.UUID) (store.SQLRun, error) {
	end := time.NewTimer(sqlProbeWait)
	defer end.Stop()
	tick := time.NewTicker(sqlProbePoll)
	defer tick.Stop()
	for {
		run, err := s.Store.GetSQLRun(ctx, id)
		if err != nil || run.FinishedAt != nil {
			return run, err
		}
		select {
		case <-ctx.Done():
			return run, ctx.Err()
		case <-end.C:
			return run, nil
		case <-tick.C:
		}
	}
}

type sqlRequestView struct {
	RequestID string    `json:"request_id"`
	ProjectID uuid.UUID `json:"project_id"`
	Kind      string    `json:"kind"`
	Database  string    `json:"database"`
	State     string    `json:"state"`
	Code      string    `json:"code"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	// Until is when an approved access ends, EndedAt when it ended early.
	Until   *time.Time `json:"until"`
	EndedAt *time.Time `json:"ended_at"`
}

func (s *Server) viewSQLRequest(id string, req store.SQLRequest) sqlRequestView {
	return sqlRequestView{
		RequestID: id, ProjectID: req.ProjectID, Kind: req.Kind, Database: req.DatabaseName, State: req.StateAt(s.now()), Code: unlockCode(req.Hash),
		Reason: req.Reason, CreatedAt: req.CreatedAt.UTC(), ExpiresAt: req.ExpiresAt.UTC(), Until: utcPtr(req.AllowedUntil), EndedAt: utcPtr(req.EndedAt),
	}
}

func (s *Server) loadOwnSQL(w http.ResponseWriter, r *http.Request, consoleOnly bool) (ownedRequest[store.SQLRequest], bool) {
	return loadOwnRequest(s, w, r, s.Store.GetSQLRequest, authz.CapMembers, consoleOnly)
}

// openSQLRequest is loadOwnSQL for a yes to a request that is still open and
// whose database and login are what the page showed. It writes the refusal.
func (s *Server) openSQLRequest(w http.ResponseWriter, r *http.Request) (ownedRequest[store.SQLRequest], store.Database, bool) {
	own, ok := s.loadOwnSQL(w, r, true)
	if !ok {
		return own, store.Database{}, false
	}
	if err := own.req.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return own, store.Database{}, false
	}
	db, err := s.Store.DatabaseByID(r.Context(), own.req.DatabaseID)
	if err != nil {
		s.writeErr(w, err, false)
		return own, db, false
	}
	stop, _, err := s.sqlRequestStop(r.Context(), db, own.req)
	if err != nil {
		s.fail(w, err)
		return own, db, false
	}
	if stop != "" {
		writeCode(w, "conflict", stop)
		return own, db, false
	}
	return own, db, true
}

// sqlRequestStop is why the request can no longer be allowed, or "", with the
// login as it is now.
func (s *Server) sqlRequestStop(ctx context.Context, db store.Database, req store.SQLRequest) (string, sqlLoginView, error) {
	_, seen, _, err := s.sqlSeen(ctx, db)
	if err != nil {
		return "", sqlLoginView{}, err
	}
	login, err := s.viewSQLLogin(ctx, db, seen)
	if err != nil {
		return "", login, err
	}
	shut, err := s.ownDatabaseShut(ctx, db)
	switch {
	case err != nil:
		return "", login, err
	case seen != req.SeenHash:
		return msgSQLSeen, login, nil
	case shut:
		return msgSQLOwn, login, nil
	case login.Privileged != nil && *login.Privileged:
		return msgSQLPrivileged, login, nil
	}
	return "", login, nil
}

// handleSQLRequestGet is GET /v1/sql-requests/{request_id}, for the asking
// person's sessions, agents included.
func (s *Server) handleSQLRequestGet(w http.ResponseWriter, r *http.Request) {
	if own, ok := s.loadOwnSQL(w, r, false); ok {
		writeOK(w, http.StatusOK, s.viewSQLRequest(own.id, own.req))
	}
}

// handleSQLRequestPage is GET /v1/sql-requests/{request_id}/page. The
// connection's name and the reason are its own words.
func (s *Server) handleSQLRequestPage(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSQL(w, r, true)
	if !ok {
		return
	}
	req := own.req
	db, err := s.Store.DatabaseByID(r.Context(), req.DatabaseID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	project, err := s.Store.GetProject(r.Context(), req.ProjectID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	org, err := s.Store.GetOrg(r.Context(), project.OrgID)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	stop, login, err := s.sqlRequestStop(r.Context(), db, req)
	if err != nil {
		s.fail(w, err)
		return
	}
	type client struct {
		Name        string     `json:"name"`
		ConnectedAt time.Time  `json:"connected_at"`
		LastUsedAt  *time.Time `json:"last_used_at"`
		New         bool       `json:"new"` // younger than a day
	}
	writeOK(w, http.StatusOK, struct {
		sqlRequestView
		ProjectName string       `json:"project_name"`
		OrgName     string       `json:"org_name"`
		Login       sqlLoginView `json:"login"`
		// Blocked is why it cannot be allowed any more, or "".
		Blocked string `json:"blocked"`
		Minutes int    `json:"minutes"`
		Client  client `json:"client"`
	}{
		s.viewSQLRequest(own.id, req), project.Name, org.Name, login, stop, int(store.SQLAccessFor / time.Minute),
		client{req.ClientName, req.ConnectedAt.UTC(), req.LastUsedAt, s.now().Sub(req.ConnectedAt) < newConnection},
	})
}

// handleSQLRequestChallenge is POST /v1/sql-requests/{request_id}/challenge.
func (s *Server) handleSQLRequestChallenge(w http.ResponseWriter, r *http.Request) {
	if own, _, ok := s.openSQLRequest(w, r); ok {
		s.startPrompt(w, r, own.p, purposeSQLRequest(own.hash), nil)
	}
}

// handleSQLRequestApprove is POST /v1/sql-requests/{request_id}/approve
// {"credential"}: the connection may read the database from now for
// store.SQLAccessFor.
func (s *Server) handleSQLRequestApprove(w http.ResponseWriter, r *http.Request) {
	own, db, ok := s.openSQLRequest(w, r)
	if !ok {
		return
	}
	var body struct {
		Credential json.RawMessage `json:"credential"`
	}
	if !decodeOptionalJSON(w, r, &body) {
		return
	}
	if !s.finishPrompt(w, r, own.p, purposeSQLRequest(own.hash), body.Credential, msgSQLAllow) {
		return
	}
	ctx := context.WithoutCancel(r.Context())
	req, err := s.Store.ApproveSQLAccess(ctx, own.hash, own.p.User.ID, s.now())
	if !s.requestWriteErr(w, err, "") {
		return
	}
	s.auditOK(ctx, own.p, store.AuditRow{
		ProjectID: idPtr(req.ProjectID), Action: audit.ActionSQLAccessApprove,
		Detail: map[string]any{"name": db.Name, "request": auditRequestRef(own.hash), "client": req.ClientName, "login": req.Login, "until": req.AllowedUntil.UTC().Format(time.RFC3339)},
	})
	writeOK(w, http.StatusOK, s.viewSQLRequest(own.id, req))
}

// handleSQLRequestDecline is POST /v1/sql-requests/{request_id}/decline. It
// needs no passkey: it changes nothing.
func (s *Server) handleSQLRequestDecline(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSQL(w, r, true)
	if !ok {
		return
	}
	if err := own.req.OpenErr(s.now()); err != nil {
		writeCode(w, "conflict", err.Error())
		return
	}
	if !s.requestWriteErr(w, s.Store.DeclineSQLRequest(r.Context(), own.hash, own.p.User.ID, s.now()), "") {
		return
	}
	s.auditOK(context.WithoutCancel(r.Context()), own.p, store.AuditRow{
		ProjectID: idPtr(own.req.ProjectID), Action: audit.ActionSQLAccessDecline,
		Detail: map[string]any{"name": own.req.DatabaseName, "request": auditRequestRef(own.hash)},
	})
	writeOK(w, http.StatusOK, map[string]any{"state": store.RequestDeclined})
}

// handleSQLRequestEnd is POST /v1/sql-requests/{request_id}/end: the person
// ends an open access. It needs no passkey, because it only closes.
func (s *Server) handleSQLRequestEnd(w http.ResponseWriter, r *http.Request) {
	own, ok := s.loadOwnSQL(w, r, true)
	if !ok {
		return
	}
	err := s.Store.EndSQLAccess(r.Context(), own.hash, s.now())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.fail(w, err)
		return
	}
	if err == nil {
		s.auditOK(context.WithoutCancel(r.Context()), own.p, sqlEndRow(own.req, "end_now"))
	}
	w.WriteHeader(http.StatusNoContent)
}

// endSQLAccess ends an open access because of why, for the person's record.
func (s *Server) endSQLAccess(ctx context.Context, hash []byte, why string) {
	access, err := s.Store.GetSQLRequest(ctx, hash)
	if err == nil {
		err = s.Store.EndSQLAccess(ctx, hash, s.now())
	}
	if errors.Is(err, store.ErrNotFound) {
		return
	}
	if err != nil {
		s.logger().Error("SQL access not ended", "sqlstate", dbErrCode(err))
		return
	}
	row := sqlEndRow(access, why)
	row.ActorUserID, row.Decision, row.Via = idPtr(access.UserID), audit.DecisionAllowed, audit.ViaMCP
	s.Audit.Record(ctx, row)
}

func sqlEndRow(access store.SQLRequest, why string) store.AuditRow {
	return store.AuditRow{ProjectID: idPtr(access.ProjectID), Action: audit.ActionSQLAccessEnd,
		Detail: map[string]any{"name": access.DatabaseName, "request": auditRequestRef(access.Hash), "reason": why}}
}

// endUserSQLAccess ends every open access the person approved. A failure is
// logged: the change that asked for it has already happened.
func (s *Server) endUserSQLAccess(ctx context.Context, p principal, why string) {
	ended, err := s.Store.EndUserSQLAccess(ctx, p.User.ID, s.now())
	if err != nil {
		s.logger().Error("open SQL access not ended", "sqlstate", dbErrCode(err))
		return
	}
	for _, access := range ended {
		s.auditOK(ctx, p, sqlEndRow(access, why))
	}
}
