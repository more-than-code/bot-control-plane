package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// The databases of a project and their backups (api-v1 v1.91, spec
// docs/spec-database-backup.md). database_runs.go does the runs. No answer,
// audit row or log line here holds a connection URL, a key or a link.

const (
	defaultRunList    = 20
	defaultKeepHourly = 2
	defaultKeepDaily  = 31

	msgDatabaseName     = "name must be 1 to 24 lowercase letters, digits and dashes, and not end in -, -prev or -old"
	msgDatabaseURLRef   = "url_ref must name a secret as <set>.<KEY>"
	msgDatabaseReadSame = "read_url_ref must name another secret than url_ref: the URL of a login that can only read"
	msgDatabaseReadRef  = "read_url_ref must name a secret as <set>.<KEY>, or be empty"
	msgDatabaseSQLName  = "a new database's name cannot end in -sql"
	msgDatabaseNoSecret = "no secret %s in this project; save the database URL there first"
	msgDatabasePlain    = "%s is a plain value; save the database URL as a secret, or have it take the password with ${KEY} from a secret of the same env set"
	msgDatabaseHost     = "the project needs deploy access to this host"
	msgDatabaseNetwork  = "network must be host or project"
	msgDatabaseNetworks = "networks must list shared networks, and only with network project"
	msgDatabaseSchemas  = "schemas must list 1 to 16 different schema names"
	msgDatabaseSchedule = "schedule must be {every: off or hourly}, {every: daily, at: HH:MM} or {every: weekly, at: HH:MM, day: monday to sunday}, in UTC"
	msgDatabaseKeep     = "keep.hourly_days must be 1 to 7 and keep.daily_days 1 to 90"
	msgDatabaseTest     = "test must be weekly or off"
	msgKeepStepUp       = "confirm with your passkey to keep backups for a shorter time"
	msgRemoveStepUp     = "confirm with your passkey to remove a database from backups"
	msgBackupGoing      = "a backup, test, restore or move of this database is already waiting or running"
	msgNothingToTest    = "this database has no stored backup yet"
)

var weekdays = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}

type scheduleBody struct {
	Every string `json:"every"`
	At    string `json:"at,omitempty"`
	Day   string `json:"day,omitempty"`
}

type keepBody struct {
	HourlyDays int `json:"hourly_days"`
	DailyDays  int `json:"daily_days"`
}

// databaseBody is a database's settings as people and agents write and read
// them. schedule, keep and test may be left out: hourly, 2 days and 31 days,
// and weekly.
type databaseBody struct {
	HostID uuid.UUID `json:"host_id"`
	URLRef string    `json:"url_ref"`
	// ReadURLRef (api-v1 v1.129) is a login that can only read, for SQL. Left
	// out, a database keeps the one it has; "" removes it.
	ReadURLRef *string       `json:"read_url_ref"`
	Network    string        `json:"network"`
	Networks   []string      `json:"networks"`
	Schemas    []string      `json:"schemas"`
	Schedule   *scheduleBody `json:"schedule"`
	Keep       *keepBody     `json:"keep"`
	// Test is how often the newest backup is tested: weekly or off.
	Test string `json:"test"`
}

func viewSettings(d store.DatabaseSettings) databaseBody {
	sched := scheduleBody{Every: d.Schedule.Every}
	if sched.Every == schedule.Daily || sched.Every == schedule.Weekly {
		sched.At = fmt.Sprintf("%02d:%02d", d.Schedule.At/60, d.Schedule.At%60)
	}
	if sched.Every == schedule.Weekly {
		sched.Day = weekdays[d.Schedule.Day]
	}
	read := ""
	if d.ReadURLSet != "" {
		read = d.ReadURLSet + "." + d.ReadURLKey
	}
	return databaseBody{HostID: d.HostID, URLRef: d.URLSet + "." + d.URLKey, ReadURLRef: &read, Network: d.Network, Networks: nonNilStrings(d.Networks),
		Schemas: nonNilStrings(d.Schemas), Schedule: &sched, Keep: &keepBody{d.KeepHourlyDays, d.KeepDailyDays}, Test: d.Test}
}

func (b scheduleBody) rule() (schedule.Rule, bool) {
	rule := schedule.Rule{Every: b.Every}
	timed := b.Every == schedule.Daily || b.Every == schedule.Weekly
	if timed != (b.At != "") || (b.Every == schedule.Weekly) != (b.Day != "") {
		return rule, false
	}
	if timed {
		at, err := time.Parse("15:04", b.At)
		if err != nil || len(b.At) != 5 {
			return rule, false
		}
		rule.At = at.Hour()*60 + at.Minute()
	}
	if b.Day != "" {
		if rule.Day = slices.Index(weekdays, b.Day); rule.Day < 0 {
			return rule, false
		}
	}
	return rule, rule.Valid()
}

// secretRef splits <set>.<KEY>.
func secretRef(ref string) (set, key string, ok bool) {
	set, key, ok = strings.Cut(ref, ".")
	return set, key, ok && catalog.ValidName(set) && catalog.ValidateEnvKey(key) == nil
}

// settings checks what needs no lookup. msg is "" for good settings.
func (b databaseBody) settings(name string) (out store.DatabaseSettings, msg string) {
	if !store.ValidDatabaseName(name) {
		return out, msgDatabaseName
	}
	set, key, ok := secretRef(b.URLRef)
	if !ok {
		return out, msgDatabaseURLRef
	}
	var readSet, readKey string
	if b.ReadURLRef != nil && *b.ReadURLRef != "" {
		if readSet, readKey, ok = secretRef(*b.ReadURLRef); !ok {
			return out, msgDatabaseReadRef
		}
	}
	if b.Network != store.DatabaseNetworkHost && b.Network != store.DatabaseNetworkProject {
		return out, msgDatabaseNetwork
	}
	if !backup.ValidSchemas(b.Schemas) {
		return out, msgDatabaseSchemas
	}
	rule := schedule.Rule{Every: schedule.Hourly}
	if b.Schedule != nil {
		if rule, ok = b.Schedule.rule(); !ok {
			return out, msgDatabaseSchedule
		}
	}
	keep := keepBody{defaultKeepHourly, defaultKeepDaily}
	if b.Keep != nil {
		keep = *b.Keep
	}
	if keep.HourlyDays < 1 || keep.HourlyDays > store.KeepHourlyDaysMax || keep.DailyDays < 1 || keep.DailyDays > store.KeepDailyDaysMax {
		return out, msgDatabaseKeep
	}
	test := b.Test
	if test == "" {
		test = store.TestWeekly
	}
	if test != store.TestWeekly && test != store.TestOff {
		return out, msgDatabaseTest
	}
	out = store.DatabaseSettings{HostID: b.HostID, URLSet: set, URLKey: key, ReadURLSet: readSet, ReadURLKey: readKey, Network: b.Network, Networks: b.Networks, Schemas: b.Schemas,
		Schedule: rule, KeepHourlyDays: keep.HourlyDays, KeepDailyDays: keep.DailyDays, Test: test}
	// The rule of a catalog entry's networks.
	if _, err := runSpec(name, out, store.DatabaseRun{Kind: store.RunBackup}, backupMinLimit); err != nil {
		return out, msgDatabaseNetworks
	}
	return out, ""
}

// databaseSettings checks b against the project as it is now. ok is false
// after it answered.
func (s *Server) databaseSettings(w http.ResponseWriter, ctx context.Context, projectID uuid.UUID, name string, b databaseBody) (store.DatabaseSettings, bool) {
	out, msg := b.settings(name)
	if msg == "" {
		old, err := s.Store.GetDatabase(ctx, projectID, name)
		switch {
		case errors.Is(err, store.ErrNotFound):
			if strings.HasSuffix(name, sqlSuffix) {
				msg = msgDatabaseSQLName
			}
		case err != nil:
			s.writeErr(w, err, false)
			return out, false
		case b.ReadURLRef == nil:
			out.ReadURLSet, out.ReadURLKey = old.ReadURLSet, old.ReadURLKey
		}
	}
	if msg == "" {
		var err error
		if msg, err = s.settingsProblem(ctx, projectID, out); err != nil {
			s.writeErr(w, err, false)
			return out, false
		}
	}
	if msg != "" {
		writeCode(w, "bad_request", msg)
		return out, false
	}
	return out, true
}

// settingsProblem is what the project lacks for settings, or "". A URL is a
// secret, or a plain value that takes one of the same set in with ${KEY}. A
// secret that has no value yet will do: a person may fill it later.
func (s *Server) settingsProblem(ctx context.Context, projectID uuid.UUID, d store.DatabaseSettings) (string, error) {
	level, err := s.Store.HostProjectAccess(ctx, projectID, d.HostID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if level != "deploy" {
		return msgDatabaseHost, nil
	}
	if d.ReadURLSet == d.URLSet && d.ReadURLKey == d.URLKey {
		return msgDatabaseReadSame, nil
	}
	for _, ref := range [][2]string{{d.URLSet, d.URLKey}, {d.ReadURLSet, d.ReadURLKey}} {
		if ref[0] == "" {
			continue
		}
		mats, err := s.Store.ListEnvMaterial(ctx, projectID, ref[0])
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		env, secret := map[string]string{}, map[string]bool{}
		for _, m := range mats {
			env[m.Key], secret[m.Key] = m.Plain, m.IsSecret
		}
		if _, ok := env[ref[1]]; !ok {
			return fmt.Sprintf(msgDatabaseNoSecret, ref[0]+"."+ref[1]), nil
		}
		if !catalog.TakesSecret(ref[1], env, secret) {
			return fmt.Sprintf(msgDatabasePlain, ref[0]+"."+ref[1]), nil
		}
	}
	return "", nil
}

// newDatabase is the row a write of settings hands to the store, with a key
// of its own in case the name is new.
func (s *Server) newDatabase(ctx context.Context, p principal, projectID uuid.UUID, name string, settings store.DatabaseSettings) (store.Database, error) {
	key, err := age.GenerateX25519Identity()
	if err != nil {
		return store.Database{}, err
	}
	now := s.now()
	db := store.Database{ID: uuid.New(), ProjectID: projectID, Name: name, DatabaseSettings: settings, Recipient: key.Recipient().String(),
		CreatedAt: now, CreatedBy: p.User.ID, UpdatedAt: now, UpdatedBy: p.User.ID}
	v, err := s.Secrets.Seal(ctx, seal.DatabaseKeyAAD(projectID.String(), db.ID.String()), []byte(key.String()))
	db.Nonce, db.Ciphertext, db.KeyVersion = v.Nonce, v.Ciphertext, v.KeyVersion
	return db, err
}

// keepsLess reports whether next keeps backups for a shorter time than old.
func keepsLess(old, next store.DatabaseSettings) bool {
	return next.KeepHourlyDays < old.KeepHourlyDays || next.KeepDailyDays < old.KeepDailyDays
}

// noted is a reason or wait code with its sentence.
type noted struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

func note(code string, texts map[string]string) *noted {
	if code == "" {
		return nil
	}
	return &noted{code, texts[code]}
}

type databaseRunView struct {
	ID        uuid.UUID `json:"id"`
	Kind      string    `json:"kind"`
	Trigger   string    `json:"trigger"`
	Via       string    `json:"via"`
	State     string    `json:"state"`
	Wait      *noted    `json:"wait"`
	Reason    *noted    `json:"reason"`
	ErrorCode string    `json:"error_code,omitempty"`
	// ReasonNames is the roles, extensions or tables that reason is about.
	ReasonNames []string `json:"reason_names"`
	// SourceRunID and SourceAt are the backup that a test or a restore reads.
	SourceRunID *uuid.UUID `json:"source_run_id"`
	SourceAt    *time.Time `json:"source_at"`
	// Checking: the outcome of a restore was lost, and Deploybot is finding
	// out which data the database holds.
	Checking bool `json:"checking"`
	// Services is what a restore stops.
	Services   []heldView `json:"services"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	// Bytes is the encrypted file's size, of a restore that of the safety
	// backup it made first. Stored: the file is there and can be restored.
	Bytes         int64 `json:"bytes"`
	Stored        bool  `json:"stored"`
	ServerVersion int   `json:"server_version"`
	Tables        int   `json:"tables"`
	Rows          int64 `json:"rows"`
	// SkippedCounts is how many tables were too large to count in time.
	SkippedCounts int `json:"skipped_counts"`
	// What the database holds and this backup does not. Of a restore,
	// OtherSchemas is what did not exist before it: restoring its safety
	// backup removes them.
	OtherSchemas     []string `json:"other_schemas"`
	OtherSchemaTotal int      `json:"other_schema_total"`
	LargeObjects     int      `json:"large_objects"`
	LogTail          []string `json:"log_tail"`
}

type heldView struct {
	Name     string `json:"name"`
	HostName string `json:"host_name"`
	// State is waiting, stopped, started, not_started, idle or left.
	State string `json:"state"`
}

func viewHeld(held []store.HeldService) []heldView {
	out := make([]heldView, len(held))
	for i, h := range held {
		out[i] = heldView{Name: h.Name, HostName: h.HostName, State: cmp.Or(h.State, "waiting")}
	}
	return out
}

func viewRun(run store.DatabaseRun) *databaseRunView {
	return &databaseRunView{
		Kind: run.Kind, ReasonNames: nonNilStrings(run.Names), SourceRunID: run.SourceRunID, SourceAt: utcPtr(run.SourceAt),
		Checking: run.Step == store.StepSettle && run.FinishedAt == nil, Services: viewHeld(run.Held),
		ID: run.ID, Trigger: run.Trigger, Via: run.Via, State: run.State, Wait: note(run.Wait, runWaits), Reason: note(run.Reason, runReasons), ErrorCode: run.Code,
		CreatedAt: run.CreatedAt.UTC(), StartedAt: utcPtr(run.StartedAt), FinishedAt: utcPtr(run.FinishedAt),
		Bytes: run.Bytes, Stored: usable(run), ServerVersion: run.ServerVersion, Tables: run.Tables, Rows: run.Rows, SkippedCounts: run.Skipped,
		OtherSchemas: nonNilStrings(run.OtherSchemas), OtherSchemaTotal: run.OtherTotal, LargeObjects: run.LargeObjects, LogTail: nonNilStrings(run.LogTail),
	}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

type databaseView struct {
	Name string `json:"name"`
	databaseBody
	HostName  string     `json:"host_name"`
	NextRunAt *time.Time `json:"next_run_at"`
	// LastRun is the newest backup, LastGood the newest good one.
	LastRun  *databaseRunView `json:"last_run"`
	LastGood *databaseRunView `json:"last_good"`
	// LastTest is the newest restore test, LastRestore the newest restore
	// into this database.
	LastTest    *databaseRunView `json:"last_test"`
	LastRestore *databaseRunView `json:"last_restore"`
	// Missing is what a backup needs and does not have.
	Missing   []noted   `json:"missing"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Server) viewDatabase(ctx context.Context, db store.Database) (databaseView, error) {
	v := databaseView{Name: db.Name, databaseBody: viewSettings(db.DatabaseSettings), NextRunAt: nextBackup(db), CreatedAt: db.CreatedAt.UTC(), UpdatedAt: db.UpdatedAt.UTC()}
	for kind, to := range map[string]**databaseRunView{store.RunTest: &v.LastTest, store.RunRestore: &v.LastRestore} {
		runs, err := s.Store.ListRuns(ctx, db.ID, kind, 1)
		if err != nil {
			return v, err
		}
		if len(runs) > 0 {
			*to = viewRun(runs[0])
		}
	}
	runs, err := s.Store.ListRuns(ctx, db.ID, store.RunBackup, runsRead)
	if err != nil {
		return v, err
	}
	for i, run := range runs {
		if i == 0 {
			v.LastRun = viewRun(run)
		}
		if run.State == store.RunSucceeded {
			v.LastGood = viewRun(run)
			break
		}
	}
	v.HostName, v.Missing, err = s.databaseMissing(ctx, db.OrgID, db.ProjectID, db.ProjectSlug, db.DatabaseSettings)
	return v, err
}

// databaseMissing is the host's name, for a project that may see it, and what
// a backup with these settings needs and does not have.
func (s *Server) databaseMissing(ctx context.Context, orgID, projectID uuid.UUID, slug string, d store.DatabaseSettings) (hostName string, missing []noted, err error) {
	missing = []noted{}
	switch _, err := s.Store.GetBackupStorage(ctx, orgID); {
	case errors.Is(err, store.ErrNotFound):
		missing = append(missing, *note(waitStorage, runWaits))
	case err != nil:
		return "", nil, err
	}
	host, err := s.Store.GetHost(ctx, d.HostID)
	if errors.Is(err, store.ErrNotFound) {
		return "", append(missing, *note(reasonRunHostGone, runReasons)), nil
	}
	if err != nil {
		return "", nil, err
	}
	blocks, err := s.runBlocks(ctx, projectID, slug, host, d)
	if err != nil {
		return "", nil, err
	}
	for _, code := range blocks {
		missing = append(missing, *note(code, runReasons))
	}
	if !slices.Contains(blocks, reasonRunAccess) && !slices.Contains(blocks, reasonRunHostGone) {
		hostName = host.Name
	}
	mats, err := s.Store.ListEnvMaterial(ctx, projectID, d.URLSet)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", nil, err
	}
	if !addressFilled(mats, d.URLKey) {
		missing = append(missing, *note(reasonRunSecret, runReasons))
	}
	return hostName, missing, nil
}

// addressFilled reports whether key has its value and, when it is plain, so do
// the keys it takes in. A secret address is not opened for this.
func addressFilled(mats []store.EnvMaterial, key string) bool {
	filled := map[string]bool{}
	address := ""
	for _, m := range mats {
		filled[m.Key] = !m.NeedsValue
		if m.Key == key && !m.IsSecret {
			address = m.Plain
		}
	}
	return filled[key] && !slices.ContainsFunc(catalog.RefNames(address), func(name string) bool { return !filled[name] })
}

// databaseCaller is a caller who holds capability on the route's project. A
// refused write is audited as action.
func (s *Server) databaseCaller(w http.ResponseWriter, r *http.Request, capability, action string) (principal, uuid.UUID, bool) {
	p, id, ok := s.catalogProject(w, r)
	if !ok {
		return p, id, false
	}
	if err := authz.Authorize(r.Context(), p.User.ID, id, capability); err != nil {
		s.deny(w, r, p, idPtr(id), nil, nil, action, err)
		return p, id, false
	}
	return p, id, true
}

func (s *Server) loadDatabase(w http.ResponseWriter, r *http.Request, projectID uuid.UUID) (store.Database, bool) {
	db, err := s.Store.GetDatabase(r.Context(), projectID, r.PathValue("name"))
	if err != nil {
		s.writeErr(w, err, false)
		return db, false
	}
	return db, true
}

// handleDatabaseList is GET /v1/projects/{id}/databases.
func (s *Server) handleDatabaseList(w http.ResponseWriter, r *http.Request) {
	_, id, ok := s.databaseCaller(w, r, authz.CapRead, "")
	if !ok {
		return
	}
	dbs, err := s.Store.ListDatabases(r.Context(), id)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	items := make([]databaseView, 0, len(dbs))
	for _, db := range dbs {
		v, err := s.viewDatabase(r.Context(), db)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		items = append(items, v)
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items})
}

// handleDatabaseGet is GET /v1/projects/{id}/databases/{name}.
func (s *Server) handleDatabaseGet(w http.ResponseWriter, r *http.Request) {
	_, id, ok := s.databaseCaller(w, r, authz.CapRead, "")
	if !ok {
		return
	}
	if db, ok := s.loadDatabase(w, r, id); ok {
		s.writeDatabase(w, r, http.StatusOK, db)
	}
}

func (s *Server) writeDatabase(w http.ResponseWriter, r *http.Request, status int, db store.Database) {
	v, err := s.viewDatabase(r.Context(), db)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	writeOK(w, status, v)
}

// handleDatabaseRuns is GET /v1/projects/{id}/databases/{name}/runs?limit=&stored=:
// the newest runs, at most 100. stored=true leaves only those that can be
// restored, however old.
func (s *Server) handleDatabaseRuns(w http.ResponseWriter, r *http.Request) {
	_, id, ok := s.databaseCaller(w, r, authz.CapRead, "")
	if !ok {
		return
	}
	limit := defaultRunList
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > runsRead {
			writeCode(w, "bad_request", "limit must be 1 to 100")
			return
		}
		limit = n
	}
	db, ok := s.loadDatabase(w, r, id)
	if !ok {
		return
	}
	var runs []store.DatabaseRun
	var err error
	switch r.URL.Query().Get("stored") {
	case "":
		runs, err = s.Store.ListRuns(r.Context(), db.ID, "", limit)
	case "true":
		runs, err = s.Store.ListStoredRuns(r.Context(), db.ID)
		runs = slices.DeleteFunc(runs, func(run store.DatabaseRun) bool { return !usable(run) })
		runs = runs[:min(limit, len(runs))]
	default:
		writeCode(w, "bad_request", "stored must be true")
		return
	}
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	items := make([]*databaseRunView, len(runs))
	for i, run := range runs {
		items[i] = viewRun(run)
	}
	writeOK(w, http.StatusOK, map[string]any{"items": items})
}

// handleDatabasePut is PUT /v1/projects/{id}/databases/{name}: add a database
// or replace its settings. The route refuses delegated sessions, which
// propose the same through a database request.
func (s *Server) handleDatabasePut(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionDatabasePut)
	if !ok {
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionDatabasePut, id) {
		return
	}
	name := r.PathValue("name")
	var body databaseBody
	if !decodeJSON(w, r, &body) {
		return
	}
	settings, ok := s.databaseSettings(w, r.Context(), id, name, body)
	if !ok || !s.keepAllowed(w, r, p, id, name, settings) {
		return
	}
	in, err := s.newDatabase(r.Context(), p, id, name, settings)
	if err != nil {
		s.secretWriteErr(w, err)
		return
	}
	db, created, err := s.Store.PutDatabase(r.Context(), in)
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.databaseSaved(r.Context(), p, db, created, "")
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	s.writeDatabase(w, r, status, db)
}

// keepAllowed asks for a passkey check when settings would delete backups of
// an existing database sooner.
func (s *Server) keepAllowed(w http.ResponseWriter, r *http.Request, p principal, projectID uuid.UUID, name string, settings store.DatabaseSettings) bool {
	old, err := s.Store.GetDatabase(r.Context(), projectID, name)
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	if err != nil {
		s.writeErr(w, err, false)
		return false
	}
	if !keepsLess(old.DatabaseSettings, settings) {
		return true
	}
	return s.passkeyChecked(w, r, p, store.AuditRow{ProjectID: idPtr(projectID), Action: audit.ActionDatabasePut, Detail: map[string]any{"name": name, "keep": "shorter"}}, msgKeepStepUp)
}

// databaseSaved audits a saved database and lets the sweep see it. request
// is the audit reference of the request that was approved, if any.
func (s *Server) databaseSaved(ctx context.Context, p principal, db store.Database, created bool, request string) {
	v := viewSettings(db.DatabaseSettings)
	detail := map[string]any{"name": db.Name, "created": created, "url_ref": v.URLRef, "read_url_ref": v.ReadURLRef, "network": v.Network, "networks": v.Networks, "schemas": v.Schemas,
		"schedule": v.Schedule, "keep": v.Keep, "test": v.Test}
	if request != "" {
		detail["request"] = request
	}
	s.auditOK(ctx, p, store.AuditRow{ProjectID: idPtr(db.ProjectID), HostID: idPtr(db.HostID), Action: audit.ActionDatabasePut, Detail: detail})
	s.wakeDatabases()
}

// handleDatabaseDelete is DELETE /v1/projects/{id}/databases/{name}. The
// stored copies go as each reaches its age.
func (s *Server) handleDatabaseDelete(w http.ResponseWriter, r *http.Request) {
	p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionDatabaseRemove)
	if !ok {
		return
	}
	if !s.projectChangeAllowed(w, r, p, audit.ActionDatabaseRemove, id) {
		return
	}
	db, ok := s.loadDatabase(w, r, id)
	if !ok {
		return
	}
	// A removed database keeps no newest copies: they all go in time, so this
	// asks for the same check as keeping them for less.
	row := store.AuditRow{ProjectID: idPtr(id), Action: audit.ActionDatabaseRemove, Detail: map[string]any{"name": db.Name}}
	if !s.passkeyChecked(w, r, p, row, msgRemoveStepUp) {
		return
	}
	if err := s.Store.RemoveDatabase(r.Context(), id, db.Name, p.User.ID, s.now()); err != nil {
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(r.Context(), p, row)
	writeOK(w, http.StatusOK, map[string]any{"removed": true})
}

// handleDatabaseBackup is POST /v1/projects/{id}/databases/{name}/backup, for
// the console and for agents: it reads the database and changes nothing.
func (s *Server) handleDatabaseBackup(w http.ResponseWriter, r *http.Request) {
	if p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionDatabaseBackup); ok {
		s.queueManual(w, r, p, id, store.RunBackup, audit.ActionDatabaseBackup)
	}
}

// handleDatabaseTest is POST /v1/projects/{id}/databases/{name}/test, for the
// console and for agents: it restores the newest backup into a Postgres of
// the run's own and never touches the database.
func (s *Server) handleDatabaseTest(w http.ResponseWriter, r *http.Request) {
	if p, id, ok := s.databaseCaller(w, r, authz.CapMembers, audit.ActionDatabaseTest); ok {
		s.queueManual(w, r, p, id, store.RunTest, audit.ActionDatabaseTest)
	}
}

// queueManual queues a run that p, whom the caller has authorized, asked for.
func (s *Server) queueManual(w http.ResponseWriter, r *http.Request, p principal, id uuid.UUID, kind, action string) {
	db, ok := s.loadDatabase(w, r, id)
	if !ok || !s.databaseJobsOn(w, db) {
		return
	}
	now := s.now()
	n, err := s.Store.CountManualRuns(r.Context(), db.ID, now.Add(-time.Hour))
	if err != nil {
		s.writeErr(w, err, false)
		return
	}
	if n >= limits.Count(s.limitValues(), limits.DatabaseManualRuns) {
		writeRetryLimited(w, 10*time.Minute)
		return
	}
	run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, Kind: kind, Trigger: store.RunByPerson, State: store.RunQueued, HostID: db.HostID,
		CreatedAt: now, RequestedBy: idPtr(p.User.ID), Via: viaKind(p.Session.Kind)}
	if kind == store.RunTest {
		newest, err := s.newestBackup(r.Context(), db.ID)
		if err != nil {
			s.writeErr(w, err, false)
			return
		}
		if newest == nil {
			writeCode(w, "conflict", msgNothingToTest)
			return
		}
		run.SourceRunID, run.SourceAt = &newest.ID, &newest.CreatedAt
	}
	switch err := s.Store.QueueRun(r.Context(), run); {
	case errors.Is(err, store.ErrConflict):
		writeCode(w, "conflict", msgBackupGoing)
		return
	case err != nil:
		s.writeErr(w, err, false)
		return
	}
	s.auditOK(r.Context(), p, store.AuditRow{ProjectID: idPtr(id), HostID: idPtr(db.HostID), Action: action,
		Detail: map[string]any{"name": db.Name, "run": run.ID.String(), "via": run.Via}})
	s.wakeDatabases()
	writeOK(w, http.StatusAccepted, viewRun(run))
}
