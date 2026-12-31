package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/edgeconfig"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/secret"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/volumecopy"
)

// The work of a copy of a volume (api-v1 v1.141). Every step is stored before
// it is taken, so another process, or this one after a restart, goes on from
// the row. The containers' reports move a copy from step to step
// (volume_copy_job.go); what needs a host or a clock is done here.

const (
	// copyRunKind stands for a copy where the code of backups asks for a kind
	// of run. No row has it.
	copyRunKind = "copy"
	// copyStopSpare is how much longer a container may live than the program's
	// own limit, so that the program ends itself first.
	copyStopSpare = time.Minute

	// A container that has not called for this long is lost. The first call
	// comes after the host got the image, and the program itself gives up after
	// five minutes without an answer.
	copyFirstWord = 10 * time.Minute
	copySilence   = 6 * time.Minute
	// copyRouteTime is how long the web proxy may take for the temporary route.
	copyRouteTime = 5 * time.Minute
	// copyEndTime is how long a container has to end after its copy ended,
	// before it is removed all the same.
	copyEndTime = 2 * time.Minute
	copyPause   = 5 * time.Second
	// The time between two tries to clean the new volume grows with the wait.
	copyCleanLeast = 5 * time.Minute
	copyCleanMost  = time.Hour

	// The listening container's port on the host's loopback address: under the
	// range that Linux hands out by itself.
	copyPortFirst = 30000
	copyPortCount = 2768
)

// reasonCopyRoute: the web proxy never confirmed the temporary route.
const reasonCopyRoute = "route_not_served"

func copySlot(id uuid.UUID, part string) runSlot { return runSlot{id, copyRunKind + part} }

// copyEntry is the name of both containers of a copy.
func copyEntry(id uuid.UUID) string {
	return store.VolumeCopyEntryPrefix + strings.ReplaceAll(id.String(), "-", "")[:12]
}

// copyLoad counts the containers of copies in load. A copy shares a host with
// no backup, test or restore, and with no other copy.
func (s *Server) copyLoad(ctx context.Context, load map[uuid.UUID]hostLoad) error {
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil {
		return err
	}
	for _, c := range copies {
		for _, side := range []store.VolumeCopySide{c.Old, c.New} {
			if c.State == store.RunRunning || side.Run == store.VolumeRunSent {
				load[side.HostID] = load[side.HostID].with(store.DatabaseRun{Kind: copyRunKind})
			}
		}
	}
	return nil
}

// sweepVolumeCopies starts the copies that can start and goes on with the
// others. It never waits for a host.
func (s *Server) sweepVolumeCopies(ctx context.Context) error {
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil || len(copies) == 0 {
		return err
	}
	for _, c := range copies {
		slot := copySlot(c.ID, "")
		if !s.databaseRuns.take(slot) {
			continue
		}
		if c.State == store.RunQueued {
			// One copy's trouble does not hold up the others.
			if err := s.startCopy(ctx, c); err != nil {
				s.logger().Error("volume copy start failed", "copy", c.ID.String(), "sqlstate", dbErrCode(err))
				s.databaseRuns.release(slot)
				continue
			}
		}
		s.inSlot(slot, func() bool {
			s.advanceCopy(context.WithoutCancel(ctx), c.ID)
			return false // changeCopy wakes the sweep when there is more to do
		})
	}
	return nil
}

// startCopy marks a waiting copy as running, which takes the hold on its
// volumes, or ends it when it can't start any more. Nothing is asked of a host.
func (s *Server) startCopy(ctx context.Context, c store.VolumeCopy) error {
	wait, reason, err := s.copyWaits(ctx, c)
	if err != nil {
		return err
	}
	now := s.now()
	if wait != "" && now.Sub(c.CreatedAt) > runWaitLimit {
		wait, reason = "", reasonRunWaited
	}
	if wait != "" && wait == c.Wait {
		return nil
	}
	_, err = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		switch {
		case c.State != store.RunQueued:
			return store.ErrNotFound
		case reason != "":
			endCopy(c, reason, now)
		case wait != "":
			c.Wait = wait
		default:
			deadline := now.Add(copyFirstWord) // until launchCopy knows better
			c.State, c.Step, c.Wait, c.StartedAt, c.DeadlineAt = store.RunRunning, store.VolumeCopyCheck, "", &now, &deadline
		}
		return nil
	})
	return err
}

// copyWaits is what a waiting copy waits for, or why it can never start.
func (s *Server) copyWaits(ctx context.Context, c store.VolumeCopy) (wait, reason string, err error) {
	if reason, err = s.copyStopped(ctx, c); err != nil || reason != "" {
		return "", reason, err
	}
	// Only a waiting copy: one that has begun goes on to its end.
	if project, err := s.Store.GetProject(ctx, c.ProjectID); err != nil || !project.BuiltIn.FileCopy.On() {
		return "", reasonRunTurnedOff, err
	}
	load := map[uuid.UUID]hostLoad{}
	if err := s.copyLoad(ctx, load); err != nil {
		return "", "", err
	}
	runs, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		return "", "", err
	}
	for _, run := range runs {
		if run.State == store.RunRunning {
			load[run.HostID] = load[run.HostID].with(run)
		}
	}
	memory, _ := volumecopy.Memory(limits.Count(s.limitValues(), limits.CopyItems))
	for _, id := range []uuid.UUID{c.Old.HostID, c.New.HostID} {
		host, err := s.Store.GetHost(ctx, id)
		if err != nil {
			return "", "", err
		}
		if s.hostStatus(host) != "online" {
			return waitHostOffline, "", nil
		}
		if load[id].runs > 0 {
			return waitHostBusy, "", nil
		}
		if _, enough, err := s.hostRoom(ctx, id, store.DatabaseRun{Kind: copyRunKind}, memory); err != nil || !enough {
			return waitMemory, "", err
		}
	}
	return "", "", nil
}

// copyStopped is why an approved copy may not run any more, or "": the project,
// the person's role, the hosts' access or their policy changed.
func (s *Server) copyStopped(ctx context.Context, c store.VolumeCopy) (string, error) {
	if c.Gone {
		return reasonMoveGone, nil
	}
	if c.RequestedBy == nil {
		return reasonCopyRole, nil
	}
	var denied *authz.Denied
	switch err := authz.Authorize(authz.WithLookup(ctx, s.lookup), *c.RequestedBy, c.ProjectID, authz.CapMembers); {
	case errors.As(err, &denied):
		return reasonCopyRole, nil
	case err != nil:
		return "", err
	}
	for _, id := range []uuid.UUID{c.Old.HostID, c.New.HostID} {
		host, err := s.Store.GetHost(ctx, id)
		if err != nil {
			return "", err
		}
		if blocks, _, err := s.imageBlocks(ctx, c.ProjectID, c.ProjectSlug, host, copyImage); err != nil || len(blocks) > 0 {
			return strings.Join(blocks[:min(1, len(blocks))], ""), err
		}
	}
	return "", nil
}

// advanceCopy does what is due for one copy. The caller holds its slot.
func (s *Server) advanceCopy(ctx context.Context, id uuid.UUID) {
	c, err := s.Store.GetVolumeCopy(ctx, id)
	if err != nil {
		return
	}
	switch {
	case c.State == store.RunQueued:
		return
	case c.State != store.RunRunning:
		s.tidyCopy(ctx, c)
		return
	case c.Old.Run == store.VolumeRunNone && c.New.Run == store.VolumeRunNone:
		err = s.launchCopy(ctx, c)
	default:
		if reason, stuck := s.copyStuck(ctx, c); stuck {
			s.failCopy(ctx, c.ID, reason)
			return
		}
		if c.Step == store.VolumeCopyStop {
			err = s.stopForCopy(ctx, c)
		}
	}
	if err != nil {
		// The row stays as it is, and the next sweep tries again until the
		// deadline.
		s.logger().Error("volume copy step failed", "copy", c.ID.String(), "sqlstate", dbErrCode(err))
	}
}

func (s *Server) failCopy(ctx context.Context, id uuid.UUID, reason string) {
	_, _ = s.changeCopy(ctx, id, func(c *store.VolumeCopy) error {
		if !c.Active() {
			return store.ErrNotFound // it ended meanwhile, and that stands
		}
		endCopy(c, reason, s.now())
		return nil
	})
}

// copyStuck is why a running copy can't come to an end by itself.
func (s *Server) copyStuck(ctx context.Context, c store.VolumeCopy) (string, bool) {
	now := s.now()
	switch {
	case c.Gone:
		return reasonMoveGone, true
	case !c.DeadlineAt.After(now):
		return string(volumecopy.ReasonTimeout), true
	}
	for _, side := range []store.VolumeCopySide{c.Old, c.New} {
		if sideLost(side, now) {
			return reasonRunNoResult, true
		}
	}
	if c.Certificate == "" || c.Side(otherSide(c.Listens)).State != volumecopy.StateStarted || now.Sub(*c.Old.SentAt) < copyRouteTime {
		return "", false
	}
	served, err := s.edgeSettled(ctx, c.Side(c.Listens).HostID)
	return reasonCopyRoute, err == nil && !served
}

// sideLost reports whether a container that may run has been silent too long.
func sideLost(side store.VolumeCopySide, now time.Time) bool {
	if side.Run != store.VolumeRunSent {
		return false
	}
	if side.SeenAt == nil || side.SeenAt.Before(*side.SentAt) {
		return now.Sub(*side.SentAt) > copyFirstWord
	}
	return now.Sub(*side.SeenAt) > copySilence
}

// copyFit checks, under the hold, that the copy is still the approved one: no
// app on the new host uses the new volume, and none but the approved ones use
// the old volume. A reason ends the copy.
func (s *Server) copyFit(ctx context.Context, c store.VolumeCopy) (string, error) {
	newHost, err := s.Store.GetHost(ctx, c.New.HostID)
	if err != nil {
		return "", err
	}
	users, block, err := s.volumeUsers(ctx, c.ID, c.ProjectID, c.ProjectSlug, newHost, c.ToVolume)
	switch {
	case err != nil:
		return "", err
	case block != nil:
		return block.code, nil
	case len(users) > 0:
		return reasonCopyInUse, nil
	case c.Mode != store.VolumeCopyFinal:
		return "", nil
	}
	oldHost, err := s.Store.GetHost(ctx, c.Old.HostID)
	if err != nil {
		return "", err
	}
	users, block, err = s.volumeUsers(ctx, c.ID, c.ProjectID, c.ProjectSlug, oldHost, c.Volume)
	if err != nil {
		return "", err
	}
	if block != nil {
		return block.code, nil
	}
	for _, u := range users {
		if !slices.ContainsFunc(c.Held, func(h store.HeldService) bool { return h.EntryID == u.EntryID }) {
			return reasonCopyServices, nil
		}
	}
	return "", nil
}

// copyWay is the side whose host can take the connection, and the hostname of
// the project that leads there: the old host if it can, else the new one.
func (s *Server) copyWay(ctx context.Context, projectID, oldHost, newHost uuid.UUID) (side, hostname string, err error) {
	for _, way := range []struct {
		side string
		host uuid.UUID
	}{{volumecopy.SideOld, oldHost}, {volumecopy.SideNew, newHost}} {
		host, err := s.Store.GetHost(ctx, way.host)
		if err != nil {
			return "", "", err
		}
		edge, err := s.Store.GetHostEdge(ctx, way.host)
		if err != nil {
			return "", "", err
		}
		if !edge.Enabled || edge.Status != store.EdgeApplied {
			continue
		}
		routes, err := s.hostRoutes(ctx, host)
		if err != nil {
			return "", "", err
		}
		names := []string{}
		for _, r := range routes {
			if r.ProjectID == projectID {
				names = append(names, r.Hostname)
			}
		}
		if len(names) > 0 {
			return way.side, slices.Min(names), nil
		}
	}
	return "", "", nil
}

// copyPort is a free port of the host for the listening container. A port of a
// copy stays taken until its container and its route are confirmed gone.
func (s *Server) copyPort(ctx context.Context, hostID uuid.UUID) (int, error) {
	services, err := s.Store.ListServices(ctx, hostID, nil, s.now())
	if err != nil {
		return 0, err
	}
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil {
		return 0, err
	}
	taken := map[int]bool{}
	for _, svc := range services {
		for _, port := range svc.Ports {
			taken[port] = true
		}
	}
	for _, c := range copies {
		taken[c.Port] = true
	}
	first, err := rand.Int(rand.Reader, big.NewInt(copyPortCount))
	if err != nil {
		return 0, err
	}
	for i := range copyPortCount {
		if port := copyPortFirst + (int(first.Int64())+i)%copyPortCount; !taken[port] {
			return port, nil
		}
	}
	return 0, errors.New("no free port")
}

// copyTask is what a container of a copy is started with.
type copyTask struct {
	side  string
	host  store.Host
	id    uuid.UUID
	frame backupTaskFrame
}

// launchCopy checks once more, now that the volumes are held, and starts both
// containers.
func (s *Server) launchCopy(ctx context.Context, c store.VolumeCopy) error {
	reason, err := s.copyStopped(ctx, c)
	if err == nil && reason == "" {
		reason, err = s.copyFit(ctx, c)
	}
	if err != nil {
		return err
	}
	if reason != "" {
		s.failCopy(ctx, c.ID, reason)
		return nil
	}
	if c.Listens, c.Hostname, err = s.copyWay(ctx, c.ProjectID, c.Old.HostID, c.New.HostID); err != nil {
		return err
	}
	if c.Listens == "" {
		s.failCopy(ctx, c.ID, reasonCopyNoWay)
		return nil
	}
	if c.Port, err = s.copyPort(ctx, c.Side(c.Listens).HostID); err != nil {
		return err
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	c.Path = volumecopy.PathPrefix + "/" + hex.EncodeToString(random)
	c.LimitSec = int(limits.Length(s.limitValues(), limits.CopyMinutes) / time.Second)
	c.Route = store.VolumeRouteOn
	var tasks []copyTask
	for _, name := range []string{volumecopy.SideOld, volumecopy.SideNew} {
		task, err := s.copySideTask(ctx, &c, name)
		if err != nil {
			return err
		}
		tasks = append(tasks, task)
	}
	deadline := s.now().Add(time.Duration(tasks[0].frame.timeoutSec+resultMarginSec+staleGraceSec)*time.Second + heldStopTime)
	c.DeadlineAt = &deadline
	stored, err := s.changeCopy(ctx, c.ID, func(now *store.VolumeCopy) error {
		if now.State != store.RunRunning || now.Old.Run != store.VolumeRunNone {
			return store.ErrNotFound
		}
		*now = c
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, task := range tasks {
		s.sendCopy(ctx, stored.ID, task)
	}
	return nil
}

// copySideTask builds the task of the container of one side and writes the
// container into that side of c.
func (s *Server) copySideTask(ctx context.Context, c *store.VolumeCopy, name string) (copyTask, error) {
	side := c.Side(name)
	host, err := s.Store.GetHost(ctx, side.HostID)
	if err != nil {
		return copyTask{}, err
	}
	token, hash, err := secret.NewToken()
	if err != nil {
		return copyTask{}, err
	}
	link, err := s.taskLink(copyJobURL)
	if err != nil {
		return copyTask{}, err
	}
	values := s.limitValues()
	items := limits.Count(values, limits.CopyItems)
	memory, goLimit := volumecopy.Memory(items)
	volume := c.ToVolume
	if name == volumecopy.SideOld {
		volume = c.Volume
	}
	raw := map[string]any{
		"kind": "job", "image": copyImage, "memory_mb": memory,
		"timeout_sec": c.LimitSec + int(copyStopSpare/time.Second),
		"logging":     map[string]any{"max_size_mb": 1, "max_files": 1},
		"volumes":     []any{map[string]any{"name": volume, "target": volumecopy.VolumeDir, "read_only": name == volumecopy.SideOld}},
	}
	env := map[string]string{
		volumecopy.EnvSide: name, volumecopy.EnvID: c.ID.String(), volumecopy.EnvAPILink: link, volumecopy.EnvAPIToken: token,
		volumecopy.EnvTimeoutSec:   strconv.Itoa(c.LimitSec),
		volumecopy.EnvHeartbeatSec: strconv.Itoa(int(limits.Length(values, limits.CopyHeartbeat) / time.Second)),
		volumecopy.EnvMaxItems:     strconv.Itoa(items),
		volumecopy.EnvReservePct:   strconv.Itoa(limits.Count(values, limits.CopyReserve)),
		"GOMEMLIMIT":               strconv.FormatInt(goLimit, 10),
	}
	hidden := map[string]bool{volumecopy.EnvAPIToken: true}
	if name == c.Listens && !side.Cleanup {
		raw["ports"] = []any{map[string]any{"host": c.Port, "container": volumecopy.ListenPort}}
		env[volumecopy.EnvPath], hidden[volumecopy.EnvPath] = c.Path, true
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return copyTask{}, err
	}
	img, err := catalog.BuildImage(copyEntry(c.ID), body, nil, nil)
	if err != nil {
		return copyTask{}, err
	}
	frame, err := s.taskFrame(ctx, c.ProjectSlug, copyEntry(c.ID), host, img, env, hidden)
	if err != nil {
		return copyTask{}, err
	}
	now, taskID := s.now(), uuid.New()
	side.TokenHash, side.TaskID, side.Run, side.SentAt, side.SeenAt = hash, &taskID, store.VolumeRunSent, &now, nil
	return copyTask{side: name, host: host, id: taskID, frame: frame}, nil
}

// taskLink is the address of an API route for a container.
func (s *Server) taskLink(path string) (string, error) {
	link, err := url.Parse(s.AgentWSURL)
	if err != nil || link.Host == "" {
		return "", errors.New("the agent address is not set")
	}
	return (&url.URL{Scheme: strings.Replace(link.Scheme, "ws", "http", 1), Host: link.Host, Path: path}).String(), nil
}

// sendCopy starts a container in the background and waits for its end there.
// When that wait is lost, the reports, a late result or the silence say more.
func (s *Server) sendCopy(ctx context.Context, id uuid.UUID, task copyTask) {
	slot := copySlot(id, task.side)
	if !s.databaseRuns.take(slot) {
		return // an earlier container's end is being stored; this one never started, and its silence ends the copy
	}
	s.inSlot(slot, func() bool {
		s.performCopy(ctx, id, task)
		return false
	})
}

func (s *Server) performCopy(ctx context.Context, id uuid.UUID, task copyTask) {
	wait, cancel := context.WithTimeout(ctx, time.Duration(task.frame.timeoutSec+resultMarginSec)*time.Second)
	defer cancel()
	res, err := s.Hub.ImageWithID(wait, task.host, imageKind("deploy"), task.frame.spec, task.frame.timeoutSec, task.id)
	var call *agentws.CallError
	if errors.As(err, &call) && !call.FromResult {
		reason := refusedRunReason(call.Cause)
		switch {
		case call.MaybeSent, call.Code == "timeout":
			return
		case call.Agent == "busy":
			reason = reasonRunHostBusy
		case call.Code == "unavailable":
			reason = reasonRunHostOffline
		}
		// The host never got the task, so there is no container.
		s.copyContainerEnded(ctx, id, task.side, task.id, store.VolumeRunGone, volumecopy.Report{}, reason)
		return
	}
	s.copyContainerResult(ctx, id, task.side, task.host.ID, task.id, takeDeploy(res, err, task.frame.forms))
}

// copyContainerResult stores the end of a container from what the host said.
// Without the program's own last line the run failed.
func (s *Server) copyContainerResult(ctx context.Context, id uuid.UUID, side string, hostID, taskID uuid.UUID, got imageCall) {
	rep, ok := volumecopy.ParseResult(got.lines)
	reason := ""
	switch {
	case ok:
	case got.outcome == "timeout":
		reason = string(volumecopy.ReasonTimeout)
	case got.exit == nil:
		reason = reasonRunNotStarted
	case *got.exit == 137:
		reason = reasonRunMemory
	default:
		reason = reasonRunCrashed
	}
	if s.copyContainerEnded(ctx, id, side, taskID, store.VolumeRunEnded, rep, reason) {
		s.Hub.AckResult(hostID, taskID)
	}
}

// copyContainerEnded stores that the container of taskID ended: with its last
// report, or for reason. It reports whether that is settled.
func (s *Server) copyContainerEnded(ctx context.Context, id uuid.UUID, name string, taskID uuid.UUID, run string, rep volumecopy.Report, reason string) bool {
	err := s.settle(func(ctx context.Context) error {
		_, err := s.changeCopy(ctx, id, func(c *store.VolumeCopy) error {
			side := c.Side(name)
			if side.TaskID == nil || *side.TaskID != taskID || side.Run != store.VolumeRunSent {
				return store.ErrNotFound
			}
			side.Run = run
			switch {
			case reason == "":
				takeReport(c, name, rep, s.now())
			case c.Active():
				endCopy(c, reason, s.now())
			}
			return nil
		})
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	})
	s.wakeDatabases()
	return err == nil
}

// lateCopy stores the end of a container from a result that no waiter took,
// after an API restart for example. found is false when the task is not a
// copy's.
func (s *Server) lateCopy(ctx context.Context, hostID, taskID uuid.UUID, res agentws.LiveResult, callErr error) (found bool, err error) {
	c, err := s.Store.VolumeCopyByTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	for _, name := range []string{volumecopy.SideOld, volumecopy.SideNew} {
		side := c.Side(name)
		if side.TaskID == nil || *side.TaskID != taskID || side.HostID != hostID || side.Run != store.VolumeRunSent {
			continue
		}
		if slot := copySlot(c.ID, name); s.databaseRuns.take(slot) {
			s.inSlot(slot, func() bool {
				s.copyContainerResult(context.WithoutCancel(ctx), c.ID, name, hostID, taskID, takeDeploy(res, callErr, nil))
				return false
			})
		}
		return true, agentws.ErrAckLater
	}
	return true, nil
}

// stopForCopy is the step between the checks and the first written byte: it
// checks the containers again, stops those that a final copy holds and lets the
// two sides begin. Which ones it stops is stored first, so that they are
// started again whatever happens.
func (s *Server) stopForCopy(ctx context.Context, c store.VolumeCopy) error {
	reason, err := s.copyFit(ctx, c)
	if err != nil {
		return err
	}
	if reason == "" && len(c.Held) > 0 {
		reason, err = s.stopCopyHeld(ctx, c)
		if err != nil {
			return err
		}
	}
	if reason != "" {
		s.failCopy(ctx, c.ID, reason)
		return nil
	}
	_, err = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		if c.State != store.RunRunning || c.Step != store.VolumeCopyStop {
			return store.ErrNotFound
		}
		c.Step = store.VolumeCopyCopy
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

func (s *Server) stopCopyHeld(ctx context.Context, c store.VolumeCopy) (reason string, err error) {
	held := slices.Clone(c.Held)
	quiet := make([]bool, len(held))
	eachHeldAt(held, func(i int, h *store.HeldService) {
		if h.State == store.HeldStopped {
			return // an earlier try stored it
		}
		up, _, ok := s.containerNow(ctx, c.ProjectSlug, *h)
		quiet[i], h.State = !ok, store.HeldIdle
		if up {
			h.State = store.HeldStopped
		}
	})
	if slices.Contains(quiet, true) {
		return reasonCopyQuiet, nil // none was stopped
	}
	c, err = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		if c.State != store.RunRunning {
			return store.ErrNotFound
		}
		c.Held = held
		return nil
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", nil // it ended meanwhile, and nothing was stopped
	}
	if err != nil {
		return "", err
	}
	running := make([]bool, len(held))
	eachHeldAt(held, func(i int, h *store.HeldService) {
		if h.State == store.HeldStopped {
			state, ok := s.heldTask(ctx, c.ProjectSlug, *h, "stop")
			running[i] = !ok || containerUp(state)
		}
	})
	if slices.Contains(running, true) {
		return reasonRunServiceStop, nil
	}
	host, err := s.Store.GetHost(ctx, c.Old.HostID)
	if err != nil {
		return "", err
	}
	users, block, err := s.volumeUsers(ctx, c.ID, c.ProjectID, c.ProjectSlug, host, c.Volume)
	switch {
	case err != nil:
		return "", err
	case block != nil:
		return block.code, nil
	case len(users) > 0:
		return reasonRunServiceStop, nil
	}
	return "", nil
}

// tidyCopy does what is left after the outcome of a copy was stored, each part
// as soon as it can be done: start what was stopped, take the route out, then
// remove the containers, then clean the new volume. The volume stays held
// until that is confirmed.
func (s *Server) tidyCopy(ctx context.Context, c store.VolumeCopy) {
	if c.State == store.RunFailed && c.Restarts() {
		s.restartAfterCopy(ctx, c)
	}
	if c.Route == store.VolumeRouteOff {
		s.takeRouteOut(ctx, c)
	}
	for _, name := range []string{volumecopy.SideOld, volumecopy.SideNew} {
		s.removeCopyContainer(ctx, c.ID, name)
	}
	c, err := s.Store.GetVolumeCopy(ctx, c.ID)
	if err != nil || !c.Open {
		return
	}
	if c.Target == store.VolumeFilling && c.New.Run == store.VolumeRunGone {
		s.cleanNewVolume(ctx, c)
		return
	}
	gone := func(run string) bool { return run == store.VolumeRunNone || run == store.VolumeRunGone }
	if c.Restarts() || c.Route == store.VolumeRouteOff || !gone(c.Old.Run) || !gone(c.New.Run) || c.Target == store.VolumeFilling {
		if s.now().Sub(*c.FinishedAt) < copyEndTime {
			s.wakeLater(copyPause) // most of it takes seconds
		}
		return
	}
	_, _ = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		c.Open = false
		return nil
	})
}

// restartAfterCopy starts the services again that a failed copy stopped. An
// offline host is asked again when it is back.
func (s *Server) restartAfterCopy(ctx context.Context, c store.VolumeCopy) {
	held := slices.Clone(c.Held)
	giveUp := s.now().Sub(*c.FinishedAt) > heldStartFor
	eachHeld(held, func(h *store.HeldService) {
		if h.State != store.HeldStopped {
			return
		}
		host, err := s.Store.GetHost(ctx, h.HostID)
		switch {
		case err != nil:
		case host.RevokedAt != nil || c.Gone:
			h.State = store.HeldNotStarted
		default:
			if state, ok := s.heldTask(ctx, c.ProjectSlug, *h, "run"); ok && containerUp(state) {
				h.State = store.HeldStarted
			} else if giveUp && s.hostStatus(host) == "online" {
				h.State = store.HeldNotStarted
			}
		}
	})
	_, _ = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		c.Held = held
		return nil
	})
}

// edgeSettled reports whether a host has confirmed the web proxy configuration
// that its rows ask for now. While one is on its way it has not: the stored one
// is older than what the host may get in a moment.
func (s *Server) edgeSettled(ctx context.Context, hostID uuid.UUID) (bool, error) {
	if s.edgeSyncing(hostID) {
		return false, nil
	}
	host, err := s.Store.GetHost(ctx, hostID)
	if err != nil {
		return false, err
	}
	edge, err := s.Store.GetHostEdge(ctx, hostID)
	if err != nil || !edge.Enabled || edge.Status != store.EdgeApplied {
		return false, err
	}
	cfg, err := s.buildHostConfig(ctx, host)
	return err == nil && edge.ConfigHash == cfg.hash, err
}

// takeRouteOut stores that the temporary route is gone once the host confirmed
// a configuration without it, or runs no web proxy any more.
func (s *Server) takeRouteOut(ctx context.Context, c store.VolumeCopy) {
	hostID := c.Side(c.Listens).HostID
	host, err := s.Store.GetHost(ctx, hostID)
	if err != nil {
		return
	}
	edge, err := s.Store.GetHostEdge(ctx, hostID)
	if err != nil {
		return
	}
	off := host.RevokedAt != nil || !edge.Enabled && edge.Status == store.EdgeOff
	if !off {
		if settled, err := s.edgeSettled(ctx, hostID); err != nil || !settled {
			s.kickEdge(hostID, false)
			return
		}
	}
	_, _ = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		c.Route = store.VolumeRouteGone
		return nil
	})
}

// copyRoutes is the temporary routes of the running copies on a host. Each is
// built from the copy's own row, so it stays when the copy stops the app that
// the hostname belongs to.
func (s *Server) copyRoutes(ctx context.Context, hostID uuid.UUID) ([]edgeconfig.Route, error) {
	copies, err := s.Store.ListOpenVolumeCopies(ctx)
	if err != nil {
		return nil, err
	}
	var out []edgeconfig.Route
	for _, c := range copies {
		if c.Route == store.VolumeRouteOn && c.Side(c.Listens).HostID == hostID {
			out = append(out, edgeconfig.Route{Hostname: c.Hostname, PathPrefix: c.Path, Upstream: c.Port})
		}
	}
	return out, nil
}

// removeCopyContainer removes the container of one side of a copy that ended:
// once it ended itself, or after it had time to. The listening one stays until
// its route is gone, so that nothing else can get the port that the route
// leads to.
func (s *Server) removeCopyContainer(ctx context.Context, id uuid.UUID, name string) {
	c, err := s.Store.GetVolumeCopy(ctx, id)
	if err != nil {
		return
	}
	side := c.Side(name)
	since := *c.FinishedAt
	if side.Cleanup {
		since = *side.SentAt
	}
	overdue := s.now().Sub(since) > copyEndTime
	if side.Cleanup {
		overdue = sideLost(*side, s.now()) || side.State.Rank() == volumecopy.StateDone.Rank() && s.now().Sub(*side.SeenAt) > copyEndTime
	}
	switch {
	case side.Run != store.VolumeRunSent && side.Run != store.VolumeRunEnded,
		side.Run == store.VolumeRunSent && !overdue,
		name == c.Listens && c.Route == store.VolumeRouteOff,
		!s.containerRemoved(ctx, side.HostID, c.ProjectSlug, copyEntry(c.ID)):
		return
	}
	_, _ = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
		side := c.Side(name)
		side.Run, side.TokenHash = store.VolumeRunGone, nil
		return nil
	})
}

// cleanNewVolume starts a container that only removes the marker, or what the
// copy wrote and the marker (lastWord). The container of before is confirmed
// gone, so nothing writes to the volume meanwhile.
func (s *Server) cleanNewVolume(ctx context.Context, c store.VolumeCopy) {
	host, err := s.Store.GetHost(ctx, c.New.HostID)
	if err != nil {
		return
	}
	if host.RevokedAt != nil || c.Gone {
		_, _ = s.changeCopy(ctx, c.ID, func(c *store.VolumeCopy) error {
			c.Target = store.VolumeLost
			return nil
		})
		return
	}
	now := s.now()
	pause := min(max(now.Sub(*c.FinishedAt)/10, copyCleanLeast), copyCleanMost)
	if s.hostStatus(host) != "online" || c.New.Cleanup && now.Sub(*c.New.SentAt) < pause {
		return
	}
	c.New.Cleanup, c.New.State = true, ""
	task, err := s.copySideTask(ctx, &c, volumecopy.SideNew)
	if err != nil {
		s.logger().Error("volume copy cleanup not built", "copy", c.ID.String())
		return
	}
	if _, err := s.changeCopy(ctx, c.ID, func(now *store.VolumeCopy) error {
		if now.New.Run != store.VolumeRunGone || now.Target != store.VolumeFilling {
			return store.ErrNotFound
		}
		now.New = c.New
		return nil
	}); err == nil {
		s.sendCopy(ctx, c.ID, task)
	}
}

// auditCopied records a copy's outcome for the person who approved it.
func (s *Server) auditCopied(ctx context.Context, c store.VolumeCopy) {
	result := "succeeded"
	detail := copyAuditDetail(c)
	detail["items"], detail["bytes"] = c.New.Counts.Items, c.New.Counts.Bytes
	if c.State == store.RunFailed {
		result, detail["reason"] = "failed", copyFailure(c)
	}
	s.Audit.Record(ctx, store.AuditRow{ActorUserID: c.RequestedBy, Via: c.Via, ProjectID: idPtr(c.ProjectID), HostID: idPtr(c.New.HostID),
		Action: audit.ActionVolumeCopied, Decision: audit.DecisionAllowed, Result: &result, Detail: detail})
}

func copyAuditDetail(c store.VolumeCopy) map[string]any {
	return map[string]any{"entry": c.Entry, "volume": c.Volume, "to_volume": c.ToVolume, "mode": c.Mode, "from_host": c.Old.HostName, "to_host": c.New.HostName}
}
