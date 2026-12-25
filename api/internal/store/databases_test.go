package store

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestMergedSourceChanged: only a change that can lead to another database, or
// to other data in it, counts as one of the source.
func TestMergedSourceChanged(t *testing.T) {
	at := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	old := Database{ID: uuid.New(), DatabaseSettings: DatabaseSettings{HostID: uuid.New(), URLSet: "db", URLKey: "URL",
		Network: DatabaseNetworkProject, Networks: []string{"a"}, Schemas: []string{"app"}, KeepDailyDays: 31, Test: TestWeekly}}
	for name, c := range map[string]struct {
		edit func(s *DatabaseSettings)
		want bool
	}{
		"nothing":         {func(s *DatabaseSettings) {}, false},
		"keep and test":   {func(s *DatabaseSettings) { s.KeepDailyDays, s.Test = 60, TestOff }, false},
		"host":            {func(s *DatabaseSettings) { s.HostID = uuid.New() }, true},
		"secret":          {func(s *DatabaseSettings) { s.URLKey = "OTHER" }, true},
		"schemas":         {func(s *DatabaseSettings) { s.Schemas = []string{"app", "b"} }, true},
		"network":         {func(s *DatabaseSettings) { s.Network, s.Networks = DatabaseNetworkHost, nil }, true},
		"shared networks": {func(s *DatabaseSettings) { s.Networks = []string{"b"} }, true},
	} {
		in := Database{DatabaseSettings: old.DatabaseSettings, UpdatedAt: at}
		c.edit(&in.DatabaseSettings)
		got := in.Merged(&old).SourceChangedAt
		if (got != nil) != c.want || (got != nil && !got.Equal(at)) {
			t.Errorf("%s: %v", name, got)
		}
	}
}
