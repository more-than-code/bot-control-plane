package store

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// Copies of a project's volume from one host to another (api-v1 v1.141,
// migration 0085, spec docs/spec-volume-copy.md).

// VolumeCopyEntryPrefix starts the name of both containers of a copy. No
// catalog entry may use it, and no list of containers shows such a container.
const VolumeCopyEntryPrefix = "deploybot-copy-"

// RequestTypeVolumeCopy is a copy request in the open-requests list.
const RequestTypeVolumeCopy = "volume_copy"

// ErrTooManyVolumeCopyRequests refuses one more open request.
var ErrTooManyVolumeCopyRequests = errors.New("you have too many open volume copy requests; approve or decline one first")

// Modes of a copy.
const (
	VolumeCopyRehearsal = "rehearsal"
	VolumeCopyFinal     = "final"
)

// Steps of a running copy. Nothing is stopped before VolumeCopyStop, and
// nothing is written before VolumeCopyCopy.
const (
	VolumeCopyCheck = "check"
	VolumeCopyStop  = "stop"
	VolumeCopyCopy  = "copy"
)

// Where the temporary route is. It is served in VolumeRouteOn only.
const (
	VolumeRouteNone = ""
	VolumeRouteOn   = "on"
	VolumeRouteOff  = "off"  // taken out, and the host has not confirmed it
	VolumeRouteGone = "gone" // confirmed
)

// Where the container of one side is.
const (
	VolumeRunNone  = ""
	VolumeRunSent  = "sent"  // it may be running
	VolumeRunEnded = "ended" // it ended, and may still be there
	VolumeRunGone  = "gone"  // the host confirmed that there is none
)

// What the copy did to the new volume.
const (
	VolumeUntouched = ""
	VolumeFilling   = "filling" // told to write: it may hold the marker and files
	VolumeClean     = "clean"   // the marker is confirmed gone
	VolumeForeign   = "foreign" // it holds something that is not this copy's, left alone
	VolumeLost      = "lost"    // the host is gone, so nobody can look
)

// VolumeCopySide is one of the two containers.
type VolumeCopySide struct {
	HostID   uuid.UUID `json:"-"`
	HostName string    `json:"-"` // read with the row, never written
	// TokenHash is of the token of the container that is there now, nil
	// without one. TaskID is that container's task.
	TokenHash []byte     `json:"-"`
	TaskID    *uuid.UUID `json:"-"`
	// Key is the first public key that the side handed in. It is final.
	Key    string     `json:"key,omitempty"`
	Run    string     `json:"run,omitempty"`
	SentAt *time.Time `json:"sent_at,omitempty"`
	SeenAt *time.Time `json:"seen_at,omitempty"`
	// Cleanup: the container only finishes or empties, after the copy ended.
	Cleanup bool              `json:"cleanup,omitempty"`
	State   volumecopy.State  `json:"state,omitempty"`
	Reason  volumecopy.Reason `json:"reason,omitempty"`
	Counts  volumecopy.Counts `json:"counts"`
}

// VolumeCopy is one approved copy. State is a run's.
type VolumeCopy struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	// ProjectSlug, and that the project was deleted, are read with the row,
	// never written.
	ProjectSlug string
	Gone        bool
	Entry       string
	Volume      string
	ToVolume    string
	Mode        string
	CreatedAt   time.Time
	RequestedBy *uuid.UUID
	Via         string

	State string
	Step  string
	// Wait says why a queued copy has not started.
	Wait       string
	Reason     string
	StartedAt  *time.Time
	DeadlineAt *time.Time
	FinishedAt *time.Time
	LimitSec   int

	// Old is the host that is copied from, New the one that is copied to.
	Old VolumeCopySide
	New VolumeCopySide
	// Held is the containers on the old host that a final copy stops, as they
	// were approved.
	Held []HeldService

	// SigningKey is the public half of the copy's own signing key and
	// Certificate the one certificate that it signed. The private half is
	// never stored, so both are written once.
	SigningKey  string
	Certificate string

	// Listens is volumecopy.SideOld or SideNew: the side whose host takes the
	// connection, at Hostname and Path, on Port of its loopback address.
	Listens  string
	Hostname string
	Path     string
	Port     int
	Route    string

	Target string
	// Open is true until nothing of the copy is left to do.
	Open bool
}

// Side is the side that name names.
func (c *VolumeCopy) Side(name string) *VolumeCopySide {
	if name == volumecopy.SideOld {
		return &c.Old
	}
	return &c.New
}

// SideOf is the name of the side whose container has the token of hash, or "".
func (c *VolumeCopy) SideOf(hash []byte) string {
	for _, name := range []string{volumecopy.SideOld, volumecopy.SideNew} {
		if token := c.Side(name).TokenHash; len(token) > 0 && bytes.Equal(token, hash) {
			return name
		}
	}
	return ""
}

// Active reports whether the copy waits or runs.
func (c VolumeCopy) Active() bool { return c.State == RunQueued || c.State == RunRunning }

// Holds reports whether nothing may use volume on hostID now: on the new host
// from the start until the marker or the files are confirmed gone, on the old
// one while a final copy runs and until its services were started again.
func (c VolumeCopy) Holds(hostID uuid.UUID, volume string) bool {
	switch {
	case hostID == c.New.HostID && volume == c.ToVolume:
		return c.State == RunRunning || c.Target == VolumeFilling
	case hostID == c.Old.HostID && volume == c.Volume && c.Mode == VolumeCopyFinal:
		return c.State == RunRunning || c.State == RunFailed && c.Restarts()
	}
	return false
}

// Restarts reports whether a service is still to be started again.
func (c VolumeCopy) Restarts() bool {
	return slices.ContainsFunc(c.Held, func(h HeldService) bool { return h.State == HeldStopped })
}

// Overlaps reports whether two copies use one volume of a host.
func (c VolumeCopy) Overlaps(o VolumeCopy) bool {
	type place struct {
		host   uuid.UUID
		volume string
	}
	mine := []place{{c.Old.HostID, c.Volume}, {c.New.HostID, c.ToVolume}}
	return c.ProjectID == o.ProjectID &&
		(slices.Contains(mine, place{o.Old.HostID, o.Volume}) || slices.Contains(mine, place{o.New.HostID, o.ToVolume}))
}

// ErrVolumeCopyFinal is a change that a copy never takes.
var ErrVolumeCopyFinal = errors.New("that part of the copy is final")

// VolumeCopyChange is nil when a copy may go from old to next. Both stores
// check it with the row locked. The outcome is final: a copy that ended stays
// as it ended, whatever a container reports later. So are the first key of
// each side, the signing key and the certificate, and that all is done.
func VolumeCopyChange(old, next VolumeCopy) error {
	kept := func(a, b string) bool { return a == "" || a == b }
	same := func(a, b *time.Time) bool { return a != nil && b != nil && a.Equal(*b) }
	switch {
	case !old.Open,
		old.State == RunRunning && next.State == RunQueued,
		!old.Active() && (next.State != old.State || next.Reason != old.Reason || !same(next.FinishedAt, old.FinishedAt)),
		!kept(old.Old.Key, next.Old.Key), !kept(old.New.Key, next.New.Key),
		!kept(old.SigningKey, next.SigningKey), !kept(old.Certificate, next.Certificate):
		return ErrVolumeCopyFinal
	case next.Active() != (next.FinishedAt == nil), (next.State == RunFailed) != (next.Reason != ""), next.Active() && !next.Open:
		return ErrInvalid
	}
	return nil
}

// VolumeCopyAsk is what a request asks for.
type VolumeCopyAsk struct {
	Entry      string    `json:"entry"`
	Volume     string    `json:"volume"`
	ToVolume   string    `json:"to_volume"`
	FromHostID uuid.UUID `json:"from_host_id"`
	ToHostID   uuid.UUID `json:"to_host_id"`
	Mode       string    `json:"mode"`
}

// VolumeCopyRequest is a proposal that the person who asked approves.
type VolumeCopyRequest struct {
	RequestMeta
	VolumeCopyAsk
}

// DeployedVolumes is a deploy or rollback of an entry on a host and the
// volumes of its container.
type DeployedVolumes struct {
	Action   string // "" when it was not stored
	Outcome  string
	InFlight bool
	SpecHash string
	// Volumes counts only when Known: rows from before migration 0085 have none.
	Volumes []string
	Known   bool
}

// VolumeCopyScope is whose copies to list: those of ProjectID, or those from
// or to HostID, of Projects only, nil for any.
type VolumeCopyScope struct {
	ProjectID *uuid.UUID
	HostID    *uuid.UUID
	Projects  []uuid.UUID
}

// VolumeCopyStore keeps the copies and the requests for them.
type VolumeCopyStore interface {
	// CreateVolumeCopyRequest stores a pending request, as CreateValueRequest
	// does: one open request per user, project, entry and volume.
	CreateVolumeCopyRequest(ctx context.Context, hash []byte, in VolumeCopyRequest) error
	GetVolumeCopyRequest(ctx context.Context, hash []byte) (VolumeCopyRequest, error)
	// ApproveVolumeCopyRequest marks a pending request of userID approved and
	// stores in as a waiting copy, both or neither. An open copy that uses one
	// of the two volumes is ErrConflict, a service in in.Held that a run of a
	// database holds ErrServiceHeld.
	ApproveVolumeCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, in VolumeCopy) error
	DeclineVolumeCopyRequest(ctx context.Context, hash []byte, userID uuid.UUID, at time.Time) error

	// GetVolumeCopy is one copy, or ErrNotFound.
	GetVolumeCopy(ctx context.Context, id uuid.UUID) (VolumeCopy, error)
	// VolumeCopyByToken is the open copy with a container whose token has hash,
	// or ErrNotFound.
	VolumeCopyByToken(ctx context.Context, hash []byte) (VolumeCopy, error)
	// VolumeCopyByTask is the copy with a container of taskID, or ErrNotFound.
	VolumeCopyByTask(ctx context.Context, taskID uuid.UUID) (VolumeCopy, error)
	// ListOpenVolumeCopies is every open copy, oldest first.
	ListOpenVolumeCopies(ctx context.Context) ([]VolumeCopy, error)
	// ListLastVolumeCopies is the newest copy of each volume between the same
	// two hosts in a live project, newest first, at most max (api-v1 v1.151).
	ListLastVolumeCopies(ctx context.Context, of VolumeCopyScope, max int) ([]VolumeCopy, error)
	// LastVolumeRehearsal is the newest good rehearsal of the same volume
	// between the same hosts, or ErrNotFound.
	LastVolumeRehearsal(ctx context.Context, projectID, fromHostID, toHostID uuid.UUID, volume string) (VolumeCopy, error)
	// UpdateVolumeCopy changes one copy with its row locked and returns it.
	// An error of change stores nothing, and so does what VolumeCopyChange
	// refuses. change must not call the store.
	UpdateVolumeCopy(ctx context.Context, id uuid.UUID, change func(*VolumeCopy) error) (VolumeCopy, error)
	// PruneVolumeCopies deletes copies that ended before before and are not open.
	PruneVolumeCopies(ctx context.Context, before time.Time) error

	// ListDeployedVolumes is the newest max deploys and rollbacks of an entry
	// on a host, newest first.
	ListDeployedVolumes(ctx context.Context, entryID, hostID uuid.UUID, max int) ([]DeployedVolumes, error)
}

// Clone is a copy that shares nothing that can change.
func (c VolumeCopy) Clone() VolumeCopy {
	c.Held = slices.Clone(c.Held)
	for _, side := range []*VolumeCopySide{&c.Old, &c.New} {
		side.TokenHash = slices.Clone(side.TokenHash)
	}
	return c // pointers are replaced, never written through
}

// Asked reports whether c is what req asks for.
func (c VolumeCopy) Asked(req VolumeCopyRequest) bool {
	return c.ProjectID == req.ProjectID && req.VolumeCopyAsk == VolumeCopyAsk{Entry: c.Entry, Volume: c.Volume, ToVolume: c.ToVolume,
		FromHostID: c.Old.HostID, ToHostID: c.New.HostID, Mode: c.Mode}
}
