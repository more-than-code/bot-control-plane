package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/more-than-code/bot-control-plane/mcp/internal/apiclient"
)

// Database backups (api-v1 v1.91, docs/spec-database-backup.md); restores.go
// has their tests and restores. The agent
// reads the databases of a project, may start a backup, and proposes
// settings; the person who asked approves them on one console page. No
// connection URL, key or storage link passes through these tools.

var databaseNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,22}[a-z0-9])?$`)

const listDatabasesSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"}
  }
}`

const runDatabaseBackupSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "name"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "name": {"type": "string", "description": "The database's name in list_databases."}
  }
}`

const requestDatabaseSetupSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["project_id", "name", "host_id", "url_ref", "network", "schemas"],
  "properties": {
    "project_id": {"type": "string", "format": "uuid"},
    "name": {"type": "string", "description": "A short name for the database, 1 to 24 lowercase letters, digits and dashes. An existing name proposes new settings for that database, and they replace all of the old ones."},
    "host_id": {"type": "string", "format": "uuid", "description": "The host that runs the backups: one that reaches the database and that the project may deploy to (list_hosts)."},
    "url_ref": {"type": "string", "description": "The key that holds the postgres:// URL, as <env set>.<KEY> (list_env_sets): a secret, or a plain template that takes the password with ${KEY} from a secret of the same set. Its database user needs to read every table in schemas. Never put the URL here."},
    "read_url_ref": {"type": "string", "description": "Optional second key, in the same form, with the URL of a login that can only read. run_sql reads through it; needed when the url_ref login is a superuser. Left out: as it is now. Empty: none."},
    "network": {"type": "string", "enum": ["project", "host"], "description": "project: the backup joins the project's own network, for a database in a container beside it or on the internet. host: the host's network, for a database on the host's localhost."},
    "networks": {"type": "array", "maxItems": 4, "items": {"type": "string"}, "description": "Shared networks to join too, only with network project."},
    "schemas": {"type": "array", "minItems": 1, "maxItems": 16, "items": {"type": "string"}, "description": "The Postgres schemas to back up, such as public. Everything outside them is left out."},
    "schedule": {
      "type": "object",
      "additionalProperties": false,
      "required": ["every"],
      "description": "In UTC. Left out: hourly.",
      "properties": {
        "every": {"type": "string", "enum": ["off", "hourly", "daily", "weekly"]},
        "at": {"type": "string", "description": "HH:MM, for daily and weekly."},
        "day": {"type": "string", "enum": ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"], "description": "For weekly."}
      }
    },
    "keep": {
      "type": "object",
      "additionalProperties": false,
      "required": ["hourly_days", "daily_days"],
      "description": "How long copies stay: every copy for hourly_days, then one a day for daily_days. Left out: 2 and 31.",
      "properties": {
        "hourly_days": {"type": "integer", "minimum": 1, "maximum": 7},
        "daily_days": {"type": "integer", "minimum": 1, "maximum": 90}
      }
    },
    "test": {"type": "string", "enum": ["weekly", "off"], "description": "Whether Deploybot proves once a week that the newest backup can be restored, in a temporary Postgres on the host. Left out: weekly."},
    "reason": {"type": "string", "maxLength": 200, "description": "Optional short note shown to the person on the approval page, as plain text. At most 200 characters, no line breaks."}
  }
}`

const getDatabaseRequestSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["request_id"],
  "properties": {
    "request_id": {"type": "string", "description": "The request_id that request_database_setup or request_restore returned."}
  }
}`

func registerDatabases(server *mcp.Server, api *apiclient.Client) {
	addTool(server, &mcp.Tool{
		Name:  "list_databases",
		Title: "List databases and their backups",
		Description: "List a project's databases that Deploybot backs up: host, the name of the key with the URL (never its value) in url_ref, and in read_url_ref for a login that can only read, schemas, schedule (UTC), how long copies stay, next_run_at, " +
			"last_run (the newest backup: state queued, running, succeeded or failed, with wait or reason), last_good (the newest good backup, with bytes, tables and rows), " +
			"last_test (the newest restore test), last_restore and missing: what a backup still needs. " +
			"last_good also says what that backup leaves out: other_schemas and large_objects; tell the person when either is not empty. " +
			"A backup counts as proven only when last_test succeeded; run_restore_test tests one now. " +
			"An empty list means that no database is backed up; propose one with request_database_setup. " + linkRule +
			" Any project member may read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(listDatabasesSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			ProjectID string `json:"project_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if err := requireUUID("project_id", in.ProjectID); err != nil {
			return badRequest(err)
		}
		payload, fail := get(ctx, api, idPath("v1", "projects", in.ProjectID, "databases"), nil)
		if fail != nil {
			return fail
		}
		return presentDatabases(payload, databasesURL(api, in.ProjectID))
	})

	addTool(server, &mcp.Tool{
		Name:  "run_database_backup",
		Title: "Back up a database now",
		Description: "Start one backup of a database that is already set up, outside its schedule. It reads the database, stores one more encrypted copy and changes nothing in the database. " +
			"Returns the queued run at once: a small database takes about a minute, and list_databases shows how it ended in last_run. " +
			"Use it before a risky change, such as a migration, and wait until last_run is succeeded. The server limits the runs an hour for each database; a second one while one is waiting or running is refused. " +
			"Needs the owner or admin role on the project. The host runs it when it is online and has free memory.",
		Annotations: backupAnnotations(),
		InputSchema: json.RawMessage(runDatabaseBackupSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		projectID, name, err := databaseArgs(raw)
		if err != nil {
			return badRequest(err)
		}
		return startDatabaseRun(ctx, api, projectID, name, "backup", "Backup of "+name, "last_run")
	})

	addTool(server, &mcp.Tool{
		Name:  "request_database_setup",
		Title: "Request backups for a database",
		Description: databaseRule + " Propose backups for a Postgres 17 or 18 database, or new settings for one in list_databases (repeat the settings that stay), and ask the signed-in person to approve them with one link, valid for 24 hours. " +
			"Read list_hosts and list_env_sets first. The database URL must already be in an env set of the project, as url_ref says; if not, save it with request_env_value, or copy it with request_env_copy. " +
			"The person must be owner or admin of the project. Keeping copies for a shorter time than now also asks for their passkey. " +
			"The organization needs a backup storage (an S3 bucket), until then backups wait: request_backup_storage makes the link for it. " +
			"The result has the link alone on its first line, then request_id and expires_at; post the link to the person. " + severalLinks + " " +
			"Asking again for the same database replaces your earlier link. Check the outcome with get_database_request. Does not contact any host.",
		Annotations: requestAnnotations(),
		InputSchema: json.RawMessage(requestDatabaseSetupSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		return requestDatabaseSetup(ctx, api, raw)
	})

	addTool(server, &mcp.Tool{
		Name:  "get_database_request",
		Title: "Get a database request",
		Description: databaseRule + " Read a request you made with request_database_setup or request_restore: state (pending, approved, declined, withdrawn or expired), the database's name, and the proposed settings or the restore. " +
			"Once a restore is approved, restore.run says how it stands. " +
			"Only the person who asked can read it. Reads stored API data. Does not contact any host.",
		Annotations: readOnlyAnnotations(false),
		InputSchema: json.RawMessage(getDatabaseRequestSchema),
	}, func(ctx context.Context, raw json.RawMessage) *mcp.CallToolResult {
		var in struct {
			RequestID string `json:"request_id"`
		}
		if err := decodeArgs(raw, &in); err != nil {
			return badRequest(err)
		}
		if !confirmationIDPattern.MatchString(in.RequestID) {
			return badRequest(errors.New("request_id must be the 43-character id from request_database_setup or request_restore"))
		}
		payload, fail := get(ctx, api, idPath("v1", "database-requests", in.RequestID), nil)
		if fail != nil {
			return fail
		}
		return presentDatabaseRequest(payload)
	})
}

// databaseRule starts the descriptions of both request tools.
const databaseRule = "This tool changes no setting on its own: only the person can approve it, in the console."

// backupAnnotations: each call makes another copy, and a host runs it. It
// destroys nothing, but every tool here that is not read-only carries the
// destructive hint, so that a client may ask the person first.
func backupAnnotations() *mcp.ToolAnnotations {
	destructive, open := true, true
	return &mcp.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &open}
}

func requireDatabase(projectID, name string) error {
	if err := requireUUID("project_id", projectID); err != nil {
		return err
	}
	if !databaseNamePattern.MatchString(name) {
		return errors.New("name must be 1 to 24 lowercase letters, digits and dashes")
	}
	return nil
}

// databaseSettings are the settings as the API takes and returns them. The
// API checks what a pattern here does not.
type databaseSettings struct {
	HostID string `json:"host_id"`
	URLRef string `json:"url_ref"`
	// ReadURLRef is nil when the call leaves it out: the API keeps its value.
	ReadURLRef *string           `json:"read_url_ref,omitempty"`
	Network    string            `json:"network"`
	Networks   []string          `json:"networks"`
	Schemas    []string          `json:"schemas"`
	Schedule   *databaseSchedule `json:"schedule,omitempty"`
	Keep       *databaseKeep     `json:"keep,omitempty"`
	Test       string            `json:"test,omitempty"`
}

type databaseSchedule struct {
	Every string `json:"every"`
	At    string `json:"at,omitempty"`
	Day   string `json:"day,omitempty"`
}

type databaseKeep struct {
	HourlyDays int `json:"hourly_days"`
	DailyDays  int `json:"daily_days"`
}

func urlRefOK(ref string) bool {
	set, key, ok := strings.Cut(ref, ".")
	return ok && envSetPattern.MatchString(set) && envKeyPattern.MatchString(key)
}

// clean reports whether d has the API's shape, and makes its texts printable.
func (d *databaseSettings) clean() bool {
	if d.ReadURLRef != nil && *d.ReadURLRef == "" {
		d.ReadURLRef = nil
	}
	if !uuidPattern.MatchString(d.HostID) || !urlRefOK(d.URLRef) || (d.ReadURLRef != nil && !urlRefOK(*d.ReadURLRef)) || d.Schedule == nil || d.Keep == nil {
		return false
	}
	d.Test = publicString(d.Test)
	d.Network, d.Networks, d.Schemas = publicString(d.Network), publicStrings(d.Networks), publicStrings(d.Schemas)
	d.Schedule = &databaseSchedule{publicString(d.Schedule.Every), publicString(d.Schedule.At), publicString(d.Schedule.Day)}
	return true
}

func publicStrings(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = publicString(s)
	}
	return out
}

func (s databaseSchedule) text() string {
	switch s.Every {
	case "off":
		return "no schedule"
	case "daily":
		return "daily at " + s.At + " UTC"
	case "weekly":
		return "weekly on " + s.Day + " at " + s.At + " UTC"
	}
	return s.Every
}

type databaseNote struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

func (n *databaseNote) clean() {
	if n != nil {
		n.Code, n.Msg = publicString(n.Code), publicString(n.Msg)
	}
}

// databaseRun is an allowlist of a run: no log lines, which are the output of
// a program that read the person's data.
type databaseRun struct {
	ID               string        `json:"id"`
	Kind             string        `json:"kind"`
	Trigger          string        `json:"trigger"`
	State            string        `json:"state"`
	Wait             *databaseNote `json:"wait"`
	Reason           *databaseNote `json:"reason"`
	ReasonNames      []string      `json:"reason_names,omitempty"`
	SourceRunID      *string       `json:"source_run_id,omitempty"`
	SourceAt         *string       `json:"source_at,omitempty"`
	Checking         bool          `json:"checking,omitempty"`
	Services         []heldService `json:"services,omitempty"`
	CreatedAt        string        `json:"created_at"`
	FinishedAt       *string       `json:"finished_at"`
	Bytes            int64         `json:"bytes"`
	Stored           bool          `json:"stored"`
	ServerVersion    int           `json:"server_version"`
	Tables           int           `json:"tables"`
	Rows             int64         `json:"rows"`
	SkippedCounts    int           `json:"skipped_counts"`
	OtherSchemas     []string      `json:"other_schemas"`
	OtherSchemaTotal int           `json:"other_schema_total"`
	LargeObjects     int           `json:"large_objects"`
}

// heldService is a service that a restore stops.
type heldService struct {
	Name     string `json:"name"`
	HostName string `json:"host_name"`
	State    string `json:"state"`
}

var databaseRunStates = map[string]bool{"queued": true, "running": true, "succeeded": true, "failed": true}

func (r *databaseRun) clean() bool {
	if !uuidPattern.MatchString(r.ID) || !databaseRunStates[r.State] {
		return false
	}
	r.Trigger, r.CreatedAt, r.OtherSchemas = publicString(r.Trigger), publicString(r.CreatedAt), publicStrings(r.OtherSchemas)
	r.Kind = publicString(r.Kind)
	for _, field := range []**string{&r.FinishedAt, &r.SourceRunID, &r.SourceAt} {
		if *field != nil {
			text := publicString(**field)
			*field = &text
		}
	}
	if len(r.ReasonNames) > 0 {
		r.ReasonNames = publicStrings(r.ReasonNames)
	}
	for i, h := range r.Services {
		r.Services[i] = heldService{publicString(h.Name), publicString(h.HostName), publicString(h.State)}
	}
	r.Wait.clean()
	r.Reason.clean()
	return true
}

func (r databaseRun) text() string {
	switch {
	case r.State == "queued" && r.Wait != nil:
		return "waiting, " + summaryField(r.Wait.Msg)
	case r.State == "failed" && r.Reason != nil:
		if len(r.ReasonNames) > 0 {
			return "failed, " + summaryField(r.Reason.Msg) + " (" + summaryField(strings.Join(r.ReasonNames, ", ")) + ")"
		}
		return "failed, " + summaryField(r.Reason.Msg)
	}
	return r.State
}

type databaseRow struct {
	Name string `json:"name"`
	databaseSettings
	HostName    string         `json:"host_name"`
	NextRunAt   *string        `json:"next_run_at"`
	LastRun     *databaseRun   `json:"last_run"`
	LastGood    *databaseRun   `json:"last_good"`
	LastTest    *databaseRun   `json:"last_test"`
	LastRestore *databaseRun   `json:"last_restore"`
	Missing     []databaseNote `json:"missing"`
}

func (d *databaseRow) clean() bool {
	if !databaseNamePattern.MatchString(d.Name) || !d.databaseSettings.clean() {
		return false
	}
	for _, run := range []*databaseRun{d.LastRun, d.LastGood, d.LastTest, d.LastRestore} {
		if run != nil && !run.clean() {
			return false
		}
	}
	d.HostName = publicString(d.HostName)
	if d.NextRunAt != nil {
		at := publicString(*d.NextRunAt)
		d.NextRunAt = &at
	}
	for i := range d.Missing {
		d.Missing[i].clean()
	}
	return true
}

func (d databaseRow) summary() string {
	parts := []string{d.Schedule.text()}
	switch {
	case d.LastGood != nil && d.LastGood.FinishedAt != nil:
		parts = append(parts, fmt.Sprintf("last good backup %s (%s, %d tables)", summaryField(*d.LastGood.FinishedAt), decimalBytes(d.LastGood.Bytes), d.LastGood.Tables))
	default:
		parts = append(parts, "no good backup yet")
	}
	if d.LastRun != nil && d.LastRun.State != "succeeded" {
		parts = append(parts, "last run "+d.LastRun.text())
	}
	switch {
	case d.LastTest != nil && d.LastTest.State == "succeeded" && d.LastTest.SourceAt != nil:
		parts = append(parts, "the backup of "+summaryField(*d.LastTest.SourceAt)+" passed its restore test")
	case d.LastTest != nil:
		parts = append(parts, "last restore test "+d.LastTest.text())
	case d.LastGood != nil:
		parts = append(parts, "no restore test yet")
	}
	if r := d.LastRestore; r != nil && (r.State == "queued" || r.State == "running") {
		parts = append(parts, "a restore is "+r.text())
	}
	if d.LastGood != nil && d.LastGood.OtherSchemaTotal > 0 {
		parts = append(parts, fmt.Sprintf("%d other schemas are not backed up", d.LastGood.OtherSchemaTotal))
	}
	if d.LastGood != nil && d.LastGood.LargeObjects > 0 {
		parts = append(parts, fmt.Sprintf("%d large objects are not backed up", d.LastGood.LargeObjects))
	}
	for _, m := range d.Missing {
		parts = append(parts, "missing: "+summaryField(m.Msg))
	}
	return d.Name + ": " + strings.Join(parts, "; ") + "."
}

func presentDatabases(payload json.RawMessage, consoleURL string) *mcp.CallToolResult {
	var body struct {
		Items      []databaseRow `json:"items"`
		ConsoleURL string        `json:"console_url,omitempty"`
	}
	if json.Unmarshal(payload, &body) != nil || body.Items == nil {
		return toolError("error", errStatusShape.Error())
	}
	lines := []string{fmt.Sprintf("%d databases.", len(body.Items))}
	needs := false
	for i := range body.Items {
		d := &body.Items[i]
		if !d.clean() {
			return toolError("error", errStatusShape.Error())
		}
		needs = needs || len(d.Missing) > 0
		lines = append(lines, d.summary())
	}
	if len(body.Items) == 0 {
		lines = []string{"No database of this project is backed up by Deploybot. Propose one with request_database_setup."}
	}
	// A missing piece is the person's to add; the page names each one.
	body.ConsoleURL = ""
	if needs {
		body.ConsoleURL = consoleURL
	}
	out, err := json.Marshal(body)
	if err != nil {
		return toolError("error", "internal error")
	}
	shown, note := truncateLists(out, maxListItems)
	if note != "" {
		lines = append(lines, note)
	}
	return present(shown, strings.Join(lines, "\n"))
}

func requestDatabaseSetup(ctx context.Context, api *apiclient.Client, raw json.RawMessage) *mcp.CallToolResult {
	var in struct {
		ProjectID string `json:"project_id"`
		Name      string `json:"name"`
		databaseSettings
		Reason *string `json:"reason"`
	}
	if err := decodeArgs(raw, &in); err != nil {
		return badRequest(err)
	}
	if err := requireDatabase(in.ProjectID, in.Name); err != nil {
		return badRequest(err)
	}
	if err := requireUUID("host_id", in.HostID); err != nil {
		return badRequest(err)
	}
	// The API's own message would repeat the argument, which could be a URL.
	if !urlRefOK(in.URLRef) {
		return badRequest(errors.New("url_ref must name a key as <env set>.<KEY>, never hold the URL itself"))
	}
	if in.ReadURLRef != nil && *in.ReadURLRef != "" && !urlRefOK(*in.ReadURLRef) {
		return badRequest(errors.New("read_url_ref must name a key as <env set>.<KEY>, never hold the URL itself"))
	}
	if in.Reason != nil && !reasonOK(*in.Reason) {
		return badRequest(errors.New("reason must be at most 200 characters of plain text"))
	}
	body := struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		databaseSettings
		Reason string `json:"reason,omitempty"`
	}{Kind: "setup", Name: in.Name, databaseSettings: in.databaseSettings}
	if in.Reason != nil {
		body.Reason = *in.Reason
	}
	payload, fail := post(ctx, api, idPath("v1", "projects", in.ProjectID, "database-requests"), body)
	if fail != nil {
		refs := []string{in.URLRef}
		if in.ReadURLRef != nil {
			refs = append(refs, *in.ReadURLRef)
		}
		for _, ref := range refs {
			fixed := fmt.Sprintf("no secret %s in this project; save the database URL there first", ref)
			if kept := keepFixedMessage(fail, "bad_request", fixed); kept != fail {
				return toolError("bad_request", fixed+" (request_env_value, or request_env_copy from another project)")
			}
			plain := ref + " is a plain value; save the database URL as a secret, or have it take the password with ${KEY} from a secret of the same env set"
			if kept := keepFixedMessage(fail, "bad_request", plain); kept != fail {
				return kept
			}
		}
		return fail
	}
	return presentCreatedRequest(payload, "/database/", "to back up database "+in.Name, "check the settings and tap Approve")
}

// presentCreatedRequest answers with the link of a new database request,
// whose console page is page. what says what it asks for, and do what the
// person does there.
func presentCreatedRequest(payload json.RawMessage, page, what, do string) *mcp.CallToolResult {
	var created createdRequest
	if json.Unmarshal(payload, &created) != nil || !confirmationIDPattern.MatchString(created.RequestID) || !pageURLOK(created.URL, page, created.RequestID) {
		return toolError("error", errStatusShape.Error())
	}
	out, err := json.Marshal(map[string]any{
		"request_id": created.RequestID, "url": created.URL, "expires_at": publicString(created.ExpiresAt),
	})
	if err != nil {
		return toolError("error", "internal error")
	}
	return present(out, fmt.Sprintf("%s\n%s Request %s %s is pending until %s. "+
		"Show the person this link and ask them to open it in their browser, signed in to Deploybot as themselves, %s.\n"+
		"Check the outcome with get_database_request."+takeBackHint,
		created.URL, databaseRule, created.RequestID, what, summaryField(created.ExpiresAt), do))
}

func presentDatabaseRequest(payload json.RawMessage) *mcp.CallToolResult {
	var body struct {
		RequestID string            `json:"request_id"`
		Kind      string            `json:"kind"`
		State     string            `json:"state"`
		ProjectID string            `json:"project_id"`
		Name      string            `json:"name"`
		Settings  *databaseSettings `json:"settings,omitempty"`
		Restore   *databaseRestore  `json:"restore,omitempty"`
		Move      *databaseMove     `json:"move,omitempty"`
		CreatedAt string            `json:"created_at"`
		ExpiresAt string            `json:"expires_at"`
		DoneAt    *string           `json:"done_at"`
	}
	if json.Unmarshal(payload, &body) != nil || !copyStates[body.State] || !uuidPattern.MatchString(body.ProjectID) ||
		!databaseNamePattern.MatchString(body.Name) || (body.Kind != "setup" && body.Kind != "restore" && body.Kind != "move") ||
		(body.Kind == "setup") != (body.Settings != nil) || (body.Kind == "restore") != (body.Restore != nil) || (body.Kind == "move") != (body.Move != nil) ||
		body.Settings != nil && !body.Settings.clean() || body.Restore != nil && !body.Restore.clean() || body.Move != nil && !body.Move.clean() {
		return toolError("error", errStatusShape.Error())
	}
	body.RequestID, body.CreatedAt, body.ExpiresAt = publicString(body.RequestID), publicString(body.CreatedAt), publicString(body.ExpiresAt)
	if body.DoneAt != nil {
		at := publicString(*body.DoneAt)
		body.DoneAt = &at
	}
	out, err := json.Marshal(body)
	if err != nil {
		return toolError("error", "internal error")
	}
	what, tool := "back up", "request_database_setup"
	switch {
	case body.Restore != nil:
		what, tool = "restore", "request_restore"
	case body.Move != nil:
		what, tool = "move "+summaryField(body.Move.From)+" ("+body.Move.Mode+") to", "request_database_move"
	}
	text := fmt.Sprintf("Request to %s database %s: %s.", what, body.Name, body.State)
	switch {
	case body.State == "approved" && body.Restore != nil:
		text += body.Restore.text()
	case body.State == "approved" && body.Move != nil:
		text += body.Move.text()
	case body.State == "approved":
		text += " The settings are saved; list_databases shows the first backup, and run_database_backup starts one now."
	case body.State == "declined":
		text += " The person declined it; nothing changed."
	case body.State == "withdrawn":
		text += withdrawnText
	case body.State == "expired":
		text += " Nothing changed. Ask again with " + tool + " if it is still needed."
	default:
		text += " The person has not approved it yet."
	}
	return present(out, text)
}
