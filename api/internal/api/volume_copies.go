package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// Copies of a project's volume from one host to another (api-v1 v1.141,
// docs/spec-volume-copy.md): the words of it, and which containers have to do
// with a volume. The copy itself is in volume_copy_sweep.go, what its two
// containers ask in volume_copy_job.go, the requests in volume_copy_requests.go.

const (
	// copyImage is the deploybot-copy image of every copy, always by digest.
	// .github/workflows/copy-image.yml builds it and prints the digest.
	copyImage = "ghcr.io/more-than-code/deploybot-copy@sha256:6ad13e5a2801de4c9e02768757c29093a4b5b150b8c80b679dcdaefdb40067e2"
	// serverImage is the image that Deploybot itself runs from.
	serverImage = "more-than-code/deploybot-server"

	// deployedRows is how many deploys of an entry on a host are looked at to
	// tell what volumes its containers have. More than that is not known.
	deployedRows = 200
)

// Reasons of a copy that the API finds itself, besides those of a backup.
// The program's own are volumecopy.Reason*.
const (
	reasonCopyBusy      = "deploy_running"
	reasonCopyUnknown   = "volumes_unknown"
	reasonCopyPrevious  = "previous_container"
	reasonCopyLeftover  = "deleted_entry"
	reasonCopyQuiet     = "container_unknown"
	reasonCopyInUse     = "volume_in_use"
	reasonCopyServices  = "services_changed"
	reasonCopyRole      = "role_lost"
	reasonCopyHeld      = "service_held"
	reasonCopyNothing   = "volume_empty"
	reasonCopyNoWay     = "no_public_way"
	reasonCopyKey       = "key_changed"
	reasonCopyDeploybot = "deploybot_itself"
)

// copyReasons is one sentence for each reason that means something else for a
// copy than for a backup, or is only its own. copyReason has them all. None
// quotes a value.
var copyReasons = map[string]string{
	reasonRunImage:       "the host does not allow the image ghcr.io/more-than-code/deploybot-copy; an org admin allows it on the host's Policy tab",
	reasonRunHostRefused: "the host refused to run the copy's container; one reason can be that it already holds as many containers as its max_containers allows",
	reasonRunNotStarted:  "the host could not get or start the copy's image",
	reasonRunHostBusy:    "a host was busy with other work",
	reasonRunHostOffline: "a host was offline",
	reasonRunHostGone:    "a host was removed",
	reasonRunAccess:      "the project no longer has deploy access to both hosts",
	reasonRunNoResult:    "a container of the copy went silent",
	reasonRunWaited:      "it could not start within half an hour",
	reasonMoveGone:       "the project was deleted",

	reasonCopyBusy:       "a deploy that may use the volume was running",
	reasonCopyUnknown:    "it can't be told which volumes a running container uses; deploy its entry again, then try again",
	reasonCopyPrevious:   "a kept previous container uses the volume and could start by itself; deploy its entry again, then try again",
	reasonCopyLeftover:   "a container of a deleted entry is still on the host; remove it, then try again",
	reasonCopyQuiet:      "a host did not say whether a container runs",
	reasonCopyInUse:      "an app on the new host uses the new volume; stop it or remove it there, or choose another volume name",
	reasonCopyServices:   "another app than the approved ones uses the volume on the old host",
	reasonCopyRole:       "the person who approved it is no longer an owner or admin of the project",
	reasonRunTurnedOff:   "file copy was turned off for this project",
	reasonCopyHeld:       "a restore or a move of a database, or another copy, holds an app that uses the volume",
	reasonCopyNothing:    "the volume on the old host is empty, so there is nothing to copy; check the host and the name of the volume",
	reasonCopyNoWay:      "neither host can take a connection from the other; turn on Deploybot's web proxy (the edge) on one of them and give the project a hostname there",
	reasonCopyRoute:      "the web proxy of the host that takes the connection did not take the temporary address in time",
	reasonCopyKey:        "a container handed in a second key, so the copy was ended",
	reasonCopyDeploybot:  "the volumes of Deploybot's own project can't be copied: it would stop itself",
	reasonRunServiceStop: "an app could not be stopped",

	string(volumecopy.ReasonConfig):      "it was started with wrong settings; this is a Deploybot error",
	string(volumecopy.ReasonAPI):         "Deploybot could not be reached from a host",
	string(volumecopy.ReasonAPIRefused):  "Deploybot no longer waited for this copy",
	string(volumecopy.ReasonConnect):     "one host could not reach the other",
	string(volumecopy.ReasonLogin):       "the two hosts did not accept each other",
	string(volumecopy.ReasonClock):       "the clock of a host is wrong by more than five minutes",
	string(volumecopy.ReasonLost):        "the connection between the hosts was cut",
	string(volumecopy.ReasonPeer):        "the other side of the copy ended",
	string(volumecopy.ReasonNotEmpty):    "the new volume is not empty; choose another name, such as data2, and use it in the entry for the new host",
	string(volumecopy.ReasonSpace):       "the new host has not enough free disk space",
	string(volumecopy.ReasonItems):       "the volume holds more files than a copy may have",
	string(volumecopy.ReasonDevice):      "the volume holds a device file",
	string(volumecopy.ReasonPostgres):    "the volume holds a Postgres database; move it with a database move (request_database_move)",
	string(volumecopy.ReasonMarker):      "the volume holds a file with the name " + volumecopy.MarkerName + ", which a copy needs for itself",
	string(volumecopy.ReasonAttributes):  "the attributes of a file are too large to copy",
	string(volumecopy.ReasonRead):        "the old volume could not be read",
	string(volumecopy.ReasonWrite):       "the new volume could not be written",
	string(volumecopy.ReasonUnsupported): "the new host's disk can't keep an attribute of a file",
	string(volumecopy.ReasonDiffers):     "the new volume is not equal to what was sent",
	string(volumecopy.ReasonForeign):     "the new volume holds something that is not of this copy",
	string(volumecopy.ReasonTimeout):     "it took longer than its limit",
	string(volumecopy.ReasonStopped):     "a container of the copy was stopped",
	reasonCopyChanged:                    "something wrote to the old volume during the copy",
}

// reasonCopyChanged is the old side's second look that found a change.
const reasonCopyChanged = "changed"

func copyReason(code string) *noted {
	if copyReasons[code] != "" {
		return note(code, copyReasons)
	}
	return note(code, runReasons)
}

// volumeNames is the names of the volumes of img, never nil: the store takes
// nil for a deploy whose volumes nobody knows.
func volumeNames(img catalog.Image) []string {
	out := []string{}
	for _, v := range img.Volumes {
		out = append(out, v.Name)
	}
	return out
}

// volumeUse says whether a container has a volume.
type volumeUse int

const (
	useNo volumeUse = iota
	useMaybe
	useYes
)

// deployedUse is what the deploys of an entry on a host say about a volume.
type deployedUse struct {
	// current is the entry's container, previous the kept one of before. After
	// a rollback either may be either, and then both answers cover both.
	current, previous volumeUse
	// busy: a deploy that may use the volume is running.
	busy bool
	// hash is the spec of the newest good deploy, "" when it is not known.
	hash string
}

// useOf reads rows, newest first, until the containers that are there now are
// covered. cut says that there may be older rows. specHash and spec are the
// entry's as it stands now: rows from before volumes were stored are known only
// when they have the same spec.
func useOf(rows []store.DeployedVolumes, cut bool, specHash string, spec []string, volume string) deployedUse {
	var out deployedUse
	in := &out.current
	need, good, swapped := 1, 0, false
	add := func(row store.DeployedVolumes, to *volumeUse) {
		volumes := row.Volumes
		switch {
		case row.Known:
		case row.SpecHash != "" && row.SpecHash == specHash:
			volumes = spec
		default:
			*to = max(*to, useMaybe)
			return
		}
		if slices.Contains(volumes, volume) {
			*to = useYes
		}
	}
	for _, row := range rows {
		if row.InFlight {
			var use volumeUse
			if add(row, &use); row.Action == "rollback" {
				use = useMaybe // the container of before has volumes of its own
			}
			out.busy = out.busy || use != useNo
			continue
		}
		switch row.Outcome {
		case "refused", "auto_restarted", "auto_gave_up", "auto_log_limit", "auto_log_limit_failed":
			continue // nothing changed hands
		case "auto_rolled_back", "auto_failed":
			need, swapped = need+1, true
			continue
		}
		if row.Action == "rollback" {
			need, swapped = need+1, true
			continue
		}
		if add(row, in); row.Outcome != "succeeded" {
			continue
		}
		if good++; good == 1 && !swapped {
			out.hash = row.SpecHash
		}
		if good < need {
			continue
		}
		if in == &out.previous {
			return out
		}
		in, need = &out.previous, need+1
	}
	// The history ends here. Before the first deploy there was no container.
	if cut || good == 0 {
		out.current = max(out.current, useMaybe)
	}
	if cut {
		out.previous = max(out.previous, useMaybe)
	}
	return out
}

// volumeBlock is why a volume on a host can't be used for a copy now, and the
// entry that it is about.
type volumeBlock struct{ code, name string }

func (b volumeBlock) msg() string {
	if b.name == "" {
		return copyReason(b.code).Msg
	}
	return b.name + ": " + copyReason(b.code).Msg
}

// containerNow asks a host about an entry's container. found is false when
// there is none, and ok when the host did not say.
func (s *Server) containerNow(ctx context.Context, slug string, h store.HeldService) (up, found, ok bool) {
	host, err := s.Store.GetHost(ctx, h.HostID)
	if err != nil || host.RevokedAt != nil {
		return false, false, false
	}
	timeout := catalog.ShortTimeoutSec()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	res, err := s.Hub.Image(ctx, host, imageKind("status"), map[string]any{"project": slug, "entry": h.Name}, timeout)
	got := takeStatus(false, res, err, nil)
	switch {
	case got.code == "not_found":
		return false, false, true
	case got.request || got.outcome != "succeeded":
		return false, false, false
	}
	return containerUp(got.status.State), true, true
}

// volumeUsers is the project's running containers on host that have volume, or
// why that can't be told. It reads what was deployed and never the entry as it
// stands now, and it asks the host what runs. self is the copy that asks, whose
// own hold does not count, or the zero id.
func (s *Server) volumeUsers(ctx context.Context, self, projectID uuid.UUID, slug string, host store.Host, volume string) ([]store.HeldService, *volumeBlock, error) {
	entries, err := s.Store.ListCatalogEntries(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}
	services, err := s.Store.ListServices(ctx, host.ID, nil, s.now())
	if err != nil {
		return nil, nil, err
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name] = true
	}
	present := map[string]bool{}
	for _, svc := range services {
		if svc.GoneAt != nil || svc.ContainerName == nil || strings.TrimSuffix(*svc.ContainerName, "-prev") != slug+"-"+svc.Name {
			continue // only a labelled container's row is named after its entry
		}
		present[svc.Name] = true
		if !names[svc.Name] && !ownRunName(svc.Name) {
			return nil, &volumeBlock{reasonCopyLeftover, svc.Name}, nil
		}
	}
	users := []store.HeldService{}
	for _, entry := range entries {
		if entry.Kind != "image" {
			continue
		}
		use, rollsBack, any, err := s.entryUse(ctx, entry, host.ID, volume)
		if err != nil {
			return nil, nil, err
		}
		if use.busy {
			return nil, &volumeBlock{reasonCopyBusy, entry.Name}, nil
		}
		if !any && !present[entry.Name] || use.current == useNo && use.previous == useNo {
			continue
		}
		// What a database run or another copy holds, it may start by itself.
		if held, err := s.heldElsewhere(ctx, self, entry.ID, host.ID); err != nil || held {
			return nil, &volumeBlock{reasonCopyHeld, entry.Name}, err
		}
		h := store.HeldService{EntryID: entry.ID, Name: entry.Name, HostID: host.ID, HostName: host.Name}
		up, _, ok := s.containerNow(ctx, slug, h)
		switch {
		case !ok:
			return nil, &volumeBlock{reasonCopyQuiet, entry.Name}, nil
		case !up:
			// It stays down: only a person's deploy, run or rollback starts it,
			// and the hold refuses those.
		case use.current == useYes:
			users = append(users, h)
		case use.current == useMaybe:
			return nil, &volumeBlock{reasonCopyUnknown, entry.Name}, nil
		case rollsBack:
			return nil, &volumeBlock{reasonCopyPrevious, entry.Name}, nil
		}
	}
	return users, nil, nil
}

// entryUse is what an entry's containers on a host have to do with volume, and
// whether the host may roll the entry back by itself. any is false when it was
// never deployed there.
func (s *Server) entryUse(ctx context.Context, entry store.CatalogEntry, hostID uuid.UUID, volume string) (use deployedUse, rollsBack, any bool, err error) {
	img, err := catalog.ParseStored(entry.ImageRaw)
	if err != nil {
		return use, false, false, err
	}
	rows, err := s.Store.ListDeployedVolumes(ctx, entry.ID, hostID, deployedRows)
	if err != nil {
		return use, false, false, err
	}
	use = useOf(rows, len(rows) == deployedRows, entry.SpecHash, volumeNames(img), volume)
	return use, use.hash != entry.SpecHash || img.HealthPolicy.Effective().OnUnhealthy == "rollback", len(rows) > 0, nil
}

const (
	msgCopyHeld     = "%s can't be started: the files of its volume %s are being copied to another host"
	msgCopyHeldNew  = "%s can't be started: files are being copied into its volume %s"
	msgCopyHeldLeft = "%s can't be started: its volume %s still has to be emptied after a copy that did not finish; that happens when the host is online"
)

// copyHolds is why nothing may start entry on hostID now, or "": a container of
// it, as it is there or as its spec has it now, may have a volume that a copy
// holds.
func (s *Server) copyHolds(ctx context.Context, entry store.CatalogEntry, hostID uuid.UUID) (string, error) {
	if entry.Kind != "image" {
		return "", nil
	}
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range copies {
		for _, volume := range []string{c.Volume, c.ToVolume} {
			if c.ProjectID != entry.ProjectID || !c.Holds(hostID, volume) {
				continue
			}
			img, err := catalog.ParseStored(entry.ImageRaw)
			if err != nil {
				return "", err
			}
			use, _, any, err := s.entryUse(ctx, entry, hostID, volume)
			if err != nil {
				return "", err
			}
			// Never deployed there, it has no container but the one to come.
			there := any && (use.current != useNo || use.previous != useNo)
			if !there && !slices.Contains(volumeNames(img), volume) {
				continue
			}
			msg := msgCopyHeldNew
			switch {
			case hostID == c.Old.HostID:
				msg = msgCopyHeld
			case !c.Active():
				msg = msgCopyHeldLeft
			}
			return fmt.Sprintf(msg, entry.Name, volume), nil
		}
	}
	return "", nil
}

// ownProject reports whether a project deploys Deploybot itself.
func (s *Server) ownProject(ctx context.Context, projectID uuid.UUID) (bool, error) {
	entries, err := s.Store.ListCatalogEntries(ctx, projectID)
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Kind != "image" {
			continue
		}
		img, err := catalog.ParseStored(e.ImageRaw)
		if err != nil {
			return false, err
		}
		if ref, err := catalog.ParseImageRef(img.Image); err == nil && ref.Path == serverImage {
			return true, nil
		}
	}
	return false, nil
}

// heldElsewhere reports whether a run of a database, or another copy than self,
// holds an entry: it stops the entry's container, or starts it again when it
// ends, also much later when a host is back.
func (s *Server) heldElsewhere(ctx context.Context, self, entryID, hostID uuid.UUID) (bool, error) {
	if _, err := s.Store.EntryHeld(ctx, entryID); !errors.Is(err, store.ErrNotFound) {
		return err == nil, err
	}
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range copies {
		if c.ID != self && (c.Active() || c.Restarts()) && slices.ContainsFunc(c.Held, func(h store.HeldService) bool {
			return h.EntryID == entryID && h.HostID == hostID
		}) {
			return true, nil
		}
	}
	return false, nil
}
