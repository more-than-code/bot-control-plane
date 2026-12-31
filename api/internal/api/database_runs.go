package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/hostpolicy"
	"github.com/more-than-code/bot-control-plane/api/internal/limits"
	"github.com/more-than-code/bot-control-plane/api/internal/objstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// The runs of databases (api-v1 v1.91, docs/spec-database-backup.md, "How a
// backup runs"); database_restores.go has what only tests and restores need, and
// database_moves.go puts the runs of a move together. A
// run is an ordinary image_deploy job task that the API builds; there is no
// catalog entry behind it. The sweep is stateless apart from databaseRuns:
// every state a restart must survive is in app.database_runs.

// backupImage is the deploybot-backup image every run uses, always by
// digest. .github/workflows/backup-image.yml builds it and prints the digest.
const backupImage = "ghcr.io/more-than-code/deploybot-backup@sha256:e642dfde60ee8f012d640328d1e692b0b27bfba6dd03157d6bba2822a8f6dc99"

const (
	backupSweepEvery  = time.Minute
	backupHousekeep   = time.Hour
	backupMemoryMB    = 96
	restoreMemoryMB   = 160 // also for a test
	backupMemoryLeft  = 50 << 20
	backupSmallHost   = 2_000_000_000 // bytes of memory
	backupMinLimit    = 5 * time.Minute
	backupMaxLimit    = backup.MaxTimeout
	backupKeepRuns    = 90 * 24 * time.Hour
	backupDeletesOnce = 100
	// runsRead is how many of a database's newest runs the sweep looks at.
	runsRead = 100
	// backupStopSpare is how much longer the container may live than the
	// program's own limit, so that the program ends itself first.
	backupStopSpare = 30 * time.Second
	// restoreStopSpare also covers the program's own wait for its commit.
	restoreStopSpare = 150 * time.Second
)

// Why a waiting run has not started.
const (
	waitStorage     = "storage"
	waitHostOffline = "host_offline"
	waitHostBusy    = "host_busy"
	waitMemory      = "memory"
	// waitCheck: a restore's outcome is not known, and the check failed.
	waitCheck = "check"
)

// Reasons of a failed run that the API finds itself. The program's own are
// backup.Reason*.
const (
	reasonRunAccess       = "no_deploy_access"
	reasonRunHostGone     = "host_gone"
	reasonRunHostSetup    = "host_setup"
	reasonRunProject      = "project_not_allowed"
	reasonRunHostNetwork  = "host_network"
	reasonRunNetwork      = "network_not_allowed"
	reasonRunImage        = "image_not_allowed"
	reasonRunSecret       = "secret_missing"
	reasonRunHostRefused  = "host_refused"
	reasonRunNotStarted   = "not_started"
	reasonRunMemory       = "out_of_memory"
	reasonRunCrashed      = "crashed"
	reasonRunNoResult     = "no_result"
	reasonRunFileMissing  = "file_missing"
	reasonRunStorage      = "storage_refused"
	reasonRunStorageQuiet = "storage_unreachable"
	reasonRunWaited       = "waited"
	reasonRunSourceGone   = "backup_gone"
	reasonRunHostBusy     = "host_busy"
	reasonRunHostOffline  = "host_offline"
	reasonRunServiceStop  = "service_not_stopped"
	reasonRunNotRestored  = "not_restored"
	reasonRunTurnedOff    = "turned_off"

	// Of a move, not of one of its runs.
	reasonMoveLateWrite = "late_write"
	reasonMoveGone      = "database_gone"
)

// runReasons is one sentence per reason, for the API, MCP and the bell. None
// quotes a value.
var runReasons = map[string]string{
	reasonRunAccess:       "the project no longer has deploy access to the host",
	reasonRunHostGone:     "the host was removed",
	reasonRunHostSetup:    "the host's agent does not run containers",
	reasonRunProject:      "the host does not allow this project; an org admin allows it on the host's Policy tab",
	reasonRunHostNetwork:  "the host does not allow host networking for this project",
	reasonRunNetwork:      "a shared network is not open to this project on the host",
	reasonRunImage:        "the host does not allow the image ghcr.io/more-than-code/deploybot-backup; an org admin allows it on the host's Policy tab",
	reasonRunSecret:       "the secret with the database URL is missing, empty or cannot be read",
	reasonRunHostRefused:  "the host refused to run it",
	reasonRunNotStarted:   "the host could not get or start the backup image",
	reasonRunMemory:       "it ran out of memory",
	reasonRunCrashed:      "it ended without a result",
	reasonRunNoResult:     "no result came back from the host",
	reasonRunFileMissing:  "the uploaded file is not in the storage, or its size is different",
	reasonRunStorage:      "the storage refused Deploybot's key",
	reasonRunStorageQuiet: "the storage did not answer, so the file could not be checked",
	reasonRunWaited:       "it could not start within half an hour",
	reasonRunSourceGone:   "the backup is no longer stored",
	reasonRunHostBusy:     "the host was busy with other work",
	reasonRunHostOffline:  "the host was offline",
	reasonRunServiceStop:  "a service could not be stopped",
	reasonRunNotRestored:  "the connection was lost before the end, and nothing was replaced",
	reasonRunTurnedOff:    "database jobs were turned off for this project",
	reasonMoveLateWrite:   "somebody wrote to the old database after the last copy began, so the copy may lack it",
	reasonMoveGone:        "one of the two databases was removed",

	string(backup.ReasonConfig):          "it was started with wrong settings; this is a Deploybot error",
	string(backup.ReasonURL):             "the secret does not hold a postgres:// URL that can be used",
	string(backup.ReasonConnect):         "the database server cannot be reached from the host",
	string(backup.ReasonLogin):           "the database refused the user or password",
	string(backup.ReasonVersion):         "the server is not Postgres 17 or 18",
	string(backup.ReasonSchemaMissing):   "a schema in the settings does not exist",
	string(backup.ReasonHypertable):      "a schema holds a TimescaleDB hypertable, which is not supported",
	string(backup.ReasonPermission):      "the database user may not read every table in the schemas",
	string(backup.ReasonRowSecurity):     "row-level security hides rows from the database user",
	string(backup.ReasonLocked):          "a table stayed locked for a minute",
	string(backup.ReasonDatabase):        "the database reported an error",
	string(backup.ReasonDump):            "pg_dump failed",
	string(backup.ReasonCheck):           "the dump could not be read back",
	string(backup.ReasonTooBig):          "the encrypted file is larger than 5 GB",
	string(backup.ReasonDisk):            "the host's disk is full or cannot be written",
	string(backup.ReasonUpload):          "the storage could not be reached from the host",
	string(backup.ReasonUploadRefused):   "the storage refused the upload",
	string(backup.ReasonTimeout):         "it took longer than its limit",
	string(backup.ReasonStopped):         "it was stopped on the host",
	string(backup.ReasonDownload):        "the storage could not be reached from the host",
	string(backup.ReasonDownloadRefused): "the storage refused the download, or the file is gone",
	string(backup.ReasonChecksum):        "a stored file is not the one that was uploaded",
	string(backup.ReasonKey):             "the project's key does not open the backup",
	string(backup.ReasonServer):          "the temporary Postgres did not start",
	string(backup.ReasonExtension):       "an extension the backup needs cannot be created there",
	string(backup.ReasonLoad):            "the backup could not be loaded",
	string(backup.ReasonRows):            "the loaded tables do not match the backup's row counts",
	string(backup.ReasonDeploybot):       "this is Deploybot's own database, which is restored by hand",
	string(backup.ReasonOlder):           "the target's Postgres is older than the backup's",
	string(backup.ReasonInUse):           "other sessions are connected to the database",
	string(backup.ReasonOwner):           "the schemas hold objects that another database user owns",
	string(backup.ReasonRole):            "database users that the backup's grants name do not exist there",
	string(backup.ReasonDependents):      "something outside the schemas depends on them, or would be deleted with them although no backup holds it",
	string(backup.ReasonChanged):         "somebody changed the data or the schemas meanwhile",
	string(backup.ReasonNotEmpty):        "the new database already holds something in these schemas",
	string(backup.ReasonUncounted):       "the database does not count its writes (track_counts is off), so a late one would not be noticed",
	string(backup.ReasonPrepared):        "a prepared transaction is still open in the database",
	string(backup.ReasonAPI):             "Deploybot could not be reached from the host",
	string(backup.ReasonAPIRefused):      "Deploybot no longer waited for this run",
	string(backup.ReasonUnknown):         "the connection was lost at the last moment, so it is not known whether the data was replaced",
}

// runSlot names a database's container on its host. A database set up again
// under the name of a removed one has another id and the same slot.
type runSlot struct {
	project uuid.UUID
	name    string
}

func slotOf(db store.Database) runSlot { return runSlot{db.ProjectID, db.Name} }

// databaseRuns is this process's own state of the sweep.
type databaseRuns struct {
	mu sync.Mutex
	// busy is the slots whose run or container this process is waiting for:
	// nothing else starts, settles or cleans in them.
	busy       map[runSlot]bool
	wake       chan struct{}
	lastHourly time.Time
	background sync.WaitGroup
	// settle is what this process knows about restores in store.StepSettle.
	settle      map[uuid.UUID]settleState
	checkPauses []time.Duration // tests shorten them
}

func (d *databaseRuns) take(slot runSlot) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy[slot] {
		return false
	}
	if d.busy == nil {
		d.busy = map[runSlot]bool{}
	}
	d.busy[slot] = true
	return true
}

func (d *databaseRuns) release(slot runSlot) {
	d.mu.Lock()
	delete(d.busy, slot)
	d.mu.Unlock()
}

func (d *databaseRuns) waker() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.wake == nil {
		d.wake = make(chan struct{}, 1)
	}
	return d.wake
}

// wakeDatabases asks for a sweep now instead of at the next minute.
func (s *Server) wakeDatabases() {
	select {
	case s.databaseRuns.waker() <- struct{}{}:
	default:
	}
}

// inSlot runs fn in the background in a slot the caller took, then releases
// it. fn reports whether it got something done: only then may a sweep follow
// at once, so that a host that says busy is asked again at the next minute.
func (s *Server) inSlot(slot runSlot, fn func() bool) {
	s.databaseRuns.background.Go(func() {
		done := false
		defer func() {
			s.databaseRuns.release(slot)
			if done {
				s.wakeDatabases()
			}
		}()
		done = fn()
	})
}

// goingSlots is the slots of the running runs, also of those that an earlier
// process started.
func (s *Server) goingSlots(ctx context.Context, runs []store.DatabaseRun) (map[runSlot]bool, error) {
	going := map[runSlot]bool{}
	for _, run := range runs {
		if run.State != store.RunRunning {
			continue
		}
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return nil, err
		}
		going[slotOf(db)] = true
	}
	return going, nil
}

// RunDatabaseSweep sweeps every minute, and when woken, until ctx ends.
func (s *Server) RunDatabaseSweep(ctx context.Context) {
	tick := time.NewTicker(backupSweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.databaseRuns.waker():
		}
		s.SweepDatabases(ctx)
	}
}

// SweepDatabases is one sweep: queue what is due, settle runs whose result
// never came, go on with moves, see to SQL runs and copies of volumes, start
// what can start, remove leftover containers, and once an hour delete the copies of removed databases and old rows. It never waits
// for a host.
func (s *Server) SweepDatabases(ctx context.Context) {
	if s.Secrets == nil || s.Hub == nil {
		return
	}
	for _, step := range []func(context.Context) error{s.queueDue, s.queueTests, s.settleOverdue, s.advanceMoves, s.sweepSQL, s.sweepVolumeCopies, s.startQueued, s.sweepHeld, s.sweepRunContainers, s.databaseHousekeeping} {
		if err := step(ctx); err != nil {
			s.logger().Error("database sweep failed", "sqlstate", dbErrCode(err))
		}
	}
}

// queueDue queues one run per database whose time has come. Missed times are
// not made up, and a database with a run still going skips its turn.
func (s *Server) queueDue(ctx context.Context) error {
	dbs, err := s.Store.ListScheduledDatabases(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, db := range dbs {
		if db.NextRunAt == nil || db.NextRunAt.After(now) {
			continue
		}
		run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, Kind: store.RunBackup, Trigger: store.RunBySchedule, HostID: db.HostID, CreatedAt: now, Via: "schedule"}
		if err := s.Store.QueueRun(ctx, run); err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err := s.Store.SetNextRun(ctx, db.ID, db.Schedule.Next(now, db.ID.String())); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// startQueued starts the oldest waiting runs, as many as each host can take.
func (s *Server) startQueued(ctx context.Context) error {
	runs, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		return err
	}
	load := map[uuid.UUID]hostLoad{}
	for _, run := range runs {
		if run.State == store.RunRunning {
			load[run.HostID] = load[run.HostID].with(run)
		}
	}
	if err := s.copyLoad(ctx, load); err != nil {
		return err
	}
	going, err := s.goingSlots(ctx, runs)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.State != store.RunQueued {
			continue
		}
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return err
		}
		// The slot is taken before the run is marked running: a run marked so
		// is always sent.
		slot := slotOf(db)
		if !s.databaseRuns.take(slot) {
			continue
		}
		wait, reason := waitHostBusy, ""
		var work func() bool
		if !going[slot] {
			wait, reason, work, err = s.tryStart(ctx, db, run, load)
		}
		if work != nil {
			going[slot] = true
			s.inSlot(slot, work)
			continue
		}
		s.databaseRuns.release(slot)
		if reason != "" && run.Step == store.StepSettle {
			wait, reason = waitCheck, "" // it must be settled some day
		}
		switch {
		case err != nil:
			// One database's trouble does not hold up the others.
			s.logger().Error("backup start failed", "run", run.ID.String(), "sqlstate", dbErrCode(err))
			continue
		case reason != "":
			s.finishRun(ctx, db, run, store.RunFinish{Reason: reason})
		case wait != run.Wait:
			err = s.Store.SetRunWait(ctx, run.ID, wait)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// hostLoad is what runs on a host now.
type hostLoad struct {
	runs  int
	alone bool // any run but a backup, which shares the host with no other run
}

func (l hostLoad) with(run store.DatabaseRun) hostLoad {
	return hostLoad{runs: l.runs + 1, alone: l.alone || run.Kind != store.RunBackup}
}

// tryStart marks run as running, counts it in load and returns the work
// that sends it, or says why it waits, or why it can never start. The caller
// holds the database's slot.
func (s *Server) tryStart(ctx context.Context, db store.Database, run store.DatabaseRun, load map[uuid.UUID]hostLoad) (wait, reason string, work func() bool, err error) {
	move, err := s.moveOf(ctx, run)
	if err != nil {
		return "", "", nil, err
	}
	if off, err := s.runTurnedOff(ctx, db, run, move); err != nil {
		return "", "", nil, err
	} else if off {
		return "", reasonRunTurnedOff, nil, nil
	}
	switch {
	case run.Step == store.StepSettle:
		if wait, work, err := s.beforeSettle(ctx, db, run); err != nil || wait != "" || work != nil {
			return wait, "", work, err
		}
	case (run.Kind != store.RunBackup || move != nil) && s.now().Sub(run.CreatedAt) > runWaitLimit:
		return "", reasonRunWaited, nil, nil
	}
	if run.Kind == store.RunRestore || move != nil {
		// It must not replace the data under a query, nor find it connected.
		if going, err := s.sqlGoing(ctx, db.ID); err != nil || going {
			return waitHostBusy, "", nil, err
		}
	}
	from, reason, err := s.runSource(ctx, run)
	if err != nil || reason != "" {
		return "", reason, nil, err
	}
	storage, err := s.runStorage(ctx, db, run, from)
	if errors.Is(err, store.ErrNotFound) {
		return waitStorage, "", nil, nil
	}
	if err != nil {
		return "", "", nil, err
	}
	host, err := s.Store.GetHost(ctx, db.HostID)
	if errors.Is(err, store.ErrNotFound) {
		return "", reasonRunHostGone, nil, nil
	}
	if err != nil {
		return "", "", nil, err
	}
	blocks, err := s.runBlocks(ctx, db.ProjectID, db.ProjectSlug, host, db.DatabaseSettings)
	if err != nil {
		return "", "", nil, err
	}
	if len(blocks) > 0 {
		return "", blocks[0], nil, nil
	}
	if s.hostStatus(host) != "online" {
		return waitHostOffline, "", nil, nil
	}
	slots, enough, err := s.hostRoom(ctx, host.ID, run, runMemoryMB(run))
	if err != nil {
		return "", "", nil, err
	}
	if now := load[host.ID]; now.runs >= slots || now.alone {
		return waitHostBusy, "", nil, nil
	}
	if !enough {
		return waitMemory, "", nil, nil
	}
	in := runInput{db: db, host: host, run: run, storage: storage, from: from}
	if run.Kind != store.RunTest {
		if in.databaseURL, reason, err = s.databaseURL(ctx, db); err != nil || reason != "" {
			return "", reason, nil, err
		}
	}
	if in.marks, err = s.moveMarks(ctx, move, run); err != nil {
		return "", "", nil, err
	}
	if in.bucket, err = s.openStorage(ctx, storage); err != nil {
		return "", "", nil, err
	}
	if in.limit, err = s.runLimit(ctx, run); err != nil {
		return "", "", nil, err
	}
	now := s.now()
	in.key = strings.Join([]string{db.OrgID.String(), db.ProjectID.String(), db.Name, now.UTC().Format("20060102T150405Z") + "-" + run.ID.String()}, "/")
	started := now
	switch {
	case run.Kind == store.RunTest || run.Kind == store.RunCheck:
		in.key = "" // it stores nothing
	case run.Step == store.StepSettle:
		in.key, started = run.ObjectKey, *run.StartedAt
	}
	task, err := s.runTask(ctx, in, now)
	if err != nil {
		return "", "", nil, err
	}
	taskID := uuid.New()
	deadline := now.Add(time.Duration(task.timeoutSec+resultMarginSec+staleGraceSec) * time.Second)
	if len(run.Held) > 0 {
		deadline = deadline.Add(heldStopTime)
	}
	start := store.RunStart{StorageID: &storage.ID, ObjectKey: in.key, TaskID: &taskID, StartedAt: &started, LimitSec: int(in.limit / time.Second), DeadlineAt: &deadline}
	// The task id is stored before the frame goes out, so that a result that
	// outlives this process still finds its run.
	err = s.Store.StartRun(ctx, run.ID, host.ID, start)
	if errors.Is(err, store.ErrNotFound) {
		return "", "", nil, nil // the database was removed meanwhile
	}
	if err != nil {
		return "", "", nil, err
	}
	load[host.ID] = load[host.ID].with(run)
	run.HostID, run.RunStart, run.State = host.ID, start, store.RunRunning
	return "", "", func() bool { return s.performRun(context.WithoutCancel(ctx), db, host, run, task) }, nil
}

// runBlocks is every reason a backup of settings cannot run on host, the
// first to fix first. It is also what the Databases page shows.
func (s *Server) runBlocks(ctx context.Context, projectID uuid.UUID, slug string, host store.Host, settings store.DatabaseSettings) ([]string, error) {
	out, ready, err := s.imageBlocks(ctx, projectID, slug, host, backupImage)
	if err != nil || !ready {
		return out, err
	}
	img := catalog.Image{Networks: settings.Networks}
	if settings.Network == store.DatabaseNetworkHost {
		img.Network = catalog.NetworkHost
	}
	if !hostNetworkReady(host, img, "deploy") {
		out = append(out, reasonRunHostNetwork)
	}
	if networksReason(host, img, slug) != "" {
		out = append(out, reasonRunNetwork)
	}
	return out, nil
}

// imageBlocks is every reason host cannot run image for a project. ready is
// false when nothing else about the host matters before the first is fixed.
func (s *Server) imageBlocks(ctx context.Context, projectID uuid.UUID, slug string, host store.Host, image string) (out []string, ready bool, err error) {
	level, err := s.Store.HostProjectAccess(ctx, projectID, host.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, false, err
	}
	switch {
	case host.RevokedAt != nil:
		return []string{reasonRunHostGone}, false, nil
	case level != "deploy":
		return []string{reasonRunAccess}, false, nil
	case !containersReady(host):
		return []string{reasonRunHostSetup}, false, nil
	}
	programs := host.Programs
	if programs.Projects != nil && !slices.Contains(programs.Projects, slug) {
		out = append(out, reasonRunProject)
	}
	ref, err := catalog.ParseImageRef(image)
	if err != nil {
		return nil, false, err
	}
	// Only a console-managed host tells which images it allows.
	if programs.ConsolePolicy && !hostpolicy.Match(ref.Host, ref.Path, programs.ImagePatterns) {
		out = append(out, reasonRunImage)
	}
	return out, true, nil
}

// hostRoom is how many runs host may have at once with run as one of them,
// and whether it has the memoryMB for it. A host that reports no memory gets
// one run.
func (s *Server) hostRoom(ctx context.Context, hostID uuid.UUID, run store.DatabaseRun, memoryMB int) (slots int, enough bool, err error) {
	stats, err := s.Store.HostResourceStats(ctx, store.ResourceMem, []uuid.UUID{hostID}, s.now())
	if err != nil {
		return 0, false, err
	}
	if len(stats) == 0 {
		return 1, true, nil
	}
	slots = 1
	if stats[0].Long.AvgTotal >= backupSmallHost && run.Kind == store.RunBackup {
		slots = 2
	}
	return slots, stats[0].Last >= float64(memoryMB<<20+backupMemoryLeft), nil
}

// runLimit is the program's time limit: three times the last good run, or
// the most for a first run, for one a person asked for, and for a test or a
// restore. A settle or check run only looks.
func (s *Server) runLimit(ctx context.Context, run store.DatabaseRun) (time.Duration, error) {
	if run.Step == store.StepSettle || run.Kind == store.RunCheck {
		return backupMinLimit, nil
	}
	if run.Trigger != store.RunBySchedule || run.Kind != store.RunBackup {
		return backupMaxLimit, nil
	}
	runs, err := s.Store.ListRuns(ctx, run.DatabaseID, store.RunBackup, runsRead)
	if err != nil {
		return 0, err
	}
	for _, r := range runs {
		if r.State == store.RunSucceeded && r.StartedAt != nil {
			took := r.FinishedAt.Sub(*r.StartedAt)
			return min(max(3*took, backupMinLimit), backupMaxLimit).Round(time.Second), nil
		}
	}
	return backupMaxLimit, nil
}

// databaseURL opens the key that holds a database's URL, with its ${KEY}
// references inside the same set resolved. Trouble with another key of the
// set does not matter.
func (s *Server) databaseURL(ctx context.Context, db store.Database) (value, reason string, err error) {
	mats, err := s.Store.ListEnvMaterial(ctx, db.ProjectID, db.URLSet)
	if errors.Is(err, store.ErrNotFound) {
		return "", reasonRunSecret, nil
	}
	if err != nil {
		return "", "", err
	}
	env, secret := map[string]string{}, map[string]bool{}
	for _, m := range mats {
		if m.NeedsValue {
			continue
		}
		plain, err := s.openEnv(ctx, db.ProjectID, db.URLSet, m)
		if keysDown(err) != "" {
			return "", "", err
		}
		if err == nil {
			env[m.Key], secret[m.Key] = plain, m.IsSecret
		}
	}
	value, err = catalog.ResolveEnvRef(db.URLKey, env, secret)
	switch {
	case err != nil || value == "":
		return "", reasonRunSecret, nil
	case strings.ContainsAny(value, "\r\n\x00"):
		return "", string(backup.ReasonURL), nil
	}
	return value, "", nil
}

func (s *Server) openStorage(ctx context.Context, st store.BackupStorage) (objstore.Bucket, error) {
	secret, err := s.openText(ctx, seal.BackupStorageAAD(st.OrgID.String(), st.ID.String()), st.Nonce, st.Ciphertext, st.KeyVersion)
	if err != nil {
		return objstore.Bucket{}, err
	}
	return objstore.Bucket{Endpoint: st.Endpoint, Region: st.Region, Name: st.Bucket, KeyID: st.KeyID, Secret: secret}, nil
}

func (s *Server) objects() *objstore.Client {
	s.objectsOnce.Do(func() {
		if s.Objects == nil {
			s.Objects = objstore.New(s.objectOptions, s.now)
		}
	})
	return s.Objects
}

func dumpKey(base string) string     { return base + ".dump.age" }
func manifestKey(base string) string { return base + ".manifest.age" }

// backupTaskFrame is a built task and what must be hidden from its output.
type backupTaskFrame struct {
	spec       map[string]any
	timeoutSec int
	forms      []secretForm
}

func runMemoryMB(run store.DatabaseRun) int {
	if run.Kind == sqlRunKind {
		return sqlMemoryMB
	}
	if run.Kind == store.RunBackup || run.Kind == store.RunCheck || run.Step == store.StepSettle {
		return backupMemoryMB
	}
	return restoreMemoryMB
}

// runSpec is the image spec of a run that may take limit.
func runSpec(name string, settings store.DatabaseSettings, run store.DatabaseRun, limit time.Duration) (catalog.Image, error) {
	spare := backupStopSpare
	if run.Kind == store.RunRestore {
		spare = restoreStopSpare
	}
	raw := map[string]any{
		"kind": "job", "image": backupImage, "memory_mb": runMemoryMB(run),
		"timeout_sec": int((limit + spare) / time.Second),
		"logging":     map[string]any{"max_size_mb": 1, "max_files": 1},
	}
	if settings.Network == store.DatabaseNetworkHost {
		raw["network"] = catalog.NetworkHost
	}
	if len(settings.Networks) > 0 {
		raw["networks"] = settings.Networks
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return catalog.Image{}, err
	}
	return catalog.BuildImage(store.BackupEntryPrefix+name, body, nil, nil)
}

// runInput is what the task of a run is built from.
type runInput struct {
	db   store.Database
	host store.Host
	run  store.DatabaseRun
	// storage takes the run's own files, or holds them when they are settled.
	storage     store.BackupStorage
	bucket      objstore.Bucket
	key         string
	from        *runSource
	databaseURL string
	// marks is backup.EnvMarks of a move's run.
	marks string
	limit time.Duration
}

// runEnv is the environment of the program, and which of it is secret.
func (s *Server) runEnv(ctx context.Context, in runInput, now time.Time, life time.Duration) (env map[string]string, secret map[string]bool, err error) {
	env, secret = map[string]string{backup.EnvTimeoutSec: strconv.Itoa(int(in.limit / time.Second))}, map[string]bool{}
	hide := func(key, value string) { env[key], secret[key] = value, true }
	link := func(key, method string, bucket objstore.Bucket, object string) {
		hide(key, bucket.Link(method, object, now, life))
	}
	if in.databaseURL != "" {
		hide(backup.EnvDatabaseURL, in.databaseURL)
		if password := urlPassword(in.databaseURL); password != "" {
			hide(backup.EnvPassword, password)
		}
	}
	if in.run.Step == store.StepSettle {
		key, err := s.databaseKey(ctx, in.db)
		if err != nil {
			return nil, nil, err
		}
		env[backup.EnvMode] = backup.ModeSettle
		hide(backup.EnvIdentity, key)
		link(backup.EnvFromManifestLink, http.MethodGet, in.bucket, manifestKey(in.key))
		return env, secret, nil
	}
	if in.marks != "" {
		env[backup.EnvMarks] = in.marks
	}
	schemas, err := json.Marshal(in.db.Schemas)
	if err != nil {
		return nil, nil, err
	}
	if in.run.Kind == store.RunCheck {
		env[backup.EnvMode], env[backup.EnvSchemas] = backup.ModeCheck, string(schemas)
		return env, secret, nil
	}
	if in.from != nil {
		src := in.from
		files, err := json.Marshal(backup.Files{
			Dump:     backup.File{Bytes: src.run.Bytes, SHA256: src.run.SHA256},
			Manifest: backup.File{Bytes: src.run.ManifestBytes, SHA256: src.run.ManifestSHA256},
		})
		if err != nil {
			return nil, nil, err
		}
		env[backup.EnvFromFiles] = string(files)
		hide(backup.EnvIdentity, src.identity)
		link(backup.EnvFromDumpLink, http.MethodGet, src.bucket, dumpKey(src.run.ObjectKey))
		link(backup.EnvFromManifestLink, http.MethodGet, src.bucket, manifestKey(src.run.ObjectKey))
	}
	if in.run.Kind == store.RunTest {
		env[backup.EnvMode] = backup.ModeTest
		return env, secret, nil
	}
	recipients, err := json.Marshal([]string{in.db.Recipient, in.storage.RecoveryRecipient})
	if err != nil {
		return nil, nil, err
	}
	env[backup.EnvRecipients] = string(recipients)
	link(backup.EnvDumpLink, http.MethodPut, in.bucket, dumpKey(in.key))
	link(backup.EnvManifestLink, http.MethodPut, in.bucket, manifestKey(in.key))
	if in.run.Kind == store.RunRestore {
		env[backup.EnvMode] = backup.ModeRestore
		link(backup.EnvReadDumpLink, http.MethodGet, in.bucket, dumpKey(in.key))
		link(backup.EnvReadManifestLink, http.MethodGet, in.bucket, manifestKey(in.key))
		return env, secret, nil
	}
	env[backup.EnvMode], env[backup.EnvSchemas] = backup.ModeBackup, string(schemas)
	return env, secret, nil
}

// runTask builds the image_deploy task of a run.
func (s *Server) runTask(ctx context.Context, in runInput, now time.Time) (backupTaskFrame, error) {
	img, err := runSpec(in.db.Name, in.db.DatabaseSettings, in.run, in.limit)
	if err != nil {
		return backupTaskFrame{}, err
	}
	life := time.Duration(catalog.DeployTimeoutSec(img))*time.Second + backupLinkSpare
	env, secret, err := s.runEnv(ctx, in, now, life)
	if err != nil {
		return backupTaskFrame{}, err
	}
	return s.taskFrame(ctx, in.db.ProjectSlug, store.BackupEntryPrefix+in.db.Name, in.host, img, env, secret)
}

// taskFrame is the image_deploy task of a run of an image of Deploybot's own.
func (s *Server) taskFrame(ctx context.Context, slug, entry string, host store.Host, img catalog.Image, env map[string]string, hidden map[string]bool) (backupTaskFrame, error) {
	spec, err := storedSpec(img, host)
	if err != nil {
		return backupTaskFrame{}, err
	}
	merged := newEnvMerge(env, hidden)
	task := map[string]any{
		"project": slug, "entry": entry, "spec": spec, "env": env,
		// The image is public: a project's own registry login could only
		// make the pull fail.
		"registry_auth": nil,
		"force":         true,
		"spec_hash":     catalog.ImageHash(img, nil),
	}
	if host.Programs.Files {
		task["secret_keys"] = merged.secretKeys
	}
	if host.Programs.EnvHash {
		hash, err := s.Secrets.EnvHash(ctx, env)
		if err != nil {
			return backupTaskFrame{}, err
		}
		task["env_hash"] = hash
	}
	return backupTaskFrame{spec: task, timeoutSec: catalog.DeployTimeoutSec(img), forms: merged.forms()}, nil
}

// performRun sends a started run's task and settles the run. A run whose
// result does not come stays running: a late result or settleOverdue ends it.
// It reports whether the run ended.
func (s *Server) performRun(ctx context.Context, db store.Database, host store.Host, run store.DatabaseRun, task backupTaskFrame) bool {
	if run.Step == "" {
		if name := s.stopHeld(ctx, db, &run); name != "" {
			return s.endUnsent(ctx, db, run, store.RunFinish{Reason: reasonRunServiceStop, Names: []string{name}})
		}
	}
	wait, cancel := context.WithTimeout(ctx, time.Duration(task.timeoutSec+resultMarginSec)*time.Second)
	defer cancel()
	res, err := s.Hub.ImageWithID(wait, host, imageKind("deploy"), task.spec, task.timeoutSec, *run.TaskID)
	var call *agentws.CallError
	if errors.As(err, &call) && !call.FromResult {
		switch {
		case call.MaybeSent, call.Code == "timeout":
			return false
		case call.Agent == "busy":
			return s.notSent(ctx, db, run, waitHostBusy, reasonRunHostBusy)
		case call.Code == "unavailable":
			return s.notSent(ctx, db, run, waitHostOffline, reasonRunHostOffline)
		}
		return s.notSent(ctx, db, run, "", refusedRunReason(call.Cause))
	}
	return s.endRun(ctx, db, run, takeDeploy(res, err, task.forms), true)
}

// refusedRunReason maps the agent's policy_denied cause.
func refusedRunReason(cause string) string {
	switch cause {
	case "images_off":
		return reasonRunHostSetup
	case "project":
		return reasonRunProject
	case "image", "digest":
		return reasonRunImage
	case "shared_network":
		return reasonRunNetwork
	case "host_network":
		return reasonRunHostNetwork
	}
	return reasonRunHostRefused
}

// notSent settles a run whose task the host did not take: it waits again when
// wait says for what, else it ends. A restore does not wait, nor a run that
// holds services, because they are stopped by now. One that must be settled always waits.
func (s *Server) notSent(ctx context.Context, db store.Database, run store.DatabaseRun, wait, reason string) bool {
	switch {
	case run.Step == store.StepSettle:
		if wait == "" {
			wait = waitCheck
		}
		s.unsettle(ctx, run, run.Reason, wait)
		return false
	case wait != "" && run.Kind != store.RunRestore && len(run.Held) == 0:
		s.logStoreErr("run requeue not stored", run, s.Store.RequeueRun(ctx, run.ID, wait))
		return false
	}
	return s.endUnsent(ctx, db, run, store.RunFinish{Reason: reason})
}

// endUnsent ends a run that has neither a container nor a file.
func (s *Server) endUnsent(ctx context.Context, db store.Database, run store.DatabaseRun, fin store.RunFinish) bool {
	if !s.finishRun(ctx, db, run, fin) {
		return false
	}
	s.logStoreErr("run cleanup not stored", run, errors.Join(s.Store.RunFilesGone(ctx, run.ID), s.Store.RunCleaned(ctx, run.ID)))
	s.releaseHeld(ctx, db, run)
	return true
}

func (s *Server) logStoreErr(msg string, run store.DatabaseRun, err error) {
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logger().Error(msg, "run", run.ID.String(), "sqlstate", dbErrCode(err))
	}
}

// endRun settles a run from what the host said, tells the agent to forget
// the result, starts the services it held, removes the container and, after a
// good run, deletes what the keep rule no longer needs. known is false when
// the output could not be redacted against the run's own secrets: then none
// of it is kept. It reports whether the run went on.
func (s *Server) endRun(ctx context.Context, db store.Database, run store.DatabaseRun, got imageCall, known bool) bool {
	fin, res := runFinish(run, got, known)
	good := fin.Reason == ""
	switch {
	case run.Step == store.StepSettle && res != nil && res.Reason == backup.ReasonUnknown:
		// Nobody can tell from there, now or later.
	case run.Step == store.StepSettle && !good:
		return s.unsettle(ctx, run, run.Reason, waitCheck)
	case run.Step == store.StepSettle && !*res.Restored:
		fin = store.RunFinish{Reason: notRestored(run)}
	case run.Kind == store.RunRestore && !good && (res == nil || res.Reason == backup.ReasonUnknown):
		return s.unsettle(ctx, run, fin.Reason, "")
	case run.Kind == store.RunBackup && good:
		fin.Reason = s.checkBackupFiles(ctx, run, fin)
	}
	if fin.Reason == "" && res.Marks != "" && !s.storeMarks(ctx, run, res.Marks) {
		return false // settleOverdue reads the result again
	}
	if !s.finishRun(ctx, db, run, fin) {
		return false
	}
	s.Hub.AckResult(run.HostID, *run.TaskID)
	s.releaseHeld(ctx, db, run)
	s.cleanRun(ctx, db, run)
	switch fin.Reason {
	case "":
		if run.Kind == store.RunBackup || run.Kind == store.RunRestore {
			s.resolveProblem(ctx, store.ProblemBackupStorage, db.OrgID.String(), storageResolvedTitle, "A backup was stored.")
		}
		s.deleteOldBackups(ctx, db)
	case reasonRunStorage, string(backup.ReasonUploadRefused):
		s.storageRefused(ctx, db.OrgID, *run.StorageID)
	}
	return true
}

// finishRun stores a run's end. false means that the store failed, and the
// run stays running for settleOverdue.
func (s *Server) finishRun(ctx context.Context, db store.Database, run store.DatabaseRun, fin store.RunFinish) bool {
	ended := false
	err := s.settle(func(c context.Context) error {
		err := s.Store.FinishRun(c, run.ID, fin, s.now())
		if errors.Is(err, store.ErrNotFound) {
			return nil // ended by another path first
		}
		ended = err == nil
		return err
	})
	s.logStoreErr("run result not stored", run, err)
	if err == nil {
		s.databaseRuns.settled(run.ID)
	}
	if ended && run.Kind == store.RunRestore {
		s.auditRestored(ctx, db, run, fin)
	}
	return err == nil
}

// runMode is the mode of the program that run's task starts, as its result
// names it.
func runMode(run store.DatabaseRun) string {
	switch {
	case run.Step == store.StepSettle:
		return backup.ModeSettle
	case run.Kind == store.RunRestore:
		return backup.ModeRestore
	case run.Kind == store.RunTest:
		return backup.ModeTest
	case run.Kind == store.RunCheck:
		return backup.ModeCheck
	case run.Kind == sqlRunKind:
		return backup.ModeQuery
	}
	return ""
}

// runFinish reads the program's result line. The result is nil when there is
// none, and then the run failed in a way that the program could not tell.
func runFinish(run store.DatabaseRun, got imageCall, known bool) (fin store.RunFinish, out *backup.Result) {
	res, err := backup.ParseResult(got.lines)
	switch {
	case err == nil && (!res.OK || res.Mode == runMode(run)):
		fin = store.RunFinish{
			Reason: string(res.Reason), Code: res.Code, Names: res.Names, ServerVersion: res.Server, Tables: res.Tables, Rows: res.Rows,
			Skipped: res.Skipped, OtherSchemas: res.Other, OtherTotal: res.OtherTotal, LargeObjects: res.LargeObjects,
		}
		if res.OK {
			if res.Dump != nil {
				fin.Bytes, fin.SHA256 = res.Dump.Bytes, res.Dump.SHA256
			}
			if res.Manifest != nil {
				fin.ManifestBytes, fin.ManifestSHA256 = res.Manifest.Bytes, res.Manifest.SHA256
			}
			return fin, &res
		}
		out = &res
	case got.outcome == "timeout":
		fin.Reason = string(backup.ReasonTimeout)
	case got.exit == nil:
		fin.Reason = reasonRunNotStarted
	case *got.exit == 137:
		fin.Reason = reasonRunMemory
	default:
		fin.Reason = reasonRunCrashed
	}
	if known {
		if got.agentReason != "" {
			fin.LogTail = append(fin.LogTail, got.agentReason)
		}
		fin.LogTail = append(fin.LogTail, storedTail(got.lines)...)
	}
	return fin, out
}

// checkBackupFiles asks the storage for both files and returns why they do not
// count, or "".
func (s *Server) checkBackupFiles(ctx context.Context, run store.DatabaseRun, fin store.RunFinish) string {
	st, err := s.Store.BackupStorageByID(ctx, *run.StorageID)
	if err != nil {
		return reasonRunStorageQuiet
	}
	bucket, err := s.openStorage(ctx, st)
	if err != nil {
		return reasonRunStorageQuiet
	}
	for _, f := range []struct {
		key  string
		size int64
	}{{dumpKey(run.ObjectKey), fin.Bytes}, {manifestKey(run.ObjectKey), fin.ManifestBytes}} {
		size, err := s.storedSize(ctx, bucket, f.key)
		switch {
		case errors.Is(err, objstore.ErrRefused):
			return reasonRunStorage
		case errors.Is(err, objstore.ErrNotFound), err == nil && size != f.size:
			return reasonRunFileMissing
		case err != nil:
			return reasonRunStorageQuiet
		}
	}
	return ""
}

// storedSize asks again when the storage does not answer.
func (s *Server) storedSize(ctx context.Context, bucket objstore.Bucket, key string) (int64, error) {
	pauses := s.databaseRuns.checkPauses
	if pauses == nil {
		pauses = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}
	}
	for i := 0; ; i++ {
		size, err := s.objects().Size(ctx, bucket, key)
		if !errors.Is(err, objstore.ErrUnavailable) || i == len(pauses) {
			return size, err
		}
		time.Sleep(pauses[i])
	}
}

// lateRun settles a backup run from a result that no waiter took, after an
// API restart for example. found is false when the task is not a run's.
func (s *Server) lateRun(ctx context.Context, hostID, taskID uuid.UUID, res agentws.LiveResult, callErr error) (found bool, err error) {
	run, err := s.Store.RunByTask(ctx, hostID, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil || run.State != store.RunRunning {
		return true, err
	}
	db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
	if err != nil {
		return true, err
	}
	// Off the read loop: the end of a run asks the storage and the host.
	if s.databaseRuns.take(slotOf(db)) {
		s.inSlot(slotOf(db), func() bool {
			return s.endRun(context.WithoutCancel(ctx), db, run, takeDeploy(res, callErr, nil), false)
		})
	}
	return true, agentws.ErrAckLater
}

// settleOverdue ends each run whose result never came, from what its
// container left on the host.
func (s *Server) settleOverdue(ctx context.Context) error {
	runs, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.State != store.RunRunning || run.DeadlineAt.After(s.now()) {
			continue
		}
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return err
		}
		if !s.databaseRuns.take(slotOf(db)) {
			continue
		}
		s.inSlot(slotOf(db), func() bool {
			ctx := context.WithoutCancel(ctx)
			got := s.containerEnd(ctx, db, run)
			if got == nil {
				if run.Kind == store.RunRestore {
					return s.unsettle(ctx, run, reasonRunNoResult, "")
				}
				ended := s.finishRun(ctx, db, run, store.RunFinish{Reason: reasonRunNoResult})
				s.cleanRun(ctx, db, run)
				return ended
			}
			return s.endRun(ctx, db, run, *got, false)
		})
	}
	return nil
}

// containerEnd is a run's exit code and last lines read from its container,
// or nil when the host cannot say.
func (s *Server) containerEnd(ctx context.Context, db store.Database, run store.DatabaseRun) *imageCall {
	status, err := s.runContainer(ctx, db, run, "status", nil)
	if err != nil {
		return nil
	}
	got := takeStatus(false, status, nil, nil)
	if got.request || got.status.ExitCode == nil || got.status.State == "running" {
		return nil
	}
	logs, err := s.runContainer(ctx, db, run, "logs", map[string]any{"lines": maxAgentLines})
	if err != nil {
		return nil
	}
	got.lines, got.exit = takeLogs(logs, nil, nil).logs.Lines, got.status.ExitCode
	return &got
}

// runContainer sends a short container task about a run's container.
func (s *Server) runContainer(ctx context.Context, db store.Database, run store.DatabaseRun, action string, more map[string]any) (agentws.LiveResult, error) {
	host, err := s.Store.GetHost(ctx, run.HostID)
	if err != nil {
		return agentws.LiveResult{}, err
	}
	spec := map[string]any{"project": db.ProjectSlug, "entry": store.BackupEntryPrefix + db.Name}
	for k, v := range more {
		spec[k] = v
	}
	timeout := catalog.ShortTimeoutSec()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	return s.Hub.Image(ctx, host, imageKind(action), spec, timeout)
}

// containerRemoved removes a container of Deploybot's own from a host and
// reports whether it is gone. On a removed host nothing is left to ask.
func (s *Server) containerRemoved(ctx context.Context, hostID uuid.UUID, slug, name string) bool {
	host, err := s.Store.GetHost(ctx, hostID)
	if err != nil {
		return false
	}
	if host.RevokedAt != nil {
		return true
	}
	timeout := catalog.ShortTimeoutSec()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	res, err := s.Hub.Image(ctx, host, imageKind("remove"), map[string]any{"project": slug, "entry": name}, timeout)
	got := takeStatus(true, res, err, nil)
	return (!got.request && got.outcome == "succeeded") || got.code == "not_found"
}

// cleanRun removes a run's container and reports whether it is gone. What
// fails is repeated by the sweep.
func (s *Server) cleanRun(ctx context.Context, db store.Database, run store.DatabaseRun) bool {
	if !s.containerGone(ctx, db, run) {
		return false
	}
	err := s.Store.RunCleaned(ctx, run.ID)
	s.logStoreErr("backup cleanup not stored", run, err)
	return err == nil
}

// containerGone removes the container of db's runs from run's host.
func (s *Server) containerGone(ctx context.Context, db store.Database, run store.DatabaseRun) bool {
	return s.containerRemoved(ctx, run.HostID, db.ProjectSlug, store.BackupEntryPrefix+db.Name)
}

// sweepRunContainers repeats removals that failed, never while a run in the
// same slot is going, whose container has the same name. It comes after
// startQueued, so a removal that keeps failing never holds up a backup.
func (s *Server) sweepRunContainers(ctx context.Context) error {
	left, err := s.Store.ListRunCleanups(ctx)
	if err != nil || len(left) == 0 {
		return err
	}
	runs, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		return err
	}
	going, err := s.goingSlots(ctx, runs)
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
		if going[slotOf(db)] || !s.databaseRuns.take(slotOf(db)) {
			continue
		}
		s.inSlot(slotOf(db), func() bool { return s.cleanRun(context.WithoutCancel(ctx), db, run) })
	}
	return nil
}

// databaseHousekeeping deletes, once an hour, the copies of removed
// databases as each reaches its age, and the rows nothing needs.
func (s *Server) databaseHousekeeping(ctx context.Context) error {
	now := s.now()
	if now.Sub(s.databaseRuns.lastHourly) < backupHousekeep {
		return nil
	}
	s.databaseRuns.lastHourly = now
	gone, err := s.Store.ListGoneDatabases(ctx)
	if err != nil {
		return err
	}
	s.databaseRuns.background.Go(func() {
		ctx := context.WithoutCancel(ctx)
		for _, db := range gone {
			s.deleteOldBackups(ctx, db)
		}
		if err := s.Store.PruneSQLRuns(ctx, now.Add(-backupKeepRuns)); err != nil {
			s.logger().Error("SQL run prune failed", "sqlstate", dbErrCode(err))
		}
		if err := s.Store.PruneVolumeCopies(ctx, now.Add(-backupKeepRuns)); err != nil {
			s.logger().Error("volume copy prune failed", "sqlstate", dbErrCode(err))
		}
		if err := s.Store.PruneDatabases(ctx, now.Add(-backupKeepRuns)); err != nil {
			s.logger().Error("database prune failed", "sqlstate", dbErrCode(err))
		}
	})
	return nil
}

// deleteOldBackups deletes the files the keep rule no longer needs.
func (s *Server) deleteOldBackups(ctx context.Context, db store.Database) {
	runs, err := s.Store.ListStoredRuns(ctx, db.ID)
	if err != nil {
		s.logger().Error("old backups not read", "sqlstate", dbErrCode(err))
		return
	}
	// The settings may have changed while the run was going.
	if db, err = s.Store.DatabaseByID(ctx, db.ID); err != nil || db.JobsOff && !db.Gone {
		return // without new backups no old one goes
	}
	tested, err := s.lastTest(ctx, db.ID)
	if err != nil {
		s.logger().Error("last test not read", "sqlstate", dbErrCode(err))
		return
	}
	active, err := s.Store.ListActiveRuns(ctx)
	if err != nil {
		s.logger().Error("runs not read", "sqlstate", dbErrCode(err))
		return
	}
	old := slices.DeleteFunc(oldBackups(db, runs, tested, limits.Length(s.limitValues(), limits.DatabaseManualKeep), s.now()), func(run store.DatabaseRun) bool {
		return slices.ContainsFunc(active, func(r store.DatabaseRun) bool { return r.SourceRunID != nil && *r.SourceRunID == run.ID })
	})
	for _, run := range old[:min(len(old), backupDeletesOnce)] {
		if err := s.deleteFiles(ctx, run); err != nil {
			s.logger().Error("old backup not deleted", "run", run.ID.String())
			if errors.Is(err, objstore.ErrRefused) {
				s.storageRefused(ctx, db.OrgID, *run.StorageID)
			}
			return
		}
	}
}

func (s *Server) deleteFiles(ctx context.Context, run store.DatabaseRun) error {
	st, err := s.Store.BackupStorageByID(ctx, *run.StorageID)
	if err != nil {
		return err
	}
	bucket, err := s.openStorage(ctx, st)
	if err != nil {
		return err
	}
	for _, key := range []string{dumpKey(run.ObjectKey), manifestKey(run.ObjectKey)} {
		if err := s.objects().Delete(ctx, bucket, key); err != nil {
			return err
		}
	}
	return s.Store.RunFilesGone(ctx, run.ID)
}

// Backup problems in the bell.
const (
	storageRefusedTitle  = "The backup storage refused Deploybot"
	storageResolvedTitle = "The backup storage works again"
)

// storageRefused opens the organization's storage problem, unless the
// refusal came from a storage that is no longer the current one.
func (s *Server) storageRefused(ctx context.Context, orgID, storageID uuid.UUID) {
	if st, err := s.Store.GetBackupStorage(ctx, orgID); err != nil || st.ID != storageID {
		return
	}
	s.openProblem(ctx, store.ProblemOpen{
		Kind: store.ProblemBackupStorage, Subject: orgID.String(), OrgID: orgID, Level: store.ProblemNeedsAction,
		Title: storageRefusedTitle, Detail: "The key or the bucket was rejected. Check the backup storage in the organization's Settings.",
	})
}

// sweepBackupProblems opens and resolves backup_stale, backup_failed and
// restore_test.
func (s *Server) sweepBackupProblems(ctx context.Context, now time.Time) {
	dbs, err := s.Store.ListScheduledDatabases(ctx)
	if err != nil {
		s.logger().Error("problem sweep failed", "kind", store.ProblemBackupStale)
		return
	}
	watched := map[string]bool{}
	for _, db := range dbs {
		subject := db.ID.String()
		watched[subject], watched[lateTestSubject(db)] = true, true
		runs, err := s.Store.ListRuns(ctx, db.ID, store.RunBackup, runsRead)
		if err != nil {
			s.logger().Error("problem sweep failed", "kind", store.ProblemBackupStale)
			continue
		}
		open := func(kind, level, title, detail string) {
			project, host := db.ProjectID, db.HostID
			s.openProblem(ctx, store.ProblemOpen{Kind: kind, Subject: subject, OrgID: db.OrgID, ProjectID: &project, HostID: &host, Level: level, Title: title, Detail: detail})
		}
		since, last := *db.ScheduledSince, "never"
		var ended []store.DatabaseRun
		for _, run := range runs {
			if run.FinishedAt == nil || onlyOfMove(run) || run.Reason == reasonRunTurnedOff {
				continue
			}
			ended = append(ended, run)
			if run.State == store.RunSucceeded {
				last = spanText(now.Sub(run.CreatedAt)) + " ago"
				if run.CreatedAt.After(since) {
					since = run.CreatedAt
				}
				break
			}
		}
		if now.Sub(since) > backupStaleAfter(db.Schedule.Every) {
			open(store.ProblemBackupStale, store.ProblemNeedsAction, "No recent backup of "+db.Name, "Last good backup: "+last+"."+whyNot(runs))
		} else if s.problemOpen(ctx, store.ProblemBackupStale, subject) {
			s.resolveProblem(ctx, store.ProblemBackupStale, subject, db.Name+" is backed up again", "Last good backup: "+last+".")
		}
		if len(ended) >= 2 && ended[0].State == store.RunFailed && ended[1].State == store.RunFailed {
			open(store.ProblemBackupFailed, store.ProblemHeadsUp, "Backups of "+db.Name+" are failing", "Last failure: "+runReasons[ended[0].Reason]+".")
		} else if len(ended) > 0 && ended[0].State == store.RunSucceeded && s.problemOpen(ctx, store.ProblemBackupFailed, subject) {
			s.resolveProblem(ctx, store.ProblemBackupFailed, subject, "Backups of "+db.Name+" work again", "The newest backup succeeded.")
		}
		test, err := s.lastTest(ctx, db.ID)
		if err != nil {
			s.logger().Error("problem sweep failed", "kind", store.ProblemRestoreTest)
			continue
		}
		if err := s.sweepLateTest(ctx, db, test, now); err != nil {
			s.logger().Error("problem sweep failed", "kind", store.ProblemRestoreTest)
		}
		switch testOutcome(test) {
		case testFailed:
			open(store.ProblemRestoreTest, store.ProblemNeedsAction, "The restore test of "+db.Name+" failed",
				"Until a test passes, nothing proves that its backups work. The reason: "+runReasons[test.Reason]+".")
		case testPassed:
			if s.problemOpen(ctx, store.ProblemRestoreTest, subject) {
				s.resolveProblem(ctx, store.ProblemRestoreTest, subject, "The restore test of "+db.Name+" passed", "The newest test restored a whole backup.")
			}
		}
	}
	for _, kind := range []string{store.ProblemBackupStale, store.ProblemBackupFailed, store.ProblemRestoreTest} {
		rows, err := s.Store.ListProblems(ctx, store.ProblemFilter{All: true, Kind: kind})
		if err != nil {
			s.logger().Error("problem sweep failed", "kind", kind)
			continue
		}
		for _, p := range rows {
			if !watched[p.Subject] {
				s.resolveProblem(ctx, kind, p.Subject, "", "No longer checked: the schedule or the project's database jobs are off, or the database was removed.")
			}
		}
	}
}

// whyNot says what the newest run waits for or failed with.
func whyNot(runs []store.DatabaseRun) string {
	if len(runs) == 0 {
		return ""
	}
	if runs[0].State == store.RunQueued {
		if text := runWaits[runs[0].Wait]; text != "" {
			return " Waiting: " + text + "."
		}
	}
	if runs[0].State == store.RunFailed {
		return " Last failure: " + runReasons[runs[0].Reason] + "."
	}
	return ""
}

// runWaits is one sentence per wait.
var runWaits = map[string]string{
	waitStorage:     "the organization has no backup storage",
	waitHostOffline: "the host is offline",
	waitHostBusy:    "the host is busy with other work",
	waitMemory:      "the host has too little free memory",
	waitCheck:       "Deploybot could not check yet which data the database holds, and tries again",
}
