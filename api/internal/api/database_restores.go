package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/objstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Tests and restores of backups (api-v1 v1.92, docs/spec-database-backup.md,
// "Proving that a backup works" and "Restoring"): the parts of a run that a
// backup does not have. The routes are in restore_requests.go.

const (
	// runWaitLimit is how long a test or a restore may wait to start. A
	// restore that a person approved must not begin hours later, and a test
	// must not keep the next backups waiting.
	runWaitLimit = 30 * time.Minute
	// How long after a test the next one is due.
	testEvery = 7 * 24 * time.Hour
	testRetry = 24 * time.Hour
	// testAgain is how long after a test that never ran the next one waits.
	testAgain = time.Hour
	// testLate is how long no test may have run before the bell says so.
	testLate = 2 * testEvery
	// heldStopTime is the time a restore's deadline allows for its services
	// to stop.
	heldStopTime = 3 * time.Minute
	// heldStartFor is how long an online host is asked again to start a
	// service that it did not start.
	heldStartFor = 30 * time.Minute
	// settlePause is the time between two checks of a restore's outcome.
	settlePause = 5 * time.Minute

	msgHeld     = "%s is stopped while the database %s is restored; it starts again when the restore ends"
	msgHeldMove = "%s is stopped while the database %s is moved; it starts again only if the move fails"
)

// runSource is the backup that a test or a restore reads.
type runSource struct {
	run      store.DatabaseRun
	db       store.Database
	storage  store.BackupStorage
	bucket   objstore.Bucket
	identity string
}

// usable reports whether run is a good backup, or a safety backup, whose
// files are still in the storage.
func usable(run store.DatabaseRun) bool {
	return run.State == store.RunSucceeded && run.Stored && run.Bytes > 0
}

// runSource opens what run reads. It is nil for a backup, for a check and
// for a restore that is only settled. reason says why the source cannot be read.
func (s *Server) runSource(ctx context.Context, run store.DatabaseRun) (src *runSource, reason string, err error) {
	if run.Kind == store.RunBackup || run.Kind == store.RunCheck || run.Step == store.StepSettle {
		return nil, "", nil
	}
	if run.SourceRunID == nil {
		return nil, reasonRunSourceGone, nil
	}
	src = &runSource{}
	src.run, err = s.Store.GetRun(ctx, *run.SourceRunID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !usable(src.run)) {
		return nil, reasonRunSourceGone, nil
	}
	if err != nil {
		return nil, "", err
	}
	if src.db, err = s.Store.DatabaseByID(ctx, src.run.DatabaseID); err != nil {
		return nil, "", err
	}
	if src.storage, err = s.Store.BackupStorageByID(ctx, *src.run.StorageID); err != nil {
		return nil, "", err
	}
	if src.bucket, err = s.openStorage(ctx, src.storage); err != nil {
		return nil, "", err
	}
	src.identity, err = s.databaseKey(ctx, src.db)
	return src, "", err
}

// databaseKey opens the private key of a database's backups.
func (s *Server) databaseKey(ctx context.Context, db store.Database) (string, error) {
	return s.openText(ctx, seal.DatabaseKeyAAD(db.ProjectID.String(), db.ID.String()), db.Nonce, db.Ciphertext, db.KeyVersion)
}

// runStorage is where run's own files go or are. A test has none, and its row
// names the storage it reads.
func (s *Server) runStorage(ctx context.Context, db store.Database, run store.DatabaseRun, from *runSource) (store.BackupStorage, error) {
	switch {
	case run.Step == store.StepSettle:
		return s.Store.BackupStorageByID(ctx, *run.StorageID)
	case run.Kind == store.RunTest:
		return from.storage, nil
	}
	return s.Store.GetBackupStorage(ctx, db.OrgID)
}

// What a database's last ended test says.
const (
	testPassed      = "passed"
	testFailed      = "failed"
	testNotPossible = "not_possible" // the image lacks an extension
)

func testOutcome(run *store.DatabaseRun) string {
	switch {
	case run == nil:
		return ""
	case run.State == store.RunSucceeded:
		return testPassed
	case run.Reason == string(backup.ReasonExtension):
		return testNotPossible
	}
	return testFailed
}

// neverRanReasons are the ends of a run that did not get to its work, because
// of its host or a switch and not of what it was to do.
var neverRanReasons = []string{reasonRunWaited, reasonRunHostBusy, reasonRunHostOffline, reasonRunTurnedOff}

func neverRan(run store.DatabaseRun) bool { return slices.Contains(neverRanReasons, run.Reason) }

// lastTest is a database's last ended test, or nil. One that never ran says
// nothing about the backup and does not count.
func (s *Server) lastTest(ctx context.Context, databaseID uuid.UUID) (*store.DatabaseRun, error) {
	run, err := s.Store.LastEndedTest(ctx, databaseID, neverRanReasons)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// sweepLateTest opens a notice when the weekly test is on and none has run
// for testLate, and resolves it once a test ran or the tests are off. last is
// the database's last test that ran, or nil. The notice has a subject of its
// own, because an earlier test that failed keeps its notice meanwhile.
func (s *Server) sweepLateTest(ctx context.Context, db store.Database, last *store.DatabaseRun, now time.Time) error {
	subject := lateTestSubject(db)
	resolve := func(title, detail string) {
		if s.problemOpen(ctx, store.ProblemRestoreTest, subject) {
			s.resolveProblem(ctx, store.ProblemRestoreTest, subject, title, detail)
		}
	}
	if db.Test == store.TestOff {
		resolve("", "No longer checked: the weekly restore test is off.")
		return nil
	}
	if last != nil && now.Sub(*last.FinishedAt) <= testLate {
		resolve("A restore test of "+db.Name+" ran", "The Databases tab shows how it went.")
		return nil
	}
	// The tests may have been off until the settings were last saved.
	since := db.UpdatedAt
	if db.ScheduledSince != nil && db.ScheduledSince.After(since) {
		since = *db.ScheduledSince
	}
	if last != nil && last.FinishedAt.After(since) {
		since = *last.FinishedAt
	}
	if now.Sub(since) <= testLate {
		return nil
	}
	// Only tests that were tried count: without a backup or with the host
	// offline there is none, and backup_stale says so. While the next try
	// waits, the one before it gives the reason.
	runs, err := s.Store.ListRuns(ctx, db.ID, store.RunTest, 2)
	if err != nil {
		return err
	}
	for _, run := range runs {
		if run.FinishedAt == nil {
			continue
		}
		if !neverRan(run) {
			return nil
		}
		detail := "Nothing proves that its newest backups work. The last try: " + runReasons[run.Reason] + "."
		if run.Reason == reasonRunWaited {
			detail += fmt.Sprintf(" A test needs %d MB of free memory on the host and no other backup work there.", restoreMemoryMB+backupMemoryLeft>>20)
		}
		project, host := db.ProjectID, db.HostID
		s.openProblem(ctx, store.ProblemOpen{Kind: store.ProblemRestoreTest, Subject: subject, OrgID: db.OrgID, ProjectID: &project, HostID: &host,
			Level: store.ProblemNeedsAction, Title: "No restore test of " + db.Name + " has run for " + spanText(now.Sub(since)), Detail: detail})
		return nil
	}
	return nil
}

func lateTestSubject(db store.Database) string { return db.ID.String() + ":late" }

// newestBackup is a database's newest usable backup, or nil.
func (s *Server) newestBackup(ctx context.Context, databaseID uuid.UUID) (*store.DatabaseRun, error) {
	runs, err := s.Store.ListStoredRuns(ctx, databaseID)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if run.Kind == store.RunBackup && usable(run) {
			return &run, nil
		}
	}
	return nil, nil
}

// testDue reports whether newest should be tested now: a week after the last
// test, a day after one that failed, and at once for the first backup and
// for the first one after the secret, host, networks or schemas changed.
// A backup from before the schedule was turned on, or database jobs were turned
// on again, is not tested: the next one is.
func testDue(db store.Database, last *store.DatabaseRun, newest store.DatabaseRun, now time.Time) bool {
	if beforeSchedule(db, newest) {
		return false
	}
	if last == nil {
		return true
	}
	since := now.Sub(*last.FinishedAt)
	if changed := db.SourceChangedAt; changed != nil && last.SourceAt.Before(*changed) && !newest.CreatedAt.Before(*changed) {
		return true
	}
	if testOutcome(last) == testFailed {
		return since >= testRetry
	}
	return since >= testEvery
}

// beforeSchedule reports whether run is older than the schedule.
func beforeSchedule(db store.Database, run store.DatabaseRun) bool {
	return db.ScheduledSince != nil && run.CreatedAt.Before(*db.ScheduledSince)
}

// queueTests queues the tests that are due. It comes after queueDue, so a
// backup that is due goes first.
func (s *Server) queueTests(ctx context.Context) error {
	dbs, err := s.Store.ListScheduledDatabases(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, db := range dbs {
		if db.Test == store.TestOff {
			continue
		}
		last, err := s.lastTest(ctx, db.ID)
		if err != nil {
			return err
		}
		newest, err := s.newestBackup(ctx, db.ID)
		if err != nil {
			return err
		}
		if newest == nil || !testDue(db, last, *newest, now) {
			continue
		}
		if ready, err := s.testReady(ctx, db, now); err != nil {
			return err
		} else if !ready {
			continue
		}
		run := store.DatabaseRun{ID: uuid.New(), DatabaseID: db.ID, Kind: store.RunTest, Trigger: store.RunBySchedule, HostID: db.HostID, CreatedAt: now, Via: "schedule",
			SourceRunID: &newest.ID, SourceAt: &newest.CreatedAt}
		if err := s.Store.QueueRun(ctx, run); err != nil && !errors.Is(err, store.ErrConflict) && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// testReady reports whether a test that is due may be queued. While it waits,
// no backup of the database can run.
func (s *Server) testReady(ctx context.Context, db store.Database, now time.Time) (bool, error) {
	host, err := s.Store.GetHost(ctx, db.HostID)
	if err != nil || s.hostStatus(host) != "online" {
		return false, err
	}
	runs, err := s.Store.ListRuns(ctx, db.ID, store.RunTest, 1)
	if err != nil || len(runs) == 0 || runs[0].FinishedAt == nil {
		return true, err
	}
	return !neverRan(runs[0]) || now.Sub(*runs[0].FinishedAt) >= testAgain, nil
}

// settleState is what this process knows about a restore in StepSettle.
type settleState struct {
	// begun: the storage holds the restore's safety manifest, or did not say.
	begun     bool
	notBefore time.Time
}

func (d *databaseRuns) settling(id uuid.UUID) settleState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.settle[id]
}

func (d *databaseRuns) setSettling(id uuid.UUID, st settleState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.settle == nil {
		d.settle = map[uuid.UUID]settleState{}
	}
	d.settle[id] = st
}

func (d *databaseRuns) settled(id uuid.UUID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.settle, id)
}

// unsettle makes a restore whose outcome is not known wait for a check of the
// database. Its services stay stopped. reason is how the outcome was lost.
func (s *Server) unsettle(ctx context.Context, run store.DatabaseRun, reason, wait string) bool {
	if wait == waitCheck {
		st := s.databaseRuns.settling(run.ID)
		st.notBefore = s.now().Add(settlePause)
		s.databaseRuns.setSettling(run.ID, st)
	}
	err := s.settle(func(c context.Context) error { return s.Store.UnsettleRun(c, run.ID, reason, wait) })
	s.logStoreErr("restore not settled", run, err)
	if err != nil {
		return false
	}
	s.Hub.AckResult(run.HostID, *run.TaskID)
	return true
}

// beforeSettle does what must come before the check of the database: the
// container that may still restore has to be gone, and if the restore never
// stored its safety manifest it changed nothing, whatever the host says.
func (s *Server) beforeSettle(ctx context.Context, db store.Database, run store.DatabaseRun) (wait string, work func() bool, err error) {
	lost, err := s.settleLost(ctx, db, run)
	if err != nil {
		return "", nil, err
	}
	ctx = context.WithoutCancel(ctx)
	if lost {
		return "", func() bool { return s.endSettle(ctx, db, run, string(backup.ReasonUnknown)) }, nil
	}
	if run.Cleanup {
		host, err := s.Store.GetHost(ctx, run.HostID)
		if err != nil {
			return "", nil, err
		}
		if host.RevokedAt == nil && s.hostStatus(host) != "online" {
			return waitHostOffline, nil, nil
		}
		return "", func() bool { return s.cleanRun(ctx, db, run) }, nil
	}
	st := s.databaseRuns.settling(run.ID)
	if !st.begun {
		return "", func() bool { return s.restoreBegun(ctx, db, run) }, nil
	}
	if s.now().Before(st.notBefore) {
		return run.Wait, nil, nil
	}
	return "", nil, nil
}

// settleLost reports whether nobody can find out any more what became of a
// restore: its database is gone, or its connection changed since, so that a
// check might look at another database.
func (s *Server) settleLost(ctx context.Context, db store.Database, run store.DatabaseRun) (bool, error) {
	if db.Gone || (db.SourceChangedAt != nil && !db.SourceChangedAt.Before(*run.StartedAt)) {
		return true, nil
	}
	set, err := s.Store.GetEnvSet(ctx, db.ProjectID, db.URLSet)
	if errors.Is(err, store.ErrNotFound) {
		return true, nil
	}
	return err == nil && !set.UpdatedAt.Before(*run.StartedAt), err
}

// endSettle ends a restore in StepSettle as failed without another check.
func (s *Server) endSettle(ctx context.Context, db store.Database, run store.DatabaseRun, reason string) bool {
	if !s.finishRun(ctx, db, run, store.RunFinish{Reason: reason}) {
		return false
	}
	s.releaseHeld(ctx, db, run)
	return true
}

// notRestored is why a settled restore replaced nothing. Its outcome is known
// now, so it is not backup.ReasonUnknown any more.
func notRestored(run store.DatabaseRun) string {
	if run.Reason == string(backup.ReasonUnknown) {
		return reasonRunNotRestored
	}
	return run.Reason
}

// restoreBegun asks the storage for a restore's safety manifest and ends the
// restore as failed when there is none.
func (s *Server) restoreBegun(ctx context.Context, db store.Database, run store.DatabaseRun) bool {
	storage, err := s.Store.BackupStorageByID(ctx, *run.StorageID)
	if err != nil {
		return false
	}
	bucket, err := s.openStorage(ctx, storage)
	if err != nil {
		return false
	}
	_, err = s.storedSize(ctx, bucket, manifestKey(run.ObjectKey))
	if errors.Is(err, objstore.ErrNotFound) {
		return s.endSettle(ctx, db, run, notRestored(run))
	}
	s.databaseRuns.setSettling(run.ID, settleState{begun: true})
	return true
}

// auditRestored records a restore's outcome for the person who approved it.
func (s *Server) auditRestored(ctx context.Context, db store.Database, run store.DatabaseRun, fin store.RunFinish) {
	result := "succeeded"
	detail := map[string]any{"name": db.Name, "run": run.ID.String()}
	if fin.Reason != "" {
		result, detail["reason"] = "failed", fin.Reason
	}
	s.Audit.Record(ctx, store.AuditRow{ActorUserID: run.RequestedBy, Via: run.Via, ProjectID: idPtr(db.ProjectID), HostID: idPtr(run.HostID),
		Action: audit.ActionDatabaseRestored, Decision: audit.DecisionAllowed, Result: &result, Detail: detail})
}

// Held services.

// heldReason is why action cannot start entry on hostID now, or "": a restore
// or a move holds it, or a copy of its volume.
func (s *Server) heldReason(ctx context.Context, entry store.CatalogEntry, hostID uuid.UUID, action string) (string, error) {
	switch action {
	case "run", "restart", "deploy", "rollback":
	default:
		return "", nil
	}
	if msg, err := s.copyHolds(ctx, entry, hostID); err != nil || msg != "" {
		return msg, err
	}
	run, err := s.Store.EntryHeld(ctx, entry.ID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
	if err != nil {
		return "", err
	}
	if run.Kind == store.RunBackup {
		return fmt.Sprintf(msgHeldMove, entry.Name, db.Name), nil
	}
	return fmt.Sprintf(msgHeld, entry.Name, db.Name), nil
}

// heldTask sends one short container task about a held service. ok is false
// when the host did not do it.
func (s *Server) heldTask(ctx context.Context, slug string, h store.HeldService, action string) (state string, ok bool) {
	host, err := s.Store.GetHost(ctx, h.HostID)
	if err != nil || host.RevokedAt != nil {
		return "", false
	}
	timeout := catalog.ShortTimeoutSec()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	res, err := s.Hub.Image(ctx, host, imageKind(action), map[string]any{"project": slug, "entry": h.Name}, timeout)
	got := takeStatus(false, res, err, nil)
	return got.status.State, !got.request && got.outcome == "succeeded"
}

// eachHeld runs fn for every service of held at once, and waits.
func eachHeld(held []store.HeldService, fn func(h *store.HeldService)) {
	eachHeldAt(held, func(_ int, h *store.HeldService) { fn(h) })
}

func eachHeldAt(held []store.HeldService, fn func(i int, h *store.HeldService)) {
	var wg sync.WaitGroup
	for i := range held {
		wg.Go(func() { fn(i, &held[i]) })
	}
	wg.Wait()
}

// containerUp reports whether a container in state runs or will by itself.
func containerUp(state string) bool {
	return state == "running" || state == "restarting" || state == "paused"
}

// stopHeld stops the services of a run that run now. It stores which
// ones before it stops any, so that they are started again whatever happens.
// It returns the name of one that did not stop, or "".
func (s *Server) stopHeld(ctx context.Context, db store.Database, run *store.DatabaseRun) string {
	if len(run.Held) == 0 {
		return ""
	}
	held := slices.Clone(run.Held)
	failed := make(chan string, 2*len(held))
	eachHeld(held, func(h *store.HeldService) {
		state, ok := s.heldTask(ctx, db.ProjectSlug, *h, "status")
		switch {
		case !ok:
			failed <- h.Name
		case containerUp(state):
			h.State = store.HeldStopped
		default:
			h.State = store.HeldIdle
		}
	})
	if len(failed) > 0 {
		return <-failed // none was stopped, and none is stored as such
	}
	if err := s.Store.SetRunHeld(ctx, run.ID, held, true); err != nil {
		s.logStoreErr("held services not stored", *run, err)
		return held[0].Name
	}
	run.Held = held
	eachHeld(held, func(h *store.HeldService) {
		if h.State != store.HeldStopped {
			return
		}
		if state, ok := s.heldTask(ctx, db.ProjectSlug, *h, "stop"); !ok || containerUp(state) {
			failed <- h.Name
		}
	})
	if len(failed) > 0 {
		return <-failed
	}
	return ""
}

// releaseHeld starts the services again that an ended restore stopped, and
// then lets go of all of them. What an offline host holds waits for it. The
// services of a move wait for its end, and stay stopped after a good one.
func (s *Server) releaseHeld(ctx context.Context, db store.Database, run store.DatabaseRun) {
	run, err := s.Store.GetRun(ctx, run.ID)
	if err != nil || !run.Holding || run.FinishedAt == nil {
		return
	}
	ended := *run.FinishedAt
	switch move, err := s.moveOf(ctx, run); {
	case err != nil, move != nil && move.State == store.RunRunning:
		return
	case move != nil && move.State == store.RunSucceeded:
		for i := range run.Held {
			if run.Held[i].State == store.HeldStopped {
				run.Held[i].State = store.HeldLeft
			}
		}
		s.logStoreErr("held services not stored", run, s.Store.SetRunHeld(ctx, run.ID, run.Held, false))
		return
	case move != nil:
		ended = *move.FinishedAt
	}
	giveUp := s.now().Sub(ended) > heldStartFor
	eachHeld(run.Held, func(h *store.HeldService) {
		if h.State != store.HeldStopped {
			return
		}
		host, err := s.Store.GetHost(ctx, h.HostID)
		switch {
		case err != nil:
		case host.RevokedAt != nil:
			h.State = store.HeldNotStarted
		default:
			if state, ok := s.heldTask(ctx, db.ProjectSlug, *h, "run"); ok && containerUp(state) {
				h.State = store.HeldStarted
			} else if giveUp && s.hostStatus(host) == "online" {
				h.State = store.HeldNotStarted
			}
		}
	})
	holding := slices.ContainsFunc(run.Held, func(h store.HeldService) bool { return h.State == store.HeldStopped })
	s.logStoreErr("held services not stored", run, s.Store.SetRunHeld(ctx, run.ID, run.Held, holding))
}

// sweepHeld goes on with releaseHeld for restores and moves whose services did not all
// start again.
func (s *Server) sweepHeld(ctx context.Context) error {
	runs, err := s.Store.ListHoldingRuns(ctx)
	if err != nil {
		return err
	}
	for _, run := range runs {
		db, err := s.Store.DatabaseByID(ctx, run.DatabaseID)
		if err != nil {
			return err
		}
		if !s.databaseRuns.take(slotOf(db)) {
			continue
		}
		s.inSlot(slotOf(db), func() bool {
			s.releaseHeld(context.WithoutCancel(ctx), db, run)
			return false
		})
	}
	return nil
}
