package api

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/backup"
)

// Moves of databases (api-v1 v1.93, docs/spec-database-backup.md, "Moving a
// database"): a backup of the source, a restore into the target and, for a
// final move, a check of the source. The steps are ordinary runs; the sweep
// adds each one when the one before it has ended, so a move survives a
// restart of the API. The routes are in move_requests.go.

// newMove is the move that a request starts. Its id and those of its runs are
// made from the request, so that the request's page finds them.
func newMove(requestHash []byte) store.DatabaseMove {
	id := func(part string) uuid.UUID {
		return uuid.NewSHA1(uuid.Nil, append([]byte("move "+part+":"), requestHash...))
	}
	return store.DatabaseMove{ID: id("all"), BackupRunID: id("backup"), RestoreRunID: id("restore"), CheckRunID: id("check")}
}

// moveOf is the move that run is part of, or nil.
func (s *Server) moveOf(ctx context.Context, run store.DatabaseRun) (*store.DatabaseMove, error) {
	if run.Trigger != store.RunByPerson || run.Kind == store.RunTest {
		return nil, nil
	}
	move, err := s.Store.MoveOfRun(ctx, run.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return &move, err
}

// moveMarks is backup.EnvMarks of a move's run.
func (s *Server) moveMarks(ctx context.Context, move *store.DatabaseMove, run store.DatabaseRun) (string, error) {
	switch {
	case move == nil || run.Step == store.StepSettle:
		return "", nil
	case run.Kind == store.RunCheck:
		return move.SourceMarks, nil
	case run.Kind == store.RunRestore:
		marks, err := s.Store.MoveMarks(ctx, move.SourceID, move.TargetID)
		return cmp.Or(marks, backup.MarksEmpty), err
	case move.Mode == store.MoveFinal:
		return backup.MarksTake, nil
	}
	return "", nil
}

// storeMarks stores what a run of a move reported. The move may have failed
// meanwhile: then they are not needed.
func (s *Server) storeMarks(ctx context.Context, run store.DatabaseRun, marks string) bool {
	err := s.settle(func(c context.Context) error {
		if err := s.Store.SetMoveMarks(c, run.ID, marks); !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return nil
	})
	s.logStoreErr("marks not stored", run, err)
	return err == nil
}

// onlyOfMove reports whether run failed in a way that says nothing about the
// database's ordinary backups: only a move stops services, refuses sessions
// and needs the write counts.
func onlyOfMove(run store.DatabaseRun) bool {
	if run.Kind != store.RunBackup {
		return false
	}
	switch run.Reason {
	case reasonRunServiceStop, string(backup.ReasonInUse), string(backup.ReasonPrepared), string(backup.ReasonUncounted):
		return true
	}
	return false
}

// advanceMoves adds the next run of each running move, or ends the move.
func (s *Server) advanceMoves(ctx context.Context) error {
	moves, err := s.Store.ListRunningMoves(ctx)
	if err != nil {
		return err
	}
	for _, move := range moves {
		source, err := s.Store.DatabaseByID(ctx, move.SourceID)
		if err != nil {
			return err
		}
		target, err := s.Store.DatabaseByID(ctx, move.TargetID)
		if err != nil {
			return err
		}
		next, ended, reason := (*store.DatabaseRun)(nil), true, reasonMoveGone
		if !source.Gone && !target.Gone {
			if next, ended, reason, err = s.nextOfMove(ctx, move, source, target); err != nil {
				return err
			}
		}
		if next != nil {
			// A database that is gone by now ends the move at the next sweep.
			if err := s.Store.QueueRun(ctx, *next); err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrConflict) {
				return err
			}
		}
		if !ended {
			continue
		}
		// sweepHeld, later in this sweep, lets go of the services.
		if err := s.Store.FinishMove(ctx, move.ID, reason, s.now()); errors.Is(err, store.ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		s.auditMoved(ctx, move, source, target, reason)
	}
	return nil
}

// nextOfMove reads where a move is: next is the run to add, and ended says
// that there is none left, or that the move failed for reason. With neither, a
// run is still going.
func (s *Server) nextOfMove(ctx context.Context, move store.DatabaseMove, source, target store.Database) (next *store.DatabaseRun, ended bool, reason string, err error) {
	made, err := s.runIfAny(ctx, move.BackupRunID)
	switch {
	case err != nil:
		return nil, false, "", err
	case made == nil:
		return nil, true, reasonMoveGone, nil // removed with its database while it waited
	case made.FinishedAt == nil:
		return nil, false, "", nil
	case made.Reason != "":
		return nil, true, made.Reason, nil
	case move.Mode == store.MoveFinal && move.SourceMarks == "":
		return nil, true, reasonRunNoResult, nil // nothing to compare with at the end
	}
	add := func(id uuid.UUID, kind string, db store.Database) *store.DatabaseRun {
		return &store.DatabaseRun{ID: id, DatabaseID: db.ID, Kind: kind, Trigger: store.RunByPerson, HostID: db.HostID, CreatedAt: s.now(),
			RequestedBy: move.RequestedBy, Via: move.Via, SourceRunID: &made.ID, SourceAt: &made.CreatedAt}
	}
	restored, err := s.runIfAny(ctx, move.RestoreRunID)
	switch {
	case err != nil:
		return nil, false, "", err
	case restored == nil:
		return add(move.RestoreRunID, store.RunRestore, target), false, "", nil
	case restored.FinishedAt == nil && restored.Step == store.StepSettle:
		// The old database is whole, so its services need not wait until the
		// outcome is found out.
		return nil, true, restored.Reason, nil
	case restored.FinishedAt == nil:
		return nil, false, "", nil
	case restored.Reason != "" || move.Mode == store.MoveRehearsal:
		return nil, true, restored.Reason, nil
	}
	checked, err := s.runIfAny(ctx, move.CheckRunID)
	switch {
	case err != nil:
		return nil, false, "", err
	case checked == nil:
		return add(move.CheckRunID, store.RunCheck, source), false, "", nil
	case checked.FinishedAt == nil:
		return nil, false, "", nil
	case checked.Reason == string(backup.ReasonChanged):
		return nil, true, reasonMoveLateWrite, nil
	}
	return nil, true, checked.Reason, nil
}

// runIfAny is a run, or nil when there is none.
func (s *Server) runIfAny(ctx context.Context, id uuid.UUID) (*store.DatabaseRun, error) {
	run, err := s.Store.GetRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return &run, err
}

// auditMoved records a move's outcome in both projects for the person who
// approved it.
func (s *Server) auditMoved(ctx context.Context, move store.DatabaseMove, source, target store.Database, reason string) {
	result := "succeeded"
	if reason != "" {
		result = "failed"
	}
	for _, row := range moveAudit(audit.ActionDatabaseMoved, move, source, target) {
		row.ActorUserID, row.Via, row.Decision, row.Result = move.RequestedBy, move.Via, audit.DecisionAllowed, &result
		if reason != "" {
			row.Detail["reason"] = reason
		}
		s.Audit.Record(ctx, row)
	}
}

// moveAudit is the rows about a move: one for the target's project and, when
// it is another one, one for the source's.
func moveAudit(action string, move store.DatabaseMove, source, target store.Database) []store.AuditRow {
	var out []store.AuditRow
	for _, db := range []store.Database{target, source} {
		out = append(out, store.AuditRow{ProjectID: idPtr(db.ProjectID), HostID: idPtr(db.HostID), Action: action, Detail: map[string]any{
			"name": db.Name, "mode": move.Mode, "move": move.ID.String(),
			"from_project": source.ProjectSlug, "from": source.Name, "to_project": target.ProjectSlug, "to": target.Name}})
	}
	if source.ProjectID == target.ProjectID {
		return out[:1]
	}
	return out
}

// sameSchemas reports whether two databases back up the same schemas.
func sameSchemas(a, b store.Database) bool {
	return slices.Equal(slices.Sorted(slices.Values(a.Schemas)), slices.Sorted(slices.Values(b.Schemas)))
}
