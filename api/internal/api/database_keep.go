package api

import (
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/schedule"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

const (
	// backupKeepNewest good copies of a live database are never deleted.
	backupKeepNewest = 3
	// backupKeepManual is how long a copy a person or an agent asked for stays.
	backupKeepManual = 30 * 24 * time.Hour
	// backupKeepAfterChange: nothing old goes this long after the secret,
	// host or schemas changed, so a wrong change cannot thin out good copies.
	backupKeepAfterChange = 30 * 24 * time.Hour
	// backupLinkSpare is how long a run's links outlive its limit. A failed
	// run's files go after that, when nothing can write them any more.
	backupLinkSpare = 10 * time.Minute
)

// oldBackups is which of runs (a database's stored runs, newest first) to
// delete now: rule "keep" of docs/spec-database-backup.md.
func oldBackups(db store.Database, runs []store.DatabaseRun, now time.Time) []store.DatabaseRun {
	var out []store.DatabaseRun
	good := 0
	days := map[string]bool{}
	hold := !db.Gone && db.SourceChangedAt != nil && now.Sub(*db.SourceChangedAt) < backupKeepAfterChange
	for _, run := range runs {
		if run.State != store.RunSucceeded {
			if run.StartedAt == nil || now.Sub(*run.StartedAt) > time.Duration(run.LimitSec)*time.Second+2*backupLinkSpare {
				out = append(out, run)
			}
			continue
		}
		good++
		age := now.Sub(run.CreatedAt)
		keep := false
		if run.Trigger == store.RunBySchedule {
			day := run.CreatedAt.UTC().Format(time.DateOnly)
			keep = age <= days24(db.KeepHourlyDays) || (!days[day] && age <= days24(db.KeepDailyDays))
			days[day] = true
		} else {
			keep = age <= backupKeepManual
		}
		if keep || hold || (!db.Gone && good <= backupKeepNewest) {
			continue
		}
		out = append(out, run)
	}
	return out
}

func days24(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

// backupStaleAfter is how old the newest good backup may get before the bell says
// so.
func backupStaleAfter(every string) time.Duration {
	switch every {
	case schedule.Hourly:
		return 3 * time.Hour
	case schedule.Daily:
		return 36 * time.Hour
	default:
		return 9 * 24 * time.Hour
	}
}
