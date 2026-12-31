// Package limits is the list of the server's limits that its owner may change
// on the Server settings page (api-v1 v1.142, docs/spec-settings-sections.md).
// Product Kit's settings package reads, checks and saves them by this list: a
// value saved on the page counts first, then the environment variable, then the
// default.
package limits

import (
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/more-than-code/bot-control-plane/api/internal/config"
	"github.com/more-than-code/bot-control-plane/api/internal/seal"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
	"github.com/more-than-code/bot-control-plane/support"
	"github.com/more-than-code/product-kit/server/settings"
	"github.com/more-than-code/product-kit/server/usage/price"
)

// The limits, each by its variable's name in small letters. A key also names the
// saved row (rowName): never change one.
const (
	// VisitorDay is what the visitors' chats may cost in a day. The demo server
	// asks for it, so it has no variable here.
	VisitorDay = "visitor_chats_day_usd"

	AssistantDay            = "bot_assistant_day_budget_usd"
	AssistantPersonDay      = "bot_assistant_person_day_usd"
	AssistantPerson30Days   = "bot_assistant_person_30_days_usd"
	AssistantPersonMessages = "bot_assistant_person_day_messages"
	AssistantPersonChanges  = "bot_assistant_person_day_changes"
	AssistantRunning        = "bot_assistant_running"

	MailHour             = "bot_api_mail_hourly_cap"
	MailDay              = "bot_api_mail_daily_cap"
	MailNoticesHour      = "bot_api_mail_notices_hour"
	MailNoticesPersonDay = "bot_api_mail_notices_person_day"
	MailProblemGap       = "bot_api_mail_problem_gap_minutes"
	MailProblemQuiet     = "bot_api_mail_problem_quiet_hours"

	ReportsDay                = "bot_feedback_day_reports"
	ReportsPersonDay          = "bot_feedback_person_day_reports"
	ReportsPersonDayAdditions = "bot_feedback_person_day_additions"
	ReportAdditions           = "bot_feedback_report_additions"

	DatabaseManualRuns = "bot_api_database_manual_runs_hour"
	DatabaseManualKeep = "bot_api_database_manual_keep_days"
	DeployLinesKeep    = "bot_api_deploy_lines_keep_days"
	SQLRuns            = "bot_api_sql_runs_hour"
	SQLRequests        = "bot_api_sql_requests_hour"
	CopyMinutes        = "bot_api_volume_copy_minutes"
	CopyItems          = "bot_api_volume_copy_items"
	CopyReserve        = "bot_api_volume_copy_reserve_percent"
	CopyHeartbeat      = "bot_api_volume_copy_heartbeat_seconds"
	CopyRequest        = "bot_api_volume_copy_request_hours"
	AgentOrgs          = "bot_api_agent_orgs_day"
	AgentProjects      = "bot_api_agent_projects_hour"

	// Relays says who may have an SSH relay (api-v1 v1.156).
	Relays = "bot_relay_owners"
)

// The values of Relays, from the least to the most that it lets through.
const (
	RelaysNobody    = "nobody"       // every relay's connection is closed, and none gets in
	RelaysMe        = "server_owner" // a first setup only by the owner of the server; relays that exist go on
	RelaysOrgOwners = "org_owners"   // by the owner of any organization, for that one
)

var relayChoices = []string{RelaysNobody, RelaysMe, RelaysOrgOwners}

const usd = 1_000_000 // micro-USD

func envName(key string) string { return strings.ToUpper(key) }

// units are the variables that hold a plain number of a unit.
var units = map[string]string{envName(MailProblemGap): "m", envName(MailProblemQuiet): "h", envName(DatabaseManualKeep): "d", envName(DeployLinesKeep): "d",
	envName(CopyMinutes): "m", envName(CopyHeartbeat): "s", envName(CopyRequest): "h"}

// list is every limit. The least and most of each are guards on what one Save
// can do and stay in code (D2 of the spec); the values between them are the
// owner's. perCall is Options.PerCall.
func list(perCall int64, getenv func(string) string) []settings.Setting {
	money := func(key, def string, least, most int64) settings.Setting {
		return settings.Setting{Key: key, Section: config.SectionAssistant, Kind: settings.USD, Env: envName(key), Default: def, Min: least, Max: most}
	}
	// One person's largest amounts are new with the page: a variable above one
	// goes on working, and is then the largest itself.
	most := func(key string, page int64) int64 {
		if n, err := price.ParseUSD(strings.TrimSpace(getenv(envName(key)))); err == nil {
			return max(page, n)
		}
		return page
	}
	count := func(key, section, def string, least, most int64) settings.Setting {
		return settings.Setting{Key: key, Section: section, Kind: settings.Count, Env: envName(key), Default: def, Min: least, Max: most}
	}
	length := func(key, section, def string, least, most time.Duration) settings.Setting {
		return settings.Setting{Key: key, Section: section, Kind: settings.Duration, Env: envName(key), Default: def,
			Min: int64(least / time.Second), Max: int64(most / time.Second)}
	}
	messages := count(AssistantPersonMessages, config.SectionAssistant, "40", 0, 10_000)
	messages.Zero = true // only the cost counts
	return []settings.Setting{
		// 0 lets the chats rest.
		{Key: VisitorDay, Section: config.SectionVisitorChats, Kind: settings.USD, Default: support.VisitorChatsDayUSD, Zero: true, Effect: settings.Elsewhere},

		// A third of the day is kept for people with a project (assistantRules), so
		// one answer must fit in the rest.
		money(AssistantDay, "3", max(1*usd, perCall*3/2+1), 100*usd),
		money(AssistantPersonDay, "0.2", perCall, most(AssistantPersonDay, 100*usd)),
		money(AssistantPerson30Days, "1", perCall, most(AssistantPerson30Days, 1000*usd)),
		messages,
		count(AssistantPersonChanges, config.SectionAssistant, "30", 1, 10_000),
		count(AssistantRunning, config.SectionAssistant, "20", 1, 1000),

		count(MailHour, config.SectionEmail, "300", 1, 100_000),
		count(MailDay, config.SectionEmail, "100", 100, 100_000),
		count(MailNoticesHour, config.SectionEmail, "60", 1, 100_000),
		count(MailNoticesPersonDay, config.SectionEmail, "20", 1, 1000),
		length(MailProblemGap, config.SectionEmail, "10m", time.Minute, 24*time.Hour),
		length(MailProblemQuiet, config.SectionEmail, "6h", time.Hour, 168*time.Hour), // under store.ProblemEmailKeep, which remembers the last email

		count(ReportsDay, config.SectionReports, "50", 1, 10_000),
		count(ReportsPersonDay, config.SectionReports, "10", 1, 1000),
		count(ReportsPersonDayAdditions, config.SectionReports, "10", 1, 1000),
		count(ReportAdditions, config.SectionReports, "5", 1, 1000),

		count(DatabaseManualRuns, config.SectionServer, "6", 1, 100),
		// As long as a scheduled copy may stay.
		length(DatabaseManualKeep, config.SectionServer, "30d", 24*time.Hour, store.KeepDailyDaysMax*24*time.Hour),
		// The range a project's own limit has.
		length(DeployLinesKeep, config.SectionServer, "30d", store.LogDaysMin*24*time.Hour, store.LogDaysMax*24*time.Hour),
		count(SQLRuns, config.SectionServer, "60", 1, 1000),
		count(SQLRequests, config.SectionServer, "20", 1, 1000),
		// The agent ends every job after an hour, and the container needs a spare
		// in it to end by itself.
		length(CopyMinutes, config.SectionServer, "59m", 5*time.Minute, 59*time.Minute),
		// Each item takes memory on both hosts (volumecopy.Memory).
		count(CopyItems, config.SectionServer, "2000000", 1000, 20_000_000),
		count(CopyReserve, config.SectionServer, "10", 1, 100),
		// What stands between the two servers may cut a connection that is
		// quiet for longer.
		length(CopyHeartbeat, config.SectionServer, "20s", 5*time.Second, time.Minute),
		length(CopyRequest, config.SectionServer, "24h", time.Hour, 168*time.Hour),
		count(AgentOrgs, config.SectionServer, "5", 1, 1000),
		count(AgentProjects, config.SectionServer, "30", 1, 1000),
		{Key: Relays, Section: config.SectionServer, Kind: settings.Choice, Env: envName(Relays), Default: RelaysMe, Choices: relayChoices},
	}
}

// Options are New's inputs.
type Options struct {
	Getenv func(string) string
	// PerCall is what one answer of the assistant may cost, in micro-USD, or 0
	// on a server without the assistant.
	PerCall int64
	Store   store.ServerSettingStore
	// Secrets seals what is saved. Without it nothing can be saved, and what is
	// saved can't be read.
	Secrets *seal.Keeper
	// OnChange hears each change of the values in use, for a part that keeps a
	// copy of its limits. Optional.
	OnChange func(settings.Values)
	Log      *slog.Logger
	Now      func() time.Time
}

// New reads the variables. Its error names a variable and never its value: stop
// the start on it, and on an error of the first Load, since the variables and
// the defaults may allow more than what the owner saved.
func New(o Options) (*settings.Settings, error) {
	var changed func(settings.Values, []string)
	if o.OnChange != nil {
		changed = func(v settings.Values, _ []string) { o.OnChange(v) }
	}
	return settings.New(settings.Config{
		Settings: list(o.PerCall, o.Getenv),
		Store:    SavedIn(o.Store, o.Secrets),
		Getenv: func(name string) string {
			v := strings.TrimSpace(o.Getenv(name))
			if v != "" {
				v += units[name]
			}
			return v
		},
		OnChange: changed, Logger: o.Log, Now: o.Now,
	})
}

// Defaults are the values of a server that sets none.
var Defaults = sync.OnceValue(func() settings.Values {
	s, err := New(Options{Getenv: func(string) string { return "" }})
	if err != nil {
		panic(err) // a mistake in the list, which its test finds
	}
	return s.Values()
})

// Count is a limit that is a whole number.
func Count(v settings.Values, key string) int {
	n, _ := v.Count(key)
	return int(n)
}

// USD is a limit in micro-USD.
func USD(v settings.Values, key string) int64 {
	n, _ := v.USD(key)
	return n
}

// Length is a limit that is a length of time.
func Length(v settings.Values, key string) time.Duration {
	d, _ := v.Duration(key)
	return d
}

// LengthParts are the number and the unit of a length of time as the settings
// write it, such as "30d": s, m, h or d.
func LengthParts(value string) (n int64, unit string) {
	number := strings.TrimRight(value, "smhd")
	n, _ = strconv.ParseInt(number, 10, 64)
	return n, value[len(number):]
}

// Unlimited says whether value lifts the limit: 0 messages is no limit on them,
// only the cost counts. For the visitors' chats 0 lets them rest.
func Unlimited(key, value string) bool { return key == AssistantPersonMessages && value == "0" }

// Raises says whether a change from one value to another lets more through: a
// larger amount or count, as the page marks it, no limit in place of one, or
// more people. A
// length of time is a wait and not a limit, except how long copies stay and how
// long a copy of a volume may take. A larger reserve lets less through.
func Raises(key string, kind settings.Kind, from, to string) bool {
	if kind == settings.Choice {
		return slices.Index(relayChoices, to) > slices.Index(relayChoices, from)
	}
	size := func(value string) int64 {
		if Unlimited(key, value) {
			return math.MaxInt64
		}
		if kind == settings.USD {
			n, _ := price.ParseUSD(value)
			return n
		}
		if kind == settings.Duration {
			n, unit := LengthParts(value)
			return n * map[string]int64{"s": 1, "m": 60, "h": 3600, "d": 86400}[unit]
		}
		n, _ := strconv.ParseInt(value, 10, 64)
		return n
	}
	if key == CopyReserve {
		from, to = to, from
	}
	return (kind != settings.Duration || key == DatabaseManualKeep || key == DeployLinesKeep || key == CopyMinutes) && size(to) > size(from)
}
