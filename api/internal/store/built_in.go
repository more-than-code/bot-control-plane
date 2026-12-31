package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// The built-in services a project can turn off (api-v1 v1.152,
// docs/spec-builtin-switch.md). The names are also the JSON keys and the keys
// of the audit detail.
const (
	BuiltInDatabaseJobs = "database_jobs"
	BuiltInFileCopy     = "file_copy"
	BuiltInWeb          = "web"
)

// BuiltIn is a project's switches. The zero value has everything on.
type BuiltIn struct {
	DatabaseJobs BuiltInSwitch `json:"database_jobs"`
	FileCopy     BuiltInSwitch `json:"file_copy"`
	Web          BuiltInSwitch `json:"web"`
}

// Switch is the switch called name, or nil.
func (b *BuiltIn) Switch(name string) *BuiltInSwitch {
	switch name {
	case BuiltInDatabaseJobs:
		return &b.DatabaseJobs
	case BuiltInFileCopy:
		return &b.FileCopy
	case BuiltInWeb:
		return &b.Web
	}
	return nil
}

// BuiltInNames is every switch, in the order the console lists them.
func BuiltInNames() []string {
	return []string{BuiltInWeb, BuiltInDatabaseJobs, BuiltInFileCopy}
}

// BuiltInSwitch is one switch: on, or off since OffAt.
type BuiltInSwitch struct {
	OffAt *time.Time `json:"off_at"`
	// OffBy is the name of the person who turned it off. Only GET
	// /v1/projects/{id} sets it.
	OffBy string `json:"off_by,omitempty"`
}

func (b BuiltInSwitch) On() bool { return b.OffAt == nil }

func (b BuiltInSwitch) MarshalJSON() ([]byte, error) {
	type plain BuiltInSwitch
	return json.Marshal(struct {
		On bool `json:"on"`
		plain
	}{b.On(), plain(b)})
}

// BuiltInStore changes the switches.
type BuiltInStore interface {
	// SetBuiltIn turns the named switches of a project on or off and reports
	// which of them changed. Turning on DatabaseJobs starts each database's
	// schedule again at its next normal time after at, and counts "no recent
	// backup" from at.
	SetBuiltIn(ctx context.Context, projectID uuid.UUID, on map[string]bool, at time.Time) (Project, []string, error)
	// LastProjectAudit is the project's newest allowed audit row of action
	// whose detail has key, or ErrNotFound.
	LastProjectAudit(ctx context.Context, projectID uuid.UUID, action, key string) (AuditEntry, error)
}
