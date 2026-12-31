package limits

import (
	"bytes"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/memstore"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/product-kit/server/settings"
)

const perCall = 63_000 // US$0.063

// approved is the list Joe approved on 2026-12-29 (D2 of the spec) and the
// visitors' amount. A new limit needs its own yes. env and saved are values
// other than the default, in the forms of a variable and of the page.
var approved = []struct {
	key, section, def, least, most string
	env, fromEnv, saved            string
	zero                           bool
	effect                         settings.Effect
}{
	{VisitorDay, "visitor-chats", "5", "", "", "", "", "7.5", true, settings.Elsewhere},
	{AssistantDay, "assistant", "3", "1", "100", "7", "7", "9", false, settings.Now},
	{AssistantPersonDay, "assistant", "0.2", "0.063", "100", "0.35", "0.35", "0.5", false, settings.Now},
	{AssistantPerson30Days, "assistant", "1", "0.063", "1000", "4", "4", "6", false, settings.Now},
	{AssistantPersonMessages, "assistant", "40", "", "10000", "35", "35", "45", true, settings.Now},
	{AssistantPersonChanges, "assistant", "30", "1", "10000", "7", "7", "8", false, settings.Now},
	{AssistantRunning, "assistant", "20", "1", "1000", "8", "8", "9", false, settings.Now},
	{MailHour, "email", "300", "1", "100000", "50", "50", "60", false, settings.Now},
	{MailDay, "email", "100", "100", "100000", "1000", "1000", "2000", false, settings.Now},
	{MailNoticesHour, "email", "60", "1", "100000", "1", "1", "2", false, settings.Now},
	{MailNoticesPersonDay, "email", "20", "1", "1000", "2", "2", "3", false, settings.Now},
	{MailProblemGap, "email", "10m", "1m", "1d", "3", "3m", "2h", false, settings.Now},
	{MailProblemQuiet, "email", "6h", "1h", "7d", "4", "4h", "90m", false, settings.Now},
	{ReportsDay, "reports", "50", "1", "10000", "5", "5", "6", false, settings.Now},
	{ReportsPersonDay, "reports", "10", "1", "1000", "6", "6", "7", false, settings.Now},
	{ReportsPersonDayAdditions, "reports", "10", "1", "1000", "7", "7", "8", false, settings.Now},
	{ReportAdditions, "reports", "5", "1", "1000", "8", "8", "9", false, settings.Now},
	// Approved by Joe on 2026-12-29, 17:42Z.
	{DatabaseManualRuns, "server", "6", "1", "100", "4", "4", "9", false, settings.Now},
	{DatabaseManualKeep, "server", "30d", "1d", "90d", "14", "14d", "45d", false, settings.Now},
	{DeployLinesKeep, "server", "30d", "7d", "365d", "14", "14d", "45d", false, settings.Now},
	{SQLRuns, "server", "60", "1", "1000", "40", "40", "90", false, settings.Now},
	{SQLRequests, "server", "20", "1", "1000", "10", "10", "25", false, settings.Now},
	// Approved by Joe on 2026-12-29 with docs/spec-volume-copy.md.
	{CopyMinutes, "server", "59m", "5m", "59m", "30", "30m", "20m", false, settings.Now},
	{CopyItems, "server", "2000000", "1000", "20000000", "5000", "5000", "9000", false, settings.Now},
	{CopyReserve, "server", "10", "1", "100", "15", "15", "20", false, settings.Now},
	{CopyHeartbeat, "server", "20s", "5s", "1m", "15", "15s", "30s", false, settings.Now},
	// Fixed at a day in the spec, and a setting since its review.
	{CopyRequest, "server", "1d", "1h", "7d", "12", "12h", "36h", false, settings.Now},
	{AgentOrgs, "server", "5", "1", "1000", "2", "2", "7", false, settings.Now},
	{AgentProjects, "server", "30", "1", "1000", "12", "12", "35", false, settings.Now},
	// Approved by Joe on 2026-12-31 with docs/spec-ssh-relay-setup.md.
	{Relays, "server", RelaysMe, "", "", RelaysNobody, RelaysNobody, RelaysOrgOwners, false, settings.Now},
}

type world struct {
	t   *testing.T
	mem *memstore.Mem
	box *seal.Keeper
	env map[string]string
	by  uuid.UUID
}

func newWorld(t *testing.T) *world {
	box, err := seal.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, mem: memstore.New(), box: seal.NewKeeper(box, nil, 0), env: map[string]string{}, by: uuid.New()}
}

func (w *world) start() *settings.Settings {
	w.t.Helper()
	s, err := New(Options{Getenv: func(n string) string { return w.env[n] }, PerCall: perCall, Store: w.mem, Secrets: w.box, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := s.Load(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *world) view(s *settings.Settings, key string) settings.View {
	w.t.Helper()
	views, err := s.Section(w.t.Context(), "")
	if err != nil {
		w.t.Fatal(err)
	}
	for _, v := range views {
		if v.Key == key {
			return v
		}
	}
	w.t.Fatalf("no %s", key)
	return settings.View{}
}

// store puts text in the table as if it had been saved.
func (w *world) store(key, text string) {
	w.t.Helper()
	sealed, err := w.box.Seal(w.t.Context(), seal.ServerSettingAAD(rowName(key)), []byte(text))
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.mem.SaveServerSettings(w.t.Context(), map[string]seal.Sealed{rowName(key): sealed}, w.by, time.Now()); err != nil {
		w.t.Fatal(err)
	}
}

func TestTheApprovedLimits(t *testing.T) {
	w := newWorld(t)
	views, err := w.start().Section(t.Context(), "")
	if err != nil || len(views) != len(approved) {
		t.Fatalf("%d limits, %v", len(views), err)
	}
	for i, a := range approved {
		v := views[i]
		if v.Key != a.key || v.Section != a.section || v.Default != a.def || v.Min != a.least || v.Max != a.most || v.Zero != a.zero || v.Effect != a.effect || v.Order != settings.SavedWins || v.Optional || !v.Editable {
			t.Errorf("%+v, want %+v", v, a)
		}
	}
}

// Saved, then the variable, then the default, and back when the saved one goes.
func TestWhichValueCounts(t *testing.T) {
	for _, a := range approved {
		t.Run(a.key, func(t *testing.T) {
			w := newWorld(t)
			count := func(what, want string, from settings.Source) {
				t.Helper()
				if v := w.view(w.start(), a.key); v.Value != want || v.Source != from || v.InUse != nil {
					t.Errorf("%s: %q from %s, want %q from %s", what, v.Value, v.Source, want, from)
				}
			}
			save := func(value, was *string) {
				t.Helper()
				if _, err := w.start().Save(t.Context(), a.section, w.by.String(), []settings.Change{{Key: a.key, Value: value, Was: was}}); err != nil {
					t.Fatal(err)
				}
			}
			count("nothing set", a.def, settings.FromDefault)
			next, from := a.def, settings.FromDefault
			if a.env != "" {
				w.env[strings.ToUpper(a.key)] = " " + a.env + " "
				next, from = a.fromEnv, settings.FromServer
				count("the variable", next, from)
			}
			save(&a.saved, nil)
			count("saved", a.saved, settings.FromSaved)
			save(nil, &a.saved)
			count("removed", next, from)

			// What can't be used falls back, and never means no limit.
			for _, bad := range []string{"none", "-1", "", "99999999999", "many"} {
				w.store(a.key, bad)
				count("saved as "+bad, next, from)
				if v := w.view(w.start(), a.key); v.Problem != settings.ProblemInvalid {
					t.Errorf("%q: problem %q", bad, v.Problem)
				}
			}
			if !a.zero {
				w.store(a.key, "0")
				count("saved as 0", next, from)
			}
			if err := w.mem.SaveServerSettings(t.Context(), map[string]seal.Sealed{rowName(a.key): seal.Joined(bytes.Repeat([]byte{1}, 40), seal.KeyVersion)}, w.by, time.Now()); err != nil {
				t.Fatal(err)
			}
			count("sealed with another key", next, from)
		})
	}
}

// A part that keeps a copy hears every value: the first read, a save and one
// that takes the value back.
func TestOnChangeHearsEachValue(t *testing.T) {
	w := newWorld(t)
	var got []int
	s, err := New(Options{Getenv: func(string) string { return "" }, PerCall: perCall, Store: w.mem, Secrets: w.box, Log: slog.New(slog.DiscardHandler),
		OnChange: func(v settings.Values) { got = append(got, Count(v, AssistantRunning)) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	nine := "9"
	for _, c := range []settings.Change{{Key: AssistantRunning, Value: &nine}, {Key: AssistantRunning, Was: &nine}} {
		if _, err := s.Save(t.Context(), "assistant", w.by.String(), []settings.Change{c}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(got, []int{20, 9, 20}) {
		t.Errorf("heard %v", got)
	}
}

func TestVariablesOutOfRange(t *testing.T) {
	for name, values := range map[string][]string{
		"BOT_ASSISTANT_DAY_BUDGET_USD":          {"0", "101", "many"},
		"BOT_ASSISTANT_PERSON_DAY_USD":          {"0", "0.01", "-1"},
		"BOT_ASSISTANT_PERSON_30_DAYS_USD":      {"0", "0.01"},
		"BOT_ASSISTANT_PERSON_DAY_MESSAGES":     {"-1", "10001"},
		"BOT_ASSISTANT_PERSON_DAY_CHANGES":      {"0", "10001"},
		"BOT_ASSISTANT_RUNNING":                 {"0", "1001"},
		"BOT_API_MAIL_HOURLY_CAP":               {"0", "100001", "1.5"},
		"BOT_API_MAIL_DAILY_CAP":                {"99", "100001"},
		"BOT_API_MAIL_NOTICES_HOUR":             {"0", "100001"},
		"BOT_API_MAIL_NOTICES_PERSON_DAY":       {"0", "1001"},
		"BOT_API_MAIL_PROBLEM_GAP_MINUTES":      {"0", "1441", "10m"},
		"BOT_API_MAIL_PROBLEM_QUIET_HOURS":      {"0", "169"},
		"BOT_FEEDBACK_DAY_REPORTS":              {"0", "10001"},
		"BOT_FEEDBACK_PERSON_DAY_REPORTS":       {"0", "1001"},
		"BOT_FEEDBACK_PERSON_DAY_ADDITIONS":     {"0", "1001"},
		"BOT_FEEDBACK_REPORT_ADDITIONS":         {"0", "1001"},
		"BOT_API_DATABASE_MANUAL_RUNS_HOUR":     {"0", "101"},
		"BOT_API_DATABASE_MANUAL_KEEP_DAYS":     {"0", "91", "30d"},
		"BOT_API_DEPLOY_LINES_KEEP_DAYS":        {"6", "366", "30d"},
		"BOT_API_SQL_RUNS_HOUR":                 {"0", "1001"},
		"BOT_API_SQL_REQUESTS_HOUR":             {"0", "1001"},
		"BOT_API_VOLUME_COPY_MINUTES":           {"4", "60", "30m"},
		"BOT_API_VOLUME_COPY_ITEMS":             {"999", "100000001"},
		"BOT_API_VOLUME_COPY_RESERVE_PERCENT":   {"0", "101"},
		"BOT_API_VOLUME_COPY_HEARTBEAT_SECONDS": {"4", "61"},
		"BOT_API_VOLUME_COPY_REQUEST_HOURS":     {"0", "169"},
		"BOT_API_AGENT_ORGS_DAY":                {"0", "1001"},
		"BOT_API_AGENT_PROJECTS_HOUR":           {"0", "1001"},
		"BOT_RELAY_OWNERS":                      {"0", "everyone", "Nobody"},
	} {
		for _, v := range values {
			_, err := New(Options{Getenv: func(n string) string { return map[string]string{name: v}[n] }, PerCall: perCall, Store: memstore.New(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%s: %v", name, v, err)
			}
		}
	}
}

// The largest amounts for one person are new with the page: a variable above one
// goes on working, and the page can go up to it.
func TestVariableAboveTheNewMost(t *testing.T) {
	w := newWorld(t)
	w.env["BOT_ASSISTANT_PERSON_DAY_USD"], w.env["BOT_ASSISTANT_PERSON_30_DAYS_USD"] = "250", "5000"
	s := w.start()
	if v := s.Values(); USD(v, AssistantPersonDay) != 250*usd || USD(v, AssistantPerson30Days) != 5000*usd {
		t.Fatal("the variables do not count")
	}
	if v := w.view(s, AssistantPersonDay); v.Max != "250" {
		t.Fatalf("%+v", v)
	}
}

func TestValuesInTheirUnits(t *testing.T) {
	w := newWorld(t)
	w.env["BOT_API_MAIL_PROBLEM_GAP_MINUTES"], w.env["BOT_API_MAIL_PROBLEM_QUIET_HOURS"] = "90", "24"
	v := w.start().Values()
	if Length(v, MailProblemGap) != 90*time.Minute || Length(v, MailProblemQuiet) != 24*time.Hour || Length(v, DatabaseManualKeep) != 30*24*time.Hour || Count(v, MailDay) != 100 || USD(v, AssistantPersonDay) != 200_000 {
		t.Fatal("wrong units")
	}
}

func TestRaises(t *testing.T) {
	for _, c := range []struct {
		key      string
		kind     settings.Kind
		from, to string
		want     bool
	}{
		{AssistantDay, settings.USD, "3", "12.5", true},
		{AssistantDay, settings.USD, "10", "9.5", false}, // by size, not by text
		{AssistantDay, settings.USD, "3", "3", false},
		{MailDay, settings.Count, "900", "1000", true},
		{MailDay, settings.Count, "1000", "900", false},
		{AssistantPersonMessages, settings.Count, "40", "0", true}, // no limit
		{AssistantPersonMessages, settings.Count, "0", "10000", false},
		{VisitorDay, settings.USD, "5", "0", false}, // rest
		{VisitorDay, settings.USD, "0", "5", true},
		{DatabaseManualKeep, settings.Duration, "30d", "45d", true},
		{DatabaseManualKeep, settings.Duration, "36h", "2d", true}, // by length, not by number
		{DatabaseManualKeep, settings.Duration, "30d", "14d", false},
		{DeployLinesKeep, settings.Duration, "30d", "45d", true},
		{DeployLinesKeep, settings.Duration, "30d", "14d", false},
		{SQLRuns, settings.Count, "60", "90", true},
		{CopyMinutes, settings.Duration, "30m", "59m", true},
		{CopyReserve, settings.Count, "10", "5", true}, // less stays free
		{CopyReserve, settings.Count, "10", "20", false},
		{CopyHeartbeat, settings.Duration, "20s", "30s", false},
		{MailProblemGap, settings.Duration, "10m", "1h", false},
		{MailProblemGap, settings.Duration, "10m", "1m", false},
	} {
		if got := Raises(c.key, c.kind, c.from, c.to); got != c.want {
			t.Errorf("%s from %s to %s: %v", c.key, c.from, c.to, got)
		}
	}
}
