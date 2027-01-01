package store

import (
	"encoding/json"

	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"reflect"
	"regexp"
	"time"

	"github.com/google/uuid"
)

// serviceNameRe is the agent service name rule. A fallback unit name that
// fails it is not stored as the service name.
var serviceNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// IdempotencyTTL is how long a run, stop, or restart response is replayed.
const IdempotencyTTL = 24 * time.Hour

// ConfirmationTTL is how long a delegated confirmation stays usable.
const ConfirmationTTL = 5 * time.Minute

// HostPrograms is the agent hello programs object. A nil pointer on Host
// means the agent reported no policy file.
type HostPrograms struct {
	Enabled      bool     `json:"enabled"`
	RunAs        []string `json:"run_as"`
	AllowShell   bool     `json:"allow_shell"`
	PolicyHash   string   `json:"policy_hash"`
	Images       bool     `json:"images"`
	Docker       bool     `json:"docker"`
	Files        bool     `json:"files"`
	DockerHealth bool     `json:"docker_health"`
	Healthcheck  bool     `json:"healthcheck"`
	Logging      bool     `json:"logging"`
	HealthPolicy bool     `json:"health_policy"`
	// Secrets is hello.programs.secrets (api-v1 v1.22 item 5); absent = false.
	Secrets bool `json:"secrets"`
	// Projects is hello.programs.projects (api-v1 v1.23 item 1): the host's
	// runner.toml allowlist. Nil (JSON null) when the agent did not send it.
	// The API returns it only to org owners and admins (api-v1 v1.24 item 1).
	Projects []string `json:"projects"`
	// ProjectListed is computed by the API for the viewing project (api-v1
	// v1.23 item 1). It is never read from hello and nil in the store.
	ProjectListed *bool `json:"project_listed"`
	// SharedNetworks is hello.programs.shared_networks (api-v1 v1.25 item 2).
	// Nil (JSON null) when the agent did not send it (agents < 0.2.9).
	SharedNetworks []SharedNetwork `json:"shared_networks"`
	// EnvHash is hello.programs.env_hash (api-v1 v1.27 item 8, agent-protocol
	// v1.14 item 1); absent = false.
	EnvHash bool `json:"env_hash"`
	// Edge is hello.programs.edge (api-v1 v1.35 item 2, agent-protocol v1.15
	// item 2). Nil when the agent did not send it (agents < 0.2.11): the
	// edge is then not available.
	Edge *HostEdgePolicy `json:"edge,omitempty"`
	// HostFiles is hello.programs.host_files (api-v1 v1.44, agent-protocol
	// v1.18 item 3). Nil when the agent did not send it (agents before
	// v1.18): host file applies are then unsupported. The API never puts it
	// on a Host answer; the files route lists it.
	HostFiles []HostFile `json:"host_files,omitzero"`
	// AgentUpgrade is hello.programs.agent_upgrade (agent-protocol v1.20
	// item 2); absent = false. The API never puts it on a Host answer; the
	// Host carries agent_upgrade_allowed instead (api-v1 v1.48 item 4).
	AgentUpgrade bool `json:"agent_upgrade,omitempty"`
	// HostNetwork is hello.programs.host_network (agent-protocol v1.21 item
	// 2); absent = false. It gates ImageSpec network "host" (api-v1 v1.50
	// item 1). The API never puts it on a Host answer.
	HostNetwork bool `json:"host_network,omitempty"`
	// ImageHealthcheckPolicy is hello.programs.image_healthcheck_policy
	// (agent-protocol v1.28 item 3); absent = false. It gates a service whose
	// on_unhealthy acts and that has no healthcheck of its own (api-v1 v1.63
	// item 2). The API never puts it on a Host answer.
	ImageHealthcheckPolicy bool `json:"image_healthcheck_policy,omitempty"`
	// AutoActionLines is hello.programs.auto_action_lines (agent-protocol
	// v1.29, api-v1 v1.68): the agent sends auto_action lines once the
	// config enables them.
	AutoActionLines bool `json:"auto_action_lines,omitempty"`
	// RemovePrev is hello.programs.remove_prev (agent-protocol v1.35, api-v1
	// v1.86); absent = false. The agent's image_remove also removes the
	// entry's kept previous container. The API never puts it on a Host answer.
	RemovePrev bool `json:"remove_prev,omitempty"`
	// ListenerActivity is hello.programs.listener_activity (agent-protocol
	// v1.37, api-v1 v1.88); absent = false. The agent reports the connections
	// of each listening port. The API never puts it on a Host answer.
	ListenerActivity bool `json:"listener_activity,omitempty"`
	// EdgeLogs is hello.programs.edge_logs (agent-protocol v1.43, api-v1
	// v1.150); absent = false. The agent runs edge_logs, and its edge's lines
	// leave the visitor out. The API never puts it on a Host answer; edge.logs
	// says it.
	EdgeLogs bool `json:"edge_logs,omitempty"`
	// LogLimits is hello.programs.log_limits (agent-protocol v1.44, api-v1
	// v1.153); absent = false. The agent keeps the age limit of logs. The API
	// never puts it on a Host answer; a project's log limit says it.
	LogLimits bool `json:"log_limits,omitempty"`
	// ImageCleanup is hello.programs.image_cleanup (agent-protocol v1.38,
	// api-v1 v1.89): whether runner.toml lets the console delete images no
	// container uses. Nil when the agent did not send it: it has no such
	// tasks. The API never puts it on a Host answer; the host check says it.
	ImageCleanup *bool `json:"image_cleanup,omitempty"`
	// ConsolePolicy is hello.programs.console_policy (agent-protocol v1.22
	// item 1, api-v1 v1.51); absent = false. The host's root lets org owners
	// and admins change edge, images and projects from the console.
	ConsolePolicy bool `json:"console_policy,omitempty"`
	// ImagePatterns is hello.programs.image_patterns, sent only when
	// ConsolePolicy is true. The API never puts it on a Host answer; the
	// org-scoped policy route returns it to org owners and admins.
	ImagePatterns []string `json:"image_patterns,omitzero"`
	// PrivatePorts is hello.programs.private_ports (api-v1 v1.83,
	// agent-protocol v1.34). Nil when the agent did not send it: private
	// ports are then unsupported.
	PrivatePorts *HostPrivatePorts `json:"private_ports,omitempty"`
}

// HostPrivatePorts is the host's private network: the interface its root
// named in runner.toml ("" when private ports are off) and that interface's
// private IPv4 address when the agent connected ("" when it had none).
type HostPrivatePorts struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
}

// HostEdgePolicy is the runner.toml edge switch and the Caddy image digest
// the agent release pins.
type HostEdgePolicy struct {
	Enabled bool   `json:"enabled"`
	Image   string `json:"image"`
}

// EdgeAvailable reports whether the host's policy allows the edge.
func (p *HostPrograms) EdgeAvailable() bool {
	return p != nil && p.Edge != nil && p.Edge.Enabled
}

// SharedNetwork is one runner.toml shared network (agent-protocol v1.13).
// Projects is the member slugs, never nil once parsed from hello. The API
// sets it to nil for callers who are not org admins (api-v1 v1.25 item 2);
// omitzero leaves a nil Projects out of the JSON, and an empty list stays [].
type SharedNetwork struct {
	Name     string   `json:"name"`
	Subnet   string   `json:"subnet"`
	Projects []string `json:"projects,omitzero"`
}

// CloneSharedNetworks is a deep copy. nil stays nil, and a nil Projects
// stays nil.
func CloneSharedNetworks(nets []SharedNetwork) []SharedNetwork {
	if nets == nil {
		return nil
	}
	out := make([]SharedNetwork, len(nets))
	for i, n := range nets {
		out[i] = n
		if n.Projects != nil {
			out[i].Projects = append([]string{}, n.Projects...)
		}
	}
	return out
}

// ProgramSpec is the stored program document. Env, Args, EnvSets and
// SecretEnv are never nil after a write or a read. EnvSets and SecretEnv are
// api-v1 v1.22 item 1; a document stored before v1.22 reads as empty.
type ProgramSpec struct {
	Dir       string            `json:"dir"`
	Exec      string            `json:"exec"`
	Args      []string          `json:"args"`
	Shell     bool              `json:"shell"`
	RunAs     string            `json:"run_as"`
	Env       map[string]string `json:"env"`
	EnvSets   []string          `json:"env_sets"`
	SecretEnv map[string]string `json:"secret_env"`
	Port      *int              `json:"port"`
	Restart   string            `json:"restart"`
}

// Norm makes Args, Env, EnvSets and SecretEnv non-nil.
func (s *ProgramSpec) Norm() {
	if s.Args == nil {
		s.Args = []string{}
	}
	if s.Env == nil {
		s.Env = map[string]string{}
	}
	if s.EnvSets == nil {
		s.EnvSets = []string{}
	}
	if s.SecretEnv == nil {
		s.SecretEnv = map[string]string{}
	}
}

// Program is the catalog form of the stored spec, for spec_hash and env
// resolution. Display is not stored and stays empty.
func (s ProgramSpec) Program() catalog.Program {
	return catalog.Program{
		Dir: s.Dir, Exec: s.Exec, Args: s.Args, Shell: s.Shell, RunAs: s.RunAs,
		Env: s.Env, EnvSets: s.EnvSets, SecretEnv: s.SecretEnv, Port: s.Port, Restart: s.Restart,
	}
}

// CatalogEntry is one program the project may run. MyActions is filled by
// the API for the caller; the store leaves it nil. LastDeployedAt (api-v1
// v1.21) is filled by the API on the list and single-entry reads from
// CatalogLastDeployed; it is nil (JSON null) everywhere else.
type CatalogEntry struct {
	ID             uuid.UUID       `json:"id"`
	ProjectID      uuid.UUID       `json:"project_id"`
	Name           string          `json:"name"`
	Kind           string          `json:"kind"`
	Spec           ProgramSpec     `json:"spec"`
	ImageRaw       json.RawMessage `json:"-"`
	SpecHash       string          `json:"spec_hash"`
	CommandDisplay string          `json:"command_display"`
	CreatedBy      uuid.UUID       `json:"created_by"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	MyActions      []string        `json:"my_actions"`
	LastDeployedAt *time.Time      `json:"last_deployed_at"`
}

// CatalogWrite is a new or replaced catalog entry.
// Kind is program or image. Empty means program.
// ImageRaw is the ImageSpec JSON when Kind is image.
type CatalogWrite struct {
	Name           string
	Kind           string
	Spec           ProgramSpec
	ImageRaw       json.RawMessage
	SpecHash       string
	CommandDisplay string
	Actor          uuid.UUID
	At             time.Time
	// Private is the entry's private set write (api-v1 v1.33 item 6). nil
	// leaves the private set as it is.
	Private *PrivateEnv
	// PlanBody, when set, is what CommitCatalogWrite compares with the stored
	// plan body instead of ImageRaw: a plan with new private keys stores them
	// in their object form.
	PlanBody json.RawMessage
}

// MarshalJSON returns a program entry with its ProgramSpec (the v1.6 fields
// plus env_sets and secret_env from api-v1 v1.22). An image entry returns its
// stored ImageSpec instead of the program spec.
func (e CatalogEntry) MarshalJSON() ([]byte, error) {
	if e.Kind != "image" {
		type alias CatalogEntry
		return json.Marshal(alias(e))
	}
	spec := e.ImageRaw
	if len(spec) == 0 {
		spec = json.RawMessage("null")
	} else {
		spec = ensureFiles(spec)
	}
	return json.Marshal(struct {
		ID             uuid.UUID       `json:"id"`
		ProjectID      uuid.UUID       `json:"project_id"`
		Name           string          `json:"name"`
		Kind           string          `json:"kind"`
		Spec           json.RawMessage `json:"spec"`
		SpecHash       string          `json:"spec_hash"`
		CommandDisplay string          `json:"command_display"`
		CreatedBy      uuid.UUID       `json:"created_by"`
		CreatedAt      time.Time       `json:"created_at"`
		UpdatedAt      time.Time       `json:"updated_at"`
		MyActions      []string        `json:"my_actions"`
		LastDeployedAt *time.Time      `json:"last_deployed_at"`
	}{
		ID: e.ID, ProjectID: e.ProjectID, Name: e.Name, Kind: e.Kind, Spec: spec,
		SpecHash: e.SpecHash, CommandDisplay: e.CommandDisplay, CreatedBy: e.CreatedBy,
		CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt, MyActions: e.MyActions,
		LastDeployedAt: e.LastDeployedAt,
	})
}

// ensureFiles adds "files":[] when a stored image spec omitted the key.
// A spec that already has the key is returned unchanged.
func ensureFiles(raw json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return raw
	}
	if _, ok := fields["files"]; ok {
		return raw
	}
	fields["files"] = json.RawMessage(`[]`)
	out, err := json.Marshal(fields)
	if err != nil {
		return raw
	}
	return out
}

// CatalogGrant is one subject allowed to act on an entry.
// Subject is role:admin, role:viewer, or user:<uuid>.
type CatalogGrant struct {
	Subject string   `json:"subject"`
	Actions []string `json:"actions"`
}

// CatalogConfirmation is a single-use delegated action, stored by token hash.
type CatalogConfirmation struct {
	UserID         uuid.UUID
	ProjectID      uuid.UUID
	EntryID        uuid.UUID
	EntryName      string
	HostID         uuid.UUID
	Action         string
	SpecHash       string
	IdempotencyKey string
	RequestHash    []byte
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         *time.Time
	// ImageDigest and ImageForce rebuild a confirmed rollback or deploy.
	// They are nil for program actions. They are not secrets.
	ImageDigest *string
	ImageForce  *bool
	// Via is audit.ViaAssistant on a plan of the console's assistant, else
	// audit.ViaMCP. Every plan table has it (api-v1 v1.124).
	Via string
}

// ServiceConfirmation is a single-use delegated health-check replacement.
// It is stored by token hash in app.service_confirmations, separate from
// catalog confirmations. Checks is the normalized set to apply. RequestHash
// binds the request. CurrentHash binds the check set at issue time.
type ServiceConfirmation struct {
	UserID uuid.UUID
	// ProjectID is the service's project; nil for an org-level service (api-v1 v1.24).
	ProjectID      *uuid.UUID
	ServiceID      uuid.UUID
	Action         string
	RequestHash    []byte
	CurrentHash    []byte
	Checks         []HealthCheckInput
	IdempotencyKey string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         *time.Time
	Via            string // as CatalogConfirmation.Via
}

// CatalogWriteConfirmation is a single-use delegated catalog create, update,
// clone, delete, or remove_leftover. It is stored by token hash in
// app.catalog_write_confirmations. Body is the normalized ImageSpec for
// create and update, nil for delete or {"remove_containers": true} (api-v1
// v1.79), and nil for remove_leftover. HostID is set only for
// remove_leftover: the host whose container of the deleted entry
// EntryName is removed.
// It is never returned on the 202. BaseSpecHash is empty for create; the
// store writes that empty string, and a nil Body, as SQL NULL. RequestHash
// binds the request. It does not include the idempotency key.
type CatalogWriteConfirmation struct {
	UserID         uuid.UUID
	ProjectID      uuid.UUID
	Action         string
	EntryName      string
	BaseSpecHash   string
	Body           json.RawMessage
	RequestHash    []byte
	IdempotencyKey string
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         *time.Time
	HostID         *uuid.UUID
	Via            string // as CatalogConfirmation.Via
}

// SameJSON reports whether a and b are the same JSON value.
// Object key order does not matter. A nil slice and a JSON null are not equal.
func SameJSON(a, b []byte) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == 0 && len(b) == 0
	}
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

// IdempotencyRecord is one stored run, stop, or restart response.
// Body is the full JSON envelope. Pending means the response is not stored yet.
type IdempotencyRecord struct {
	RequestHash []byte
	Status      int
	Body        []byte
	CreatedAt   time.Time
	Pending     bool
}

// DiscoveredOwner is the agent-protocol v1.3 owner object.
type DiscoveredOwner struct {
	Kind    string
	Project string
	Entry   string
}

// PlaceDiscovered decides the service row for one reported item.
// lookup reports the project id when that slug names a live project in the
// host's org with deploy access to the host and a live catalog entry of the
// given name and kind (api-v1 v1.24 item 6). A matching owner is stored as
// source owned. Anything else is an org-level discovered row: project nil.
// A program owner that misses falls back to the unit name. An image owner
// that misses keeps the reported container name.
func PlaceDiscovered(item Discovered, lookup func(slug, entry, kind string) (uuid.UUID, bool)) (name, source string, projectID *uuid.UUID, catalog *string) {
	if item.Owner == nil || item.Owner.Project == "" || item.Owner.Entry == "" {
		return item.Name, "discovered", nil, nil
	}
	if item.Owner.Kind != "program" && item.Owner.Kind != "image" {
		return item.Name, "discovered", nil, nil
	}
	if id, ok := lookup(item.Owner.Project, item.Owner.Entry, item.Owner.Kind); ok {
		ce := item.Owner.Entry
		return item.Owner.Entry, "owned", &id, &ce
	}
	if item.Owner.Kind == "image" {
		return item.Name, "discovered", nil, nil
	}
	name = item.Name
	if item.SystemdUnit != nil && serviceNameRe.MatchString(*item.SystemdUnit) {
		name = *item.SystemdUnit
	}
	return name, "discovered", nil, nil
}

// workloadID names the container or systemd unit a service row or report
// describes: "container:<name>" or "systemd:<scope>:<unit>", or "" when it
// names neither (a process row, or a row without the field).
func workloadID(kind string, container, unit, scope *string) string {
	switch {
	case kind == "container" && container != nil && *container != "":
		return "container:" + *container
	case kind == "systemd" && unit != nil && *unit != "":
		s := ""
		if scope != nil {
			s = *scope
		}
		return "systemd:" + s + ":" + *unit
	}
	return ""
}

// DifferentWorkload reports whether an existing row (kind, container name,
// systemd unit and scope) and a reported item both name a container or unit
// and those differ (api-v1 v1.69). An org-level discovered row of a
// different workload may give its name to an owned report; one of the same
// workload, or one that names none, may not.
func DifferentWorkload(kind string, container, unit, scope *string, item Discovered) bool {
	a := workloadID(kind, container, unit, scope)
	b := workloadID(item.Kind, item.ContainerName, item.SystemdUnit, item.SystemdScope)
	return a != "" && b != "" && a != b
}

// ReportedNames is every name a services report may place a row under:
// each item's name and each owner's entry. A row renamed out of an owned
// report's way avoids them (api-v1 v1.69).
func ReportedNames(items []Discovered) map[string]bool {
	out := make(map[string]bool, len(items)*2)
	for _, item := range items {
		out[item.Name] = true
		if item.Owner != nil && item.Owner.Entry != "" {
			out[item.Owner.Entry] = true
		}
		if item.SystemdUnit != nil {
			out[*item.SystemdUnit] = true
		}
	}
	return out
}

// ReportedByOther reports whether name is a name that an item of the report
// other than items[self] may place a row under (as ReportedNames).
func ReportedByOther(items []Discovered, self int, name string) bool {
	for i, item := range items {
		if i == self {
			continue
		}
		if item.Name == name || (item.Owner != nil && item.Owner.Entry == name) || (item.SystemdUnit != nil && *item.SystemdUnit == name) {
			return true
		}
	}
	return false
}

// FallbackRow is what OwnedFallbackName needs to know of the row on the
// host that holds a candidate name.
type FallbackRow struct {
	Source string
	// Project is the row's project: Same is true when it is the reporting
	// project, OrgLevel when the row has none.
	Same, OrgLevel bool
	CatalogEntry   *string
	// The row's workload, for the same-workload check on a row of this
	// project whose ownership ended (CatalogEntry nil).
	Kind                   string
	Container, Unit, Scope *string
}

// OwnedFallbackName is the name an owned report of entry, from the project
// whose slug the agent reported, is stored under when a row of another
// project holds the entry's name on the host (api-v1 v1.73): the first of
// <slug>-<entry>, <slug>-<entry>-2, … that no other item of the report
// names and no row holds, or whose row is this project's row for this entry
// (or one of the same container or unit whose ownership ended), or an
// org-level row (the v1.69 rule then decides). keep is the name of the project's live owned row for this entry
// on the host, or "": it is kept while no other item of the report names
// it, so a lower candidate that frees up does not move the entry to a new
// row (DD re3c). row looks the candidate up: nil when no row has it. It
// returns ErrConflict when no name is free.
func OwnedFallbackName(slug, entry, keep string, items []Discovered, self int, row func(name string) (*FallbackRow, error)) (string, error) {
	if keep != "" && !ReportedByOther(items, self, keep) {
		return keep, nil
	}
	var lookupErr error
	name, err := Unique(slug+"-"+entry, MaxServiceName, func(c string) bool {
		if ReportedByOther(items, self, c) {
			return true
		}
		r, err := row(c)
		if err != nil {
			lookupErr = err
			return true
		}
		if r == nil {
			return false
		}
		if r.Source == "declared" {
			return true
		}
		if r.OrgLevel {
			return false
		}
		if !r.Same {
			return true
		}
		if r.CatalogEntry == nil {
			// Ownership ended: free only for the same workload (DD n51h).
			return DifferentWorkload(r.Kind, r.Container, r.Unit, r.Scope, items[self])
		}
		return *r.CatalogEntry != entry
	})
	if lookupErr != nil {
		return "", lookupErr
	}
	return name, err
}

// MaxServiceName is the cap on a name chosen for a renamed service row.
const MaxServiceName = 63

// PlanJSON is what a confirmed write is compared with: PlanBody when set,
// else ImageRaw.
// CloneSource is the source entry name of a clone plan body
// {"source": name} (api-v1 v1.66), or "" when the body has none.
func CloneSource(body json.RawMessage) string {
	var b struct {
		Source string `json:"source"`
	}
	if json.Unmarshal(body, &b) != nil {
		return ""
	}
	return b.Source
}

func (w CatalogWrite) PlanJSON() json.RawMessage {
	if w.PlanBody != nil {
		return w.PlanBody
	}
	return w.ImageRaw
}
