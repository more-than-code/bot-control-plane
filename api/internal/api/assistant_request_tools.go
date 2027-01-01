package api

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The tools of docs/spec-assistant-requests.md: what each reads of its input,
// the request it makes, and the card's rows, which come from the stored request
// and never from the input. assistant_requests.go makes the request.

const (
	propDatabase = `"database":{"type":"string","description":"A database's name, from list_databases."}`
	propHostIDs  = `"host_ids":{"type":"array","description":"Hosts, from list_hosts.","items":{"type":"string"}}`
	propAccess   = `"access":{"type":"string","enum":["deploy","metrics"],"description":"What the projects may do on the hosts: deploy, or only see their metrics."}`
	propMode     = `"mode":{"type":"string","enum":["rehearsal","final"],"description":"rehearsal copies while everything keeps running; final stops the services that use it first."}`

	propSetupProjects = `"projects":{"type":"array","description":"Each is an existing project by id or a new one by name.","items":{"type":"object","properties":{"id":{"type":"string"},"name":{"type":"string"},"domain":{"type":"string","description":"With domain_id, the project's part of the domain: @ for the domain itself, * for every name below it, or a name such as app."}},"additionalProperties":false}}`
	propDomainID      = `"domain_id":{"type":"string","description":"A verified domain, from list_org_domains."}`

	propNewDatabase = `"database":{"type":"string","description":"The database's name, from list_databases, or a new one: up to 24 lowercase letters, digits and dashes."}`
	propAddress     = `"address_setting":{"type":"string","description":"For a new database: the name of the setting that holds its address, as env_set.KEY, as the person typed it in this chat. Never the address itself."}`
	propDBNetwork   = `"network":{"type":"string","enum":["host","project"],"description":"host when the database listens on the host itself, project when it is a container of the project."},
"networks":{"type":["array","null"],"description":"With project: the shared networks of its container.","items":{"type":"string"}},
"schemas":{"type":"array","description":"All schemas to back up, such as public, as this list replaces the one before.","items":{"type":"string"}}`
	propBackupPlan = `"schedule":{"type":"object","description":"at and day are in UTC.","properties":{"every":{"type":"string","enum":["off","hourly","daily","weekly"]},"at":{"type":"string","description":"HH:MM, for daily and weekly."},"day":{"type":"string","enum":["monday","tuesday","wednesday","thursday","friday","saturday","sunday"]}},"additionalProperties":false},
"keep_hourly_days":{"type":"integer","description":"For how many days every backup is kept."},
"keep_daily_days":{"type":"integer","description":"For how many days one backup a day is kept."},
"test":{"type":"string","enum":["weekly","off"],"description":"How often the newest backup is restored as a test."}`
)

func assistantRequestReads() []assistantToolSpec {
	return []assistantToolSpec{
		{"list_databases", "The databases of a project that Deploybot backs up: host, schedule, how the last backup went, and what a backup is missing.",
			objectSchema(`"project_id"`, propProject), (*assistantTurn).listDatabases},
		{"list_database_backups", "The stored backups of one database, newest first: id, time, size, kind (a restore keeps what it replaced), and whether a test restored it.",
			objectSchema(`"project_id","database"`, propProject, propDatabase), (*assistantTurn).listBackups},
		{"list_org_domains", "The domains of an organization the person owns or administers: whether each is verified, and the projects it is assigned to.",
			objectSchema(`"org_id"`, propOrg), (*assistantTurn).listOrgDomains},
	}
}

// assistantRequests are the tools that ask. card is what a card with Confirm
// says of itself.
func assistantRequests(card string) []assistantToolSpec {
	const page = " It changes nothing: it shows the person a card with a button to the page where they read everything and approve or decline. Write your answer first and call this last."
	return []assistantToolSpec{
		{"request_setup", "Asks for a new project, or for access of hosts and a domain for new or existing projects." + page,
			objectSchema(`"org_id","projects"`, propOrg, propSetupProjects, propHostIDs, propAccess, propDomainID), (*assistantTurn).requestSetup},
		{"request_database_setup", "Asks to back up a database (Postgres), or to change how one is backed up. Of an existing one name only what changes: the rest stays." + page,
			objectSchema(`"project_id","database"`, propProject, propNewDatabase, propHost, propAddress, propDBNetwork, propBackupPlan), (*assistantTurn).requestDatabaseSetup},
		{"request_database_restore", "Asks to replace a database with one of its backups, or with one of another database. What is in it now is lost, but for a backup made first." + page,
			objectSchema(`"project_id","database"`, propProject, propDatabase, `"backup_id":{"type":"string","description":"From list_database_backups. Left out: the newest."}`), (*assistantTurn).requestRestore},
		{"request_database_move", "Asks to copy a database into another one that is set up already, on another host or in another project." + page,
			objectSchema(`"project_id","database","from_database","mode"`, propProject, `"database":{"type":"string","description":"The database that takes the data, of project_id."}`,
				`"from_database":{"type":"string","description":"The database the data comes from."}`, `"from_project_id":{"type":"string","description":"Its project, when it is another one."}`, propMode), (*assistantTurn).requestMove},
		{"request_volume_copy", "Asks to copy a volume (the files) of a catalog entry to another host." + page,
			objectSchema(`"project_id","entry","volume","from_host_id","to_host_id","mode"`, propProject, propEntry, `"volume":{"type":"string","description":"The volume's name, from get_entry."}`,
				`"to_volume":{"type":"string","description":"Its name on the new host, when it is another."}`, `"from_host_id":{"type":"string"}`, `"to_host_id":{"type":"string"}`, propMode), (*assistantTurn).requestVolumeCopy},
		{"request_host_approval", "Asks to approve servers that ran the enrol command and wait. Only codes that the person typed in this chat." + page,
			objectSchema(`"org_id","codes"`, propOrg, `"codes":{"type":"array","description":"The code each server shows, such as BCDF-GHJK.","items":{"type":"string"}}`,
				`"projects":{"type":"array","description":"Existing projects that may use the servers, by id.","items":{"type":"object","properties":{"id":{"type":"string"}},"required":["id"],"additionalProperties":false}}`, propAccess), (*assistantTurn).requestHostApproval},
		{"request_host_removal", "Asks to remove hosts that are gone for good from an organization." + page,
			objectSchema(`"org_id","host_ids"`, propOrg, propHostIDs), (*assistantTurn).requestHostRemoval},
		{"prepare_backup", "Prepares a backup of one database now." + card,
			objectSchema(`"project_id","database"`, propProject, propDatabase), (*assistantTurn).prepareBackup},
		{"prepare_take_back", "Prepares taking back the request of this chat that the person has not answered yet." + card,
			objectSchema(""), (*assistantTurn).prepareTakeBack},
	}
}

type assistantDatabase struct {
	Name       string            `json:"name"`
	HostID     uuid.UUID         `json:"host_id"`
	Host       string            `json:"host,omitempty"`
	Schedule   string            `json:"schedule"`
	LastBackup *assistantLastRun `json:"last_backup"`
	Missing    []string          `json:"missing,omitempty"`
}

type assistantLastRun struct {
	State string    `json:"state"`
	At    time.Time `json:"at"`
}

const (
	routeDatabases = "GET /v1/projects/{id}/databases"
	routeDatabase  = routeDatabases + "/{name}"
)

func (t *assistantTurn) listDatabases(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) {
		return nil, errAssistantInput
	}
	var got struct {
		Items []databaseView `json:"items"`
	}
	if err := t.read(ctx, routeDatabases, map[string]string{"id": in.ProjectID}, nil, nil, &got); err != nil {
		return nil, err
	}
	var rows []assistantDatabase
	for _, d := range got.Items {
		row := assistantDatabase{Name: d.Name, HostID: d.HostID, Host: foreignText(d.HostName), Schedule: schedulePhrase(d.Schedule)}
		if d.LastRun != nil {
			row.LastBackup = &assistantLastRun{State: d.LastRun.State, At: d.LastRun.CreatedAt}
		}
		for _, m := range d.Missing {
			row.Missing = append(row.Missing, foreignText(m.Msg))
		}
		rows = append(rows, row)
	}
	return listed(t, rows, false), nil
}

type assistantBackup struct {
	ID     uuid.UUID `json:"id"`
	At     time.Time `json:"at"`
	Bytes  int64     `json:"bytes"`
	Kind   string    `json:"kind"`
	Tested bool      `json:"tested"`
}

func (t *assistantTurn) listBackups(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Database == "" {
		return nil, errAssistantInput
	}
	path, limit := map[string]string{"id": in.ProjectID, "name": in.Database}, strconv.Itoa(runsRead)
	var stored, all struct {
		Items []databaseRunView `json:"items"`
	}
	if err := t.read(ctx, routeDatabase+"/runs", path, url.Values{"stored": {"true"}, "limit": {limit}}, nil, &stored); err != nil {
		return nil, err
	}
	if err := t.read(ctx, routeDatabase+"/runs", path, url.Values{"limit": {limit}}, nil, &all); err != nil {
		return nil, err
	}
	var rows []assistantBackup
	for _, run := range stored.Items {
		tested := slices.ContainsFunc(all.Items, func(test databaseRunView) bool {
			return test.Kind == store.RunTest && test.State == store.RunSucceeded && test.SourceRunID != nil && *test.SourceRunID == run.ID
		})
		rows = append(rows, assistantBackup{ID: run.ID, At: run.CreatedAt, Bytes: run.Bytes, Kind: run.Kind, Tested: tested})
	}
	return listed(t, rows, len(stored.Items) == runsRead), nil
}

type assistantDomain struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Verified bool      `json:"verified"`
	Projects []string  `json:"projects"`
}

func (t *assistantTurn) listOrgDomains(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.OrgID) {
		return nil, errAssistantInput
	}
	var got struct {
		Items []domainView `json:"items"`
	}
	if err := t.read(ctx, "GET /v1/orgs/{id}/domains", map[string]string{"id": in.OrgID}, nil, nil, &got); err != nil {
		return nil, err
	}
	var rows []assistantDomain
	for _, d := range got.Items {
		row := assistantDomain{ID: d.ID, Name: foreignText(d.Name), Verified: d.Status == store.DomainVerified, Projects: []string{}}
		for _, a := range d.Assignments {
			if name := foreignText(a.ProjectName); !slices.Contains(row.Projects, name) {
				row.Projects = append(row.Projects, name)
			}
		}
		rows = append(rows, row)
	}
	return listed(t, rows, false), nil
}

// assistantProjectIn is a project of request_setup, or one that new servers may
// serve.
type assistantProjectIn struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
}

func (t *assistantTurn) requestSetup(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.OrgID) || len(in.Projects) == 0 {
		return nil, errAssistantInput
	}
	type pattern struct {
		DomainID string `json:"domain_id,omitempty"`
		Pattern  string `json:"pattern,omitempty"`
	}
	type project struct {
		ID     string   `json:"id,omitempty"`
		Name   string   `json:"name,omitempty"`
		Domain *pattern `json:"domain,omitempty"`
	}
	var projects []project
	for _, p := range in.Projects {
		if !reasonOK(p.Name) || !reasonOK(p.Domain) {
			return nil, errAssistantName
		}
		if p.Domain != "" && in.DomainID == "" {
			return nil, errAssistantInput
		}
		item := project{ID: p.ID, Name: p.Name}
		if p.Domain != "" {
			item.Domain = &pattern{Pattern: p.Domain}
		}
		projects = append(projects, item)
	}
	body := map[string]any{}
	if in.DomainID != "" {
		body["domain"] = pattern{DomainID: in.DomainID}
	}
	if len(projects) == 1 {
		if projects[0].Domain != nil {
			body["domain"] = pattern{in.DomainID, projects[0].Domain.Pattern}
			projects[0].Domain = nil
		}
		body["project"] = projects[0]
	} else {
		body["projects"] = projects
	}
	if len(in.HostIDs) > 0 {
		body["hosts"] = in.HostIDs
	}
	if in.Access != "" {
		body["access"] = in.Access
	}
	return t.ask(ctx, requestedChange{kind: changeSetup, level: levelOrdinary, org: in.OrgID, pattern: "POST /v1/orgs/{id}/setup-requests", body: body, stored: t.setupRows})
}

// setupRows is one row for each project, and for each step that is not true
// already.
func (t *assistantTurn) setupRows(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
	req, err := t.s.Store.GetSetupRequest(ctx, hash)
	if err != nil {
		return nil, errAssistantRead
	}
	a.Entry = req.ProjectNames()
	if len(req.Projects) == 1 && req.Projects[0].ID != uuid.Nil {
		a.ProjectID, a.ProjectName = req.Projects[0].ID, foreignText(req.Projects[0].Name)
	}
	var rows []assistantField
	for _, p := range req.Projects {
		field := "project"
		if p.ID == uuid.Nil {
			field = "new_project"
		}
		rows = append(rows, assistantField{Field: field, To: p.Name})
	}
	for _, st := range req.Steps {
		if st.State != store.StepProposed {
			continue
		}
		of := ""
		if p := req.StepProject(st); p != nil && len(req.Projects) > 1 {
			of = ", " + p.Name
		}
		switch st.Step {
		case store.StepCreateProject:
		case store.StepHostAccess:
			host, err := t.s.Store.GetHost(ctx, *req.StepHost(st))
			if err != nil {
				return nil, errAssistantRead
			}
			rows = append(rows, assistantField{Field: "access:" + host.Name + of, To: st.Level})
		case store.StepDomain:
			d, err := t.s.Store.GetOrgDomain(ctx, req.OrgID, *st.DomainID)
			if err != nil {
				return nil, errAssistantRead
			}
			rows = append(rows, assistantField{Field: "domain" + strings.Replace(of, ", ", ":", 1), To: store.PatternName(d.Name, st.Pattern)})
		default: // a host's rules are not the assistant's (R7)
			t.s.logger().Error("an assistant's setup request holds a step it may not ask for")
			return nil, errAssistantRead
		}
	}
	return rows, nil
}

// assistantScheduleIn is a schedule of which each part may be left out.
type assistantScheduleIn struct {
	Every string `json:"every"`
	At    string `json:"at"`
	Day   string `json:"day"`
}

// over is the stored schedule with the parts of in that were given, less those
// the new rhythm does not have.
func (in assistantScheduleIn) over(old *scheduleBody) *scheduleBody {
	next := scheduleBody{Every: schedule.Hourly}
	if old != nil {
		next = *old
	}
	next = scheduleBody{Every: cmp.Or(in.Every, next.Every), At: cmp.Or(in.At, next.At), Day: cmp.Or(in.Day, next.Day)}
	if next.Every != schedule.Weekly && in.Day == "" {
		next.Day = ""
	}
	if next.Every != schedule.Daily && next.Every != schedule.Weekly && in.At == "" {
		next.At = ""
	}
	return &next
}

func schedulePhrase(b *scheduleBody) string {
	if b == nil {
		return ""
	}
	parts := []string{b.Every}
	if b.Day != "" {
		parts = append(parts, b.Day)
	}
	if b.At != "" {
		parts = append(parts, b.At, "UTC")
	}
	return strings.Join(parts, " ")
}

// databaseAsk is a setup of a database as its route takes it.
type databaseAsk struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	databaseBody
}

// requestDatabaseSetup starts from what is stored (R9a): the model names only
// what changes.
func (t *assistantTurn) requestDatabaseSetup(ctx context.Context, in assistantInput) (any, error) {
	switch {
	case !uuidIn(in.ProjectID) || in.Database == "" || in.HostID != "" && !uuidIn(in.HostID):
		return nil, errAssistantInput
	case !reasonOK(in.Database):
		return nil, errAssistantName
	case in.AddressSetting != "" && !t.typedSetting(in.AddressSetting):
		return nil, errAssistantSource
	}
	var old databaseView
	err := t.read(ctx, routeDatabase, map[string]string{"id": in.ProjectID, "name": in.Database}, nil, nil, &old)
	fresh := errors.Is(err, errAssistantMissing)
	switch {
	case err != nil && !fresh:
		return nil, err
	case fresh && in.AddressSetting == "":
		return nil, errAssistantSource
	}
	next := old.databaseBody
	next.ReadURLRef = nil // keeps the one it has; the tool has no field for it
	if in.HostID != "" {
		next.HostID = uuid.MustParse(in.HostID)
	}
	next.URLRef = cmp.Or(in.AddressSetting, next.URLRef)
	next.Network = valueOr(in.Network, next.Network)
	if next.Network == store.DatabaseNetworkHost && in.Networks == nil {
		next.Networks = nil // only a container has them
	}
	next.Networks = nonNilStrings(valueOr(in.Networks, next.Networks))
	next.Schemas = nonNilStrings(valueOr(in.Schemas, next.Schemas))
	next.Test = valueOr(in.Test, next.Test)
	if in.Schedule != nil {
		next.Schedule = in.Schedule.over(old.Schedule)
	}
	if in.KeepHourlyDays != nil || in.KeepDailyDays != nil {
		keep := valueOr(old.Keep, keepBody{defaultKeepHourly, defaultKeepDaily})
		next.Keep = &keepBody{valueOr(in.KeepHourlyDays, keep.HourlyDays), valueOr(in.KeepDailyDays, keep.DailyDays)}
	}
	// The person did not say these names, so the model does not learn them. The
	// longer one comes first, since it can start with the other.
	hide := slices.DeleteFunc([]string{old.URLRef, valueOr(old.ReadURLRef, "")}, func(name string) bool { return name == "" || name == in.AddressSetting })
	slices.SortFunc(hide, func(a, b string) int { return len(b) - len(a) })
	want, msg := next.settings(in.Database)
	if !fresh && msg == "" {
		if set, key, ok := secretRef(valueOr(old.ReadURLRef, "")); ok {
			want.ReadURLSet, want.ReadURLKey = set, key
		}
		if sameJSON(viewSettings(want), old.databaseBody) {
			return nil, errAssistantNothing
		}
	}
	return t.ask(ctx, requestedChange{
		kind: changeDatabaseSetup, level: levelOrdinary, projectID: in.ProjectID, entry: in.Database, hide: hide,
		pattern: "POST /v1/projects/{id}/database-requests", body: databaseAsk{store.DatabaseRequestSetup, in.Database, next},
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetDatabaseRequest(ctx, hash)
			if err != nil {
				return nil, errAssistantRead
			}
			settings := viewSettings(req.Settings)
			if !sameJSON(settings, viewSettings(want)) {
				t.s.logger().Error("an assistant's request about a database would change more than it names")
				return nil, errAssistantRead
			}
			host, err := t.s.Store.GetHost(ctx, req.Settings.HostID)
			if err != nil {
				return nil, errAssistantRead
			}
			if fresh {
				return append([]assistantField{{Field: "new_database", To: req.Name}}, mapRows(nil, databasePhrases(settings, host.Name))...), nil
			}
			off := settings.Schedule.Every == schedule.Off && old.Schedule.Every != schedule.Off
			if off || settings.Keep.HourlyDays < old.Keep.HourlyDays || settings.Keep.DailyDays < old.Keep.DailyDays {
				a.Level = levelInterrupts
			}
			before := old.HostName
			if old.HostID == req.Settings.HostID {
				before = host.Name
			}
			return mapRows(databasePhrases(old.databaseBody, before), databasePhrases(settings, host.Name)), nil
		},
	})
}

// databasePhrases is a database's settings as the card's rows show them. A test
// holds it against databaseBody.
func databasePhrases(b databaseBody, host string) map[string]string {
	return map[string]string{
		"host": host, "address_setting": b.URLRef, "read_address_setting": valueOr(b.ReadURLRef, ""), "network": b.Network, "networks": listPhrase(b.Networks), "schemas": listPhrase(b.Schemas),
		"schedule": schedulePhrase(b.Schedule), "keep_hourly_days": strconv.Itoa(b.Keep.HourlyDays), "keep_daily_days": strconv.Itoa(b.Keep.DailyDays), "test": b.Test,
	}
}

// databaseName is a database on a card: with its project's slug when that is
// another one than the card's.
func databaseName(db store.Database, projectID uuid.UUID) string {
	if db.ProjectID == projectID {
		return db.Name
	}
	return db.Name + " (" + db.ProjectSlug + ")"
}

func (t *assistantTurn) requestRestore(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Database == "" || in.BackupID != "" && !uuidIn(in.BackupID) {
		return nil, errAssistantInput
	}
	return t.ask(ctx, requestedChange{
		kind: changeDatabaseRestore, level: levelHighest, projectID: in.ProjectID, entry: in.Database, pattern: "POST /v1/projects/{id}/database-requests",
		body: map[string]any{"kind": store.DatabaseRequestRestore, "name": in.Database, "run_id": in.BackupID},
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetDatabaseRequest(ctx, hash)
			if err != nil || req.Restore == nil {
				return nil, errAssistantRead
			}
			run, err := t.s.Store.GetRun(ctx, req.Restore.RunID)
			if err != nil {
				return nil, errAssistantRead
			}
			from, err := t.s.Store.DatabaseByID(ctx, run.DatabaseID)
			if err != nil {
				return nil, errAssistantRead
			}
			return []assistantField{
				{Field: "backup", To: run.CreatedAt.UTC().Format("2006-01-02 15:04") + " UTC"},
				{Field: "from", To: databaseName(from, a.ProjectID)}, {Field: "to", To: req.Name},
			}, nil
		},
	})
}

// finalLevel is the level of a copy: final stops services for good, and other
// is that of a rehearsal.
func finalLevel(mode, final, other string) string {
	if mode == final {
		return levelHighest
	}
	return other
}

func (t *assistantTurn) requestMove(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Database == "" || in.FromDatabase == "" || in.FromProjectID != "" && !uuidIn(in.FromProjectID) {
		return nil, errAssistantInput
	}
	body := map[string]any{"kind": store.DatabaseRequestMove, "name": in.Database, "from": in.FromDatabase, "mode": in.Mode}
	if in.FromProjectID != "" {
		body["from_project_id"] = in.FromProjectID
	}
	return t.ask(ctx, requestedChange{
		kind: changeDatabaseMove, level: levelHighest, projectID: in.ProjectID, entry: in.Database, pattern: "POST /v1/projects/{id}/database-requests", body: body,
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetDatabaseRequest(ctx, hash)
			if err != nil || req.Move == nil {
				return nil, errAssistantRead
			}
			from, err := t.s.Store.DatabaseByID(ctx, req.Move.SourceID)
			if err != nil {
				return nil, errAssistantRead
			}
			// A rehearsal replaces what the target holds.
			a.Level = finalLevel(req.Move.Mode, store.MoveFinal, levelInterrupts)
			return []assistantField{{Field: "from", To: databaseName(from, a.ProjectID)}, {Field: "to", To: req.Name}, {Field: "mode", To: req.Move.Mode}}, nil
		},
	})
}

func (t *assistantTurn) requestVolumeCopy(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.ProjectID) || in.Entry == "" || in.Volume == "" || !uuidIn(in.FromHostID) || !uuidIn(in.ToHostID) {
		return nil, errAssistantInput
	}
	if !reasonOK(in.ToVolume) {
		return nil, errAssistantName
	}
	return t.ask(ctx, requestedChange{
		kind: changeVolumeCopy, level: levelHighest, projectID: in.ProjectID, entry: in.Entry, pattern: "POST /v1/projects/{id}/volume-copy-requests",
		body: map[string]any{"entry": in.Entry, "volume": in.Volume, "to_volume": in.ToVolume, "from_host_id": in.FromHostID, "to_host_id": in.ToHostID, "mode": in.Mode},
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetVolumeCopyRequest(ctx, hash)
			if err != nil {
				return nil, errAssistantRead
			}
			var hosts [2]store.Host
			for i, id := range []uuid.UUID{req.FromHostID, req.ToHostID} {
				if hosts[i], err = t.s.Store.GetHost(ctx, id); err != nil {
					return nil, errAssistantRead
				}
			}
			a.Entry, a.Level = req.Entry, finalLevel(req.Mode, store.VolumeCopyFinal, levelOrdinary)
			return []assistantField{
				{Field: "volume", To: req.Volume}, {Field: "to_volume", To: req.ToVolume},
				{Field: "from_host", To: hosts[0].Name}, {Field: "to_host", To: hosts[1].Name}, {Field: "mode", To: req.Mode},
			}, nil
		},
	})
}

func (t *assistantTurn) requestHostApproval(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.OrgID) || len(in.Codes) == 0 || len(in.Projects) > 0 && in.Access == "" {
		return nil, errAssistantInput
	}
	if slices.ContainsFunc(in.Codes, func(code string) bool { return !t.typedCode(code) }) {
		return nil, errAssistantCode
	}
	grants := []store.TokenGrant{}
	for _, p := range in.Projects {
		if !uuidIn(p.ID) || p.Name != "" || p.Domain != "" {
			return nil, errAssistantInput
		}
		grants = append(grants, store.TokenGrant{ProjectID: uuid.MustParse(p.ID), Level: in.Access})
	}
	return t.ask(ctx, requestedChange{
		kind: changeHostApproval, level: levelOrdinary, org: in.OrgID, pattern: "POST /v1/orgs/{id}/host-approval-requests",
		body: map[string]any{"codes": in.Codes, "grants": grants},
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetHostApproval(ctx, hash)
			if err != nil {
				return nil, errAssistantRead
			}
			waiting := 0
			for _, item := range req.Items {
				if item.State == store.HostApprovalWaiting {
					waiting++
				}
			}
			a.Entry = strconv.Itoa(waiting)
			rows := []assistantField{{Field: "servers", To: a.Entry}}
			for _, g := range req.Grants {
				project, err := t.s.Store.GetProject(ctx, g.ProjectID)
				if err != nil {
					return nil, errAssistantRead
				}
				rows = append(rows, assistantField{Field: "access_of:" + project.Name, To: g.Level})
			}
			return rows, nil
		},
	})
}

func (t *assistantTurn) requestHostRemoval(ctx context.Context, in assistantInput) (any, error) {
	if !uuidIn(in.OrgID) || len(in.HostIDs) == 0 {
		return nil, errAssistantInput
	}
	items := []map[string]string{}
	for _, id := range in.HostIDs {
		items = append(items, map[string]string{"kind": store.RemovalHost, "id": id})
	}
	return t.ask(ctx, requestedChange{
		kind: changeHostRemoval, level: levelHighest, org: in.OrgID, pattern: "POST /v1/orgs/{id}/removal-requests", body: map[string]any{"items": items},
		stored: func(ctx context.Context, hash []byte, a *store.AssistantAction) ([]assistantField, error) {
			req, err := t.s.Store.GetRemovalRequest(ctx, hash)
			if err != nil {
				return nil, errAssistantRead
			}
			var rows []assistantField
			for _, item := range req.Items {
				if item.State == store.RemovalProposed {
					rows = append(rows, assistantField{Field: "host", To: item.Name})
				}
			}
			a.Entry = strconv.Itoa(len(rows))
			return rows, nil
		},
	})
}
