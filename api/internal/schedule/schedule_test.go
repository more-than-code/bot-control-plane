package schedule

import (
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestValid(t *testing.T) {
	for _, tc := range []struct {
		rule Rule
		ok   bool
	}{
		{Rule{Every: Off}, true},
		{Rule{Every: Hourly}, true},
		{Rule{Every: Daily, At: 1439}, true},
		{Rule{Every: Weekly, At: 0, Day: 6}, true},
		{Rule{}, false},
		{Rule{Every: "monthly"}, false},
		{Rule{Every: Hourly, At: 5}, false},
		{Rule{Every: Daily, At: 1440}, false},
		{Rule{Every: Daily, At: -1}, false},
		{Rule{Every: Daily, Day: 1}, false},
		{Rule{Every: Weekly, Day: 7}, false},
		{Rule{Every: Weekly, Day: -1}, false},
	} {
		if got := tc.rule.Valid(); got != tc.ok {
			t.Errorf("%+v: %v", tc.rule, got)
		}
	}
}

func TestNextDailyAndWeekly(t *testing.T) {
	// 2026-12-25 is a Friday (5).
	for _, tc := range []struct {
		name  string
		rule  Rule
		after string
		want  string
	}{
		{"later today", Rule{Every: Daily, At: 180}, "2026-12-25T02:59:59Z", "2026-12-25T03:00:00Z"},
		{"exactly now is tomorrow", Rule{Every: Daily, At: 180}, "2026-12-25T03:00:00Z", "2026-12-26T03:00:00Z"},
		{"over the year", Rule{Every: Daily, At: 0}, "2026-12-31T00:00:01Z", "2027-01-01T00:00:00Z"},
		{"another zone is read as UTC", Rule{Every: Daily, At: 180}, "2026-12-25T15:00:00+13:00", "2026-12-25T03:00:00Z"},
		{"weekly later this week", Rule{Every: Weekly, At: 60, Day: 6}, "2026-12-25T05:00:00Z", "2026-12-26T01:00:00Z"},
		{"weekly earlier this week", Rule{Every: Weekly, At: 60, Day: 0}, "2026-12-25T05:00:00Z", "2026-12-27T01:00:00Z"},
		{"weekly same day, passed", Rule{Every: Weekly, At: 60, Day: 5}, "2026-12-25T05:00:00Z", "2027-01-01T01:00:00Z"},
	} {
		if got := tc.rule.Next(at(tc.after), "x"); !got.Equal(at(tc.want)) {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	if !(Rule{Every: Off}).Next(at("2026-12-25T02:00:00Z"), "x").IsZero() {
		t.Error("off has a next time")
	}
}

func TestNextHourlySpreadsKeys(t *testing.T) {
	r := Rule{Every: Hourly}
	minutes := map[int]bool{}
	for _, key := range []string{"a", "b", "c", "d", "e", "f"} {
		now := at("2026-12-25T02:17:30Z")
		first := r.Next(now, key)
		if !first.After(now) || first.Sub(now) > time.Hour {
			t.Fatalf("%s: %s", key, first)
		}
		if second := r.Next(first, key); second.Sub(first) != time.Hour {
			t.Fatalf("%s: %s then %s", key, first, second)
		}
		minutes[first.Minute()] = true
	}
	if len(minutes) < 3 {
		t.Fatalf("keys are not spread: %v", minutes)
	}
}
