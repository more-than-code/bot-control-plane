// Package config loads the API settings from the environment.
package config

import (
	"fmt"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/more-than-code/product-kit/server/clientip"
	"github.com/more-than-code/product-kit/server/usage/price"

	"github.com/more-than-code/bot-control-plane/api/internal/agentversion"
)

// Config is the process configuration. Secrets come from the environment
// and are never logged.
type Config struct {
	Listen             string
	DatabaseURL        string
	MigrateDatabaseURL string
	// OrgMappingFile is BOT_API_ORG_MAPPING_FILE, read only with --migrate:
	// the org mapping for migration 0015 (spec-organizations §4.1).
	OrgMappingFile        string
	GoogleClientID        string
	GoogleClientSecret    string
	GoogleIssuer          string
	OAuthRedirectURIs     []string
	DeviceVerificationURI string
	AgentWSURL            string
	PublicOrigin          string
	TrustedProxy          string
	MCPResource           string
	// ProjectViewClients is BOT_API_PROJECT_VIEW_CLIENTS: the ids of the OAuth
	// clients that may ask for a view-only token of one project (oauth-v1
	// v1.7), separated by commas. Empty means none.
	ProjectViewClients  []string
	ConsoleOrigin       string
	MCPClientSecretFile string
	// SecretsKeyFile is optional. Empty means env-set and registry writes
	// that need the key are unavailable. The file contents are not stored here.
	SecretsKeyFile string
	// RegistryAllowPrivate is BOT_API_REGISTRY_ALLOW_PRIVATE=1 (dev only). It
	// lifts only the address and port checks on registry tag and digest lookups.
	RegistryAllowPrivate bool
	// GitHubClientID and GitHubClientSecretFile are the Connect GitHub OAuth
	// App (api-v1 v1.29 item 1). Without both, Connect GitHub is unavailable.
	GitHubClientID         string
	GitHubClientSecretFile string
	// GitHubSignInID, GitHubSignInSecret and GitHubSignInSecretFile are the
	// OAuth app of GitHub sign-in (BOT_API_GITHUB_SIGNIN_CLIENT_ID, ..._SECRET
	// and ..._SECRET_FILE; api-v1 v1.97), another one than Connect GitHub's.
	GitHubSignInID         string
	GitHubSignInSecret     string
	GitHubSignInSecretFile string
	// LatestAgentVersion is BOT_API_LATEST_AGENT_VERSION: the newest
	// bot-agent release (X.Y.Z), or empty for no update hint (api-v1 v1.34).
	LatestAgentVersion string
	// AgentReleaseCheckOff is BOT_API_AGENT_RELEASE_CHECK=off (api-v1
	// v1.62): no GitHub release check and no webhook route.
	AgentReleaseCheckOff bool
	// AgentReleaseWebhookSecret and AgentReleaseWebhookSecretFile are
	// BOT_API_AGENT_RELEASE_WEBHOOK_SECRET and its _FILE form (v1.62).
	AgentReleaseWebhookSecret     string
	AgentReleaseWebhookSecretFile string
	// EdgeTLSIssuer is BOT_API_EDGE_TLS_ISSUER: "" (ACME) or "internal"
	// (Caddy's internal CA, for dev and test hosts that the internet cannot
	// reach on 80 and 443; api-v1 v1.35 acceptance 3).
	EdgeTLSIssuer string
	// AccountsAdoptionApproved is BOT_API_ACCOUNTS_ADOPTION=approved: the
	// operator has seen who the first start with api-v1 v1.126 moves
	// (docs/spec-personal-spaces.md). It is not needed again after that start.
	AccountsAdoptionApproved bool
	// ProblemsOff is BOT_API_PROBLEMS=off: the problem detectors (sweep and
	// hooks) do not run and the problem routes answer empty lists (api-v1
	// v1.41 item 6). Empty or on runs them.
	ProblemsOff bool
	// ServerHost is BOT_API_SERVER_HOST: the id of the host that serves
	// this Deploybot; the owners and admins of its org get the
	// metrics_retention problem (api-v1 v1.58). Nil leaves that check off.
	ServerHost uuid.UUID
	// GitHubRefreshOff is BOT_API_GITHUB_REFRESH=off: Connect GitHub tokens
	// are not refreshed, on use or hourly; stored material is kept (api-v1
	// v1.43 item 4). Empty or on refreshes.
	GitHubRefreshOff bool
	// SecretsKey, MCPClientSecret and GitHubClientSecret are the env-value
	// forms BOT_SECRETS_KEY, BOT_API_MCP_CLIENT_SECRET and
	// BOT_API_GITHUB_CLIENT_SECRET of the three *_FILE settings (api-v1
	// v1.50 item 2, for containers). At most one form of each is set. They
	// are checked like the files by the Load* readers and never logged.
	SecretsKey         string
	MCPClientSecret    string
	GitHubClientSecret string
	// ConsoleEmbed is BOT_API_CONSOLE_EMBED=on (api-v1 v1.65): the API
	// serves the embedded console on the BOT_API_CONSOLE_ORIGIN host, with
	// cookie sessions on /v1 there. Empty or off leaves it off.
	ConsoleEmbed bool
	// EnrollApprovalOff is BOT_API_ENROLL_APPROVAL=off (api-v1 v1.70): no
	// enrol by approval; join tokens still work. Empty or on leaves it on
	// when BOT_API_CONSOLE_ORIGIN is set (the approval page lives there).
	EnrollApprovalOff bool
	// EnrollRequestTTL is BOT_API_ENROLL_REQUEST_TTL in minutes, 5 to 60
	// (default 15): how long an enrol request waits for approval.
	EnrollRequestTTL time.Duration
	// Email sign-in (api-v1 v1.84): the Resend key and the limiter salt, each
	// as a value or a file, and the sender. With none of the three it is off.
	ResendAPIKey     string
	ResendAPIKeyFile string
	AccountSalt      string
	AccountSaltFile  string
	MailFrom         string
	MailReplyTo      string
	// MailHourlyCap is BOT_API_MAIL_HOURLY_CAP, 0 when unset (the default).
	MailHourlyCap int
	// MailDailyCap is BOT_API_MAIL_DAILY_CAP, 0 when unset (the default).
	MailDailyCap int
	// The emails about host problems and, counted apart, those about protected
	// projects: BOT_API_MAIL_NOTICES_HOUR for the whole server and
	// BOT_API_MAIL_NOTICES_PERSON_DAY for one person. A person gets one about
	// host problems at most every BOT_API_MAIL_PROBLEM_GAP_MINUTES, and none
	// about a problem that comes back within BOT_API_MAIL_PROBLEM_QUIET_HOURS.
	MailNoticesHour      int
	MailNoticesPersonDay int
	MailProblemGap       int // minutes
	MailProblemQuiet     int // hours
	// Reports about Deploybot in 24 hours: BOT_FEEDBACK_DAY_REPORTS for the
	// whole server, BOT_FEEDBACK_PERSON_DAY_REPORTS and
	// BOT_FEEDBACK_PERSON_DAY_ADDITIONS for one person. One report takes
	// BOT_FEEDBACK_REPORT_ADDITIONS.
	FeedbackDayReports         int
	FeedbackPersonDayReports   int
	FeedbackPersonDayAdditions int
	FeedbackReportAdditions    int
	// The check that a person is there on a busy day (api-v1 v1.107): the site
	// and secret key of a Cloudflare Turnstile widget. With neither it is off.
	TurnstileSiteKey       string
	TurnstileSecretKey     string
	TurnstileSecretKeyFile string
	// FeedbackURL is BOT_FEEDBACK_URL: the Defect Drainer server that takes
	// the reports people send about Deploybot (api-v1 v1.115). Empty turns
	// reports off. SealKey and SealKeyFile are BOT_SEAL_KEY and its _FILE
	// form: what seals the token of that connection in the database.
	FeedbackURL string
	SealKey     string
	SealKeyFile string
	// The support agent (api-v1 v1.116): BOT_ASSISTANT_API_KEY or its _FILE
	// form turns it on. AssistantModel is BOT_ASSISTANT_MODEL and
	// AssistantDayBudget is BOT_ASSISTANT_DAY_BUDGET_USD, the most it may cost
	// this server in 24 hours, in whole US dollars. AssistantTrialOff is
	// BOT_ASSISTANT_TRIAL=off: until then only the server's owner has the agent.
	// AssistantActions is BOT_ASSISTANT_ACTIONS (api-v1 v1.124): who the agent
	// may prepare changes for, off, owner or on. Empty leaves it to the value
	// saved in the console, which the API reads as it is needed.
	AssistantAPIKey     string
	AssistantAPIKeyFile string
	AssistantModel      string
	AssistantDayBudget  int
	// What one person may use of the agent: BOT_ASSISTANT_PERSON_DAY_MESSAGES
	// (0 is no count, the cost alone limits), BOT_ASSISTANT_PERSON_DAY_CHANGES,
	// BOT_ASSISTANT_PERSON_DAY_USD and BOT_ASSISTANT_PERSON_30_DAYS_USD, the
	// last two in micro-USD. AssistantRunning is BOT_ASSISTANT_RUNNING, the
	// answers at once over all people.
	AssistantPersonMessages int
	AssistantPersonChanges  int
	AssistantPersonDay      int64
	AssistantPerson30Days   int64
	AssistantRunning        int
	AssistantActions        string
	AssistantTrialOff       bool
	// Where the small copies of the pictures in reports are kept (api-v1
	// v1.136, files.go): a Supabase project's id and publishable key, and an
	// account of it (BOT_FILES_PASSWORD or its _FILE form). The space they may
	// take is in megabytes, for a person and for the whole server.
	FilesProject       string
	FilesKey           string
	FilesEmail         string
	FilesPassword      string
	FilesPasswordFile  string
	PictureSpacePerson int
	// What the sessions over an SSH relay may use (relay.go).
	RelaySessionMinutes, RelayRequestMinutes, RelayPersonRequests, RelaySessionCommands, RelayLogDays int
	PictureSpaceAll                                                                                   int
}

// The defaults of the emails' and the reports' limits.
const (
	DefaultMailNoticesHour      = 60
	DefaultMailNoticesPersonDay = 20
	DefaultMailProblemGap       = 10 // minutes
	DefaultMailProblemQuiet     = 6  // hours

	DefaultFeedbackDayReports         = 50
	DefaultFeedbackPersonDayReports   = 10
	DefaultFeedbackPersonDayAdditions = 10
	DefaultFeedbackReportAdditions    = 5
)

// The support agent's defaults (docs/spec-support-agent.md, D15 and D16).
const (
	DefaultAssistantModel     = "claude-haiku-5-5"
	DefaultAssistantDayBudget = 3

	DefaultAssistantPersonMessages = 40
	DefaultAssistantPersonChanges  = 30
	DefaultAssistantPersonDay      = 200_000 // micro-USD
	DefaultAssistantPerson30Days   = 1_000_000
	DefaultAssistantRunning        = 20
)

// AssistantConfigured says whether the support agent has a model key.
func (c Config) AssistantConfigured() bool {
	return c.AssistantAPIKey != "" || c.AssistantAPIKeyFile != ""
}

const defaultIssuer = "https://accounts.google.com"

// EdgeIssuerInternal is the one non-empty BOT_API_EDGE_TLS_ISSUER value.
const EdgeIssuerInternal = "internal"

// FromEnv reads configuration. migrateOnly skips the fields a normal
// server needs and requires only BOT_API_MIGRATE_DATABASE_URL.
func FromEnv(getenv func(string) string, migrateOnly bool) (Config, error) {
	cfg := Config{
		Listen:                        strings.TrimSpace(getenv("BOT_API_LISTEN")),
		DatabaseURL:                   strings.TrimSpace(getenv("DATABASE_URL")),
		MigrateDatabaseURL:            strings.TrimSpace(getenv("BOT_API_MIGRATE_DATABASE_URL")),
		OrgMappingFile:                strings.TrimSpace(getenv("BOT_API_ORG_MAPPING_FILE")),
		GoogleClientID:                strings.TrimSpace(getenv("BOT_API_GOOGLE_CLIENT_ID")),
		GoogleClientSecret:            strings.TrimSpace(getenv("BOT_API_GOOGLE_CLIENT_SECRET")),
		GoogleIssuer:                  strings.TrimSpace(getenv("BOT_API_GOOGLE_ISSUER")),
		DeviceVerificationURI:         strings.TrimSpace(getenv("BOT_API_DEVICE_VERIFICATION_URI")),
		AgentWSURL:                    strings.TrimSpace(getenv("BOT_API_AGENT_WS_URL")),
		PublicOrigin:                  strings.TrimSpace(getenv("BOT_API_PUBLIC_ORIGIN")),
		TrustedProxy:                  strings.TrimSpace(getenv("BOT_API_TRUSTED_PROXY")),
		MCPResource:                   strings.TrimSpace(getenv("BOT_API_MCP_RESOURCE")),
		ProjectViewClients:            strings.FieldsFunc(getenv("BOT_API_PROJECT_VIEW_CLIENTS"), func(r rune) bool { return r == ',' || unicode.IsSpace(r) }),
		ConsoleOrigin:                 strings.TrimSpace(getenv("BOT_API_CONSOLE_ORIGIN")),
		MCPClientSecretFile:           strings.TrimSpace(getenv("BOT_API_MCP_CLIENT_SECRET_FILE")),
		SecretsKeyFile:                strings.TrimSpace(getenv("BOT_SECRETS_KEY_FILE")),
		RegistryAllowPrivate:          strings.TrimSpace(getenv("BOT_API_REGISTRY_ALLOW_PRIVATE")) == "1",
		GitHubClientID:                strings.TrimSpace(getenv("BOT_API_GITHUB_CLIENT_ID")),
		GitHubClientSecretFile:        strings.TrimSpace(getenv("BOT_API_GITHUB_CLIENT_SECRET_FILE")),
		GitHubSignInID:                strings.TrimSpace(getenv("BOT_API_GITHUB_SIGNIN_CLIENT_ID")),
		GitHubSignInSecret:            strings.TrimSpace(getenv("BOT_API_GITHUB_SIGNIN_CLIENT_SECRET")),
		GitHubSignInSecretFile:        strings.TrimSpace(getenv("BOT_API_GITHUB_SIGNIN_CLIENT_SECRET_FILE")),
		LatestAgentVersion:            strings.TrimSpace(getenv("BOT_API_LATEST_AGENT_VERSION")),
		EdgeTLSIssuer:                 strings.TrimSpace(getenv("BOT_API_EDGE_TLS_ISSUER")),
		SecretsKey:                    strings.TrimSpace(getenv("BOT_SECRETS_KEY")),
		MCPClientSecret:               strings.TrimSpace(getenv("BOT_API_MCP_CLIENT_SECRET")),
		GitHubClientSecret:            strings.TrimSpace(getenv("BOT_API_GITHUB_CLIENT_SECRET")),
		AgentReleaseWebhookSecret:     strings.TrimSpace(getenv("BOT_API_AGENT_RELEASE_WEBHOOK_SECRET")),
		AgentReleaseWebhookSecretFile: strings.TrimSpace(getenv("BOT_API_AGENT_RELEASE_WEBHOOK_SECRET_FILE")),
		ResendAPIKey:                  strings.TrimSpace(getenv("BOT_API_RESEND_API_KEY")),
		ResendAPIKeyFile:              strings.TrimSpace(getenv("BOT_API_RESEND_API_KEY_FILE")),
		AccountSalt:                   strings.TrimSpace(getenv("BOT_API_ACCOUNT_SALT")),
		AccountSaltFile:               strings.TrimSpace(getenv("BOT_API_ACCOUNT_SALT_FILE")),
		MailFrom:                      strings.TrimSpace(getenv("BOT_API_MAIL_FROM")),
		MailReplyTo:                   strings.TrimSpace(getenv("BOT_API_MAIL_REPLY_TO")),
		TurnstileSiteKey:              strings.TrimSpace(getenv("BOT_API_TURNSTILE_SITE_KEY")),
		TurnstileSecretKey:            strings.TrimSpace(getenv("BOT_API_TURNSTILE_SECRET_KEY")),
		TurnstileSecretKeyFile:        strings.TrimSpace(getenv("BOT_API_TURNSTILE_SECRET_KEY_FILE")),
		FeedbackURL:                   strings.TrimSpace(getenv("BOT_FEEDBACK_URL")),
		SealKey:                       strings.TrimSpace(getenv("BOT_SEAL_KEY")),
		SealKeyFile:                   strings.TrimSpace(getenv("BOT_SEAL_KEY_FILE")),
		AssistantAPIKey:               strings.TrimSpace(getenv("BOT_ASSISTANT_API_KEY")),
		AssistantAPIKeyFile:           strings.TrimSpace(getenv("BOT_ASSISTANT_API_KEY_FILE")),
		AssistantModel:                strings.TrimSpace(getenv("BOT_ASSISTANT_MODEL")),
		AssistantDayBudget:            DefaultAssistantDayBudget,
		MailNoticesHour:               DefaultMailNoticesHour,
		MailNoticesPersonDay:          DefaultMailNoticesPersonDay,
		MailProblemGap:                DefaultMailProblemGap,
		MailProblemQuiet:              DefaultMailProblemQuiet,
		FeedbackDayReports:            DefaultFeedbackDayReports,
		FeedbackPersonDayReports:      DefaultFeedbackPersonDayReports,
		FeedbackPersonDayAdditions:    DefaultFeedbackPersonDayAdditions,
		FeedbackReportAdditions:       DefaultFeedbackReportAdditions,
		AssistantPersonMessages:       DefaultAssistantPersonMessages,
		AssistantPersonChanges:        DefaultAssistantPersonChanges,
		AssistantPersonDay:            DefaultAssistantPersonDay,
		AssistantPerson30Days:         DefaultAssistantPerson30Days,
		AssistantRunning:              DefaultAssistantRunning,
		PictureSpacePerson:            DefaultPictureSpacePerson,
		PictureSpaceAll:               DefaultPictureSpaceAll,
		RelaySessionMinutes:           DefaultRelaySessionMinutes,
		RelayRequestMinutes:           DefaultRelayRequestMinutes,
		RelayPersonRequests:           DefaultRelayPersonRequests,
		RelaySessionCommands:          DefaultRelaySessionCommands,
		RelayLogDays:                  DefaultRelayLogDays,
	}
	// api-v1 v1.50 item 2: a secret is an env value or a file, never both.
	for _, pair := range []struct{ name, value, file string }{
		{"BOT_SECRETS_KEY", cfg.SecretsKey, cfg.SecretsKeyFile},
		{"BOT_API_MCP_CLIENT_SECRET", cfg.MCPClientSecret, cfg.MCPClientSecretFile},
		{"BOT_API_GITHUB_CLIENT_SECRET", cfg.GitHubClientSecret, cfg.GitHubClientSecretFile},
		{"BOT_API_GITHUB_SIGNIN_CLIENT_SECRET", cfg.GitHubSignInSecret, cfg.GitHubSignInSecretFile},
		{"BOT_API_AGENT_RELEASE_WEBHOOK_SECRET", cfg.AgentReleaseWebhookSecret, cfg.AgentReleaseWebhookSecretFile},
		{"BOT_API_RESEND_API_KEY", cfg.ResendAPIKey, cfg.ResendAPIKeyFile},
		{"BOT_API_ACCOUNT_SALT", cfg.AccountSalt, cfg.AccountSaltFile},
		{"BOT_API_TURNSTILE_SECRET_KEY", cfg.TurnstileSecretKey, cfg.TurnstileSecretKeyFile},
		{"BOT_SEAL_KEY", cfg.SealKey, cfg.SealKeyFile},
		{"BOT_ASSISTANT_API_KEY", cfg.AssistantAPIKey, cfg.AssistantAPIKeyFile},
	} {
		if pair.value != "" && pair.file != "" {
			return Config{}, fmt.Errorf("%s and %s_FILE are both set; set only one", pair.name, pair.name)
		}
	}
	if cfg.AssistantModel == "" {
		cfg.AssistantModel = DefaultAssistantModel
	}
	assistantTrial := strings.TrimSpace(getenv("BOT_ASSISTANT_TRIAL"))
	cfg.AssistantTrialOff = assistantTrial == "off"
	cfg.AssistantActions = strings.TrimSpace(getenv(AssistantActionsName))
	problems := strings.TrimSpace(getenv("BOT_API_PROBLEMS"))
	cfg.ProblemsOff = problems == "off"
	adoption := strings.TrimSpace(getenv("BOT_API_ACCOUNTS_ADOPTION"))
	cfg.AccountsAdoptionApproved = adoption == "approved"
	githubRefresh := strings.TrimSpace(getenv("BOT_API_GITHUB_REFRESH"))
	cfg.GitHubRefreshOff = githubRefresh == "off"
	releaseCheck := strings.TrimSpace(getenv("BOT_API_AGENT_RELEASE_CHECK"))
	cfg.AgentReleaseCheckOff = releaseCheck == "off"
	consoleEmbed := strings.TrimSpace(getenv("BOT_API_CONSOLE_EMBED"))
	cfg.ConsoleEmbed = consoleEmbed == "on"
	enrollApproval := strings.TrimSpace(getenv("BOT_API_ENROLL_APPROVAL"))
	cfg.EnrollApprovalOff = enrollApproval == "off"
	cfg.EnrollRequestTTL = 15 * time.Minute
	if v := strings.TrimSpace(getenv("BOT_API_ENROLL_REQUEST_TTL")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 5 || n > 60 {
			return Config{}, fmt.Errorf("BOT_API_ENROLL_REQUEST_TTL must be minutes from 5 to 60")
		}
		cfg.EnrollRequestTTL = time.Duration(n) * time.Minute
	}
	if cfg.GoogleIssuer == "" {
		cfg.GoogleIssuer = defaultIssuer
	}
	for _, part := range strings.Split(getenv("BOT_API_OAUTH_REDIRECT_URIS"), ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			cfg.OAuthRedirectURIs = append(cfg.OAuthRedirectURIs, part)
		}
	}
	if migrateOnly {
		if cfg.MigrateDatabaseURL == "" {
			return Config{}, fmt.Errorf("BOT_API_MIGRATE_DATABASE_URL is required for --migrate")
		}
		return cfg, nil
	}
	var missing []string
	require := func(name, val string) {
		if val == "" {
			missing = append(missing, name)
		}
	}
	require("BOT_API_LISTEN", cfg.Listen)
	require("DATABASE_URL", cfg.DatabaseURL)
	// api-v1 v1.84: at least one sign-in method, and none half set.
	if cfg.MailConfigured() {
		require("BOT_API_RESEND_API_KEY or BOT_API_RESEND_API_KEY_FILE", cfg.ResendAPIKey+cfg.ResendAPIKeyFile)
		require("BOT_API_MAIL_FROM", cfg.MailFrom)
	}
	// api-v1 v1.107: with one key alone, a busy day would refuse everybody.
	if cfg.HumanCheckConfigured() {
		require("BOT_API_TURNSTILE_SITE_KEY", cfg.TurnstileSiteKey)
		require("BOT_API_TURNSTILE_SECRET_KEY or BOT_API_TURNSTILE_SECRET_KEY_FILE", cfg.TurnstileSecretKey+cfg.TurnstileSecretKeyFile)
	}
	google := !cfg.EmailConfigured() || cfg.GoogleClientID != "" || cfg.GoogleClientSecret != ""
	if google {
		require("BOT_API_GOOGLE_CLIENT_ID", cfg.GoogleClientID)
		require("BOT_API_GOOGLE_CLIENT_SECRET", cfg.GoogleClientSecret)
	}
	require("BOT_API_DEVICE_VERIFICATION_URI", cfg.DeviceVerificationURI)
	require("BOT_API_AGENT_WS_URL", cfg.AgentWSURL)
	if google && len(cfg.OAuthRedirectURIs) == 0 {
		missing = append(missing, "BOT_API_OAUTH_REDIRECT_URIS")
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing config: %s", strings.Join(missing, ", "))
	}
	if strings.ContainsAny(cfg.AgentWSURL, "' \t\r\n") {
		return Config{}, fmt.Errorf("BOT_API_AGENT_WS_URL must not contain quotes or whitespace")
	}
	// api-v1 v1.48: the release form the host's helper accepts (1 to 4 digits each).
	if cfg.LatestAgentVersion != "" && !agentversion.ValidRelease(cfg.LatestAgentVersion) {
		return Config{}, fmt.Errorf("BOT_API_LATEST_AGENT_VERSION must be X.Y.Z or empty")
	}
	if v := strings.TrimSpace(getenv("BOT_API_SERVER_HOST")); v != "" {
		id, err := uuid.Parse(v)
		if err != nil || id == uuid.Nil {
			return Config{}, fmt.Errorf("BOT_API_SERVER_HOST must be a host id (UUID) or empty")
		}
		cfg.ServerHost = id
	}
	if cfg.EdgeTLSIssuer != "" && cfg.EdgeTLSIssuer != EdgeIssuerInternal {
		return Config{}, fmt.Errorf("BOT_API_EDGE_TLS_ISSUER must be empty or internal")
	}
	if problems != "" && problems != "on" && problems != "off" {
		return Config{}, fmt.Errorf("BOT_API_PROBLEMS must be empty, on or off")
	}
	if adoption != "" && adoption != "approved" {
		return Config{}, fmt.Errorf("BOT_API_ACCOUNTS_ADOPTION must be empty or approved")
	}
	if githubRefresh != "" && githubRefresh != "on" && githubRefresh != "off" {
		return Config{}, fmt.Errorf("BOT_API_GITHUB_REFRESH must be empty, on or off")
	}
	// api-v1 v1.62.
	if releaseCheck != "" && releaseCheck != "on" && releaseCheck != "off" {
		return Config{}, fmt.Errorf("BOT_API_AGENT_RELEASE_CHECK must be on or off")
	}
	// api-v1 v1.70.
	if enrollApproval != "" && enrollApproval != "on" && enrollApproval != "off" {
		return Config{}, fmt.Errorf("BOT_API_ENROLL_APPROVAL must be empty, on or off")
	}
	// api-v1 v1.65.
	if consoleEmbed != "" && consoleEmbed != "on" && consoleEmbed != "off" {
		return Config{}, fmt.Errorf("BOT_API_CONSOLE_EMBED must be empty, on or off")
	}
	if cfg.ConsoleEmbed {
		if err := checkConsoleOrigin(cfg.ConsoleOrigin); err != nil {
			return Config{}, err
		}
	}
	if cfg.EmailConfigured() && !cfg.ConsoleEmbed {
		return Config{}, fmt.Errorf("email sign-in (BOT_API_ACCOUNT_SALT) needs BOT_API_CONSOLE_EMBED=on: its pages and routes are the console's")
	}
	if cfg.HumanCheckConfigured() && !cfg.EmailConfigured() {
		return Config{}, fmt.Errorf("the check for a person (BOT_API_TURNSTILE_SITE_KEY) needs email sign-in (BOT_API_ACCOUNT_SALT)")
	}
	// api-v1 v1.115. The kit checks the address and the key when it is wired.
	if cfg.FeedbackURL != "" {
		if cfg.SealKey == "" && cfg.SealKeyFile == "" {
			return Config{}, fmt.Errorf("BOT_FEEDBACK_URL needs BOT_SEAL_KEY or BOT_SEAL_KEY_FILE")
		}
		if !cfg.ConsoleEmbed {
			return Config{}, fmt.Errorf("BOT_FEEDBACK_URL needs BOT_API_CONSOLE_EMBED=on: its pages and routes are the console's")
		}
	}
	// api-v1 v1.116.
	if cfg.AssistantConfigured() && !cfg.ConsoleEmbed {
		return Config{}, fmt.Errorf("BOT_ASSISTANT_API_KEY needs BOT_API_CONSOLE_EMBED=on: the assistant is in the console")
	}
	if cfg.AssistantActions != "" && !validAssistantActions(cfg.AssistantActions) {
		return Config{}, fmt.Errorf("BOT_ASSISTANT_ACTIONS must be off, owner or on")
	}
	if assistantTrial != "" && assistantTrial != "on" && assistantTrial != "off" {
		return Config{}, fmt.Errorf("BOT_ASSISTANT_TRIAL must be on or off")
	}
	if v := strings.TrimSpace(getenv("BOT_ASSISTANT_DAY_BUDGET_USD")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return Config{}, fmt.Errorf("BOT_ASSISTANT_DAY_BUDGET_USD must be a whole number from 1 to 100")
		}
		cfg.AssistantDayBudget = n
	}
	if err := cfg.loadRelay(getenv); err != nil {
		return Config{}, err
	}
	if err := cfg.loadFiles(getenv); err != nil {
		return Config{}, err
	}
	for _, l := range []struct {
		name        string
		field       *int
		least, most int
	}{
		{"BOT_ASSISTANT_PERSON_DAY_MESSAGES", &cfg.AssistantPersonMessages, 0, 10_000},
		{"BOT_ASSISTANT_PERSON_DAY_CHANGES", &cfg.AssistantPersonChanges, 1, 10_000},
		{"BOT_ASSISTANT_RUNNING", &cfg.AssistantRunning, 1, 1000},
		{"BOT_API_MAIL_NOTICES_HOUR", &cfg.MailNoticesHour, 1, 100_000},
		{"BOT_API_MAIL_NOTICES_PERSON_DAY", &cfg.MailNoticesPersonDay, 1, 1000},
		{"BOT_API_MAIL_PROBLEM_GAP_MINUTES", &cfg.MailProblemGap, 1, 1440},
		{"BOT_API_MAIL_PROBLEM_QUIET_HOURS", &cfg.MailProblemQuiet, 1, 168}, // under store.ProblemEmailKeep, which remembers the last email
		{"BOT_FEEDBACK_DAY_REPORTS", &cfg.FeedbackDayReports, 1, 10_000},
		{"BOT_FEEDBACK_PERSON_DAY_REPORTS", &cfg.FeedbackPersonDayReports, 1, 1000},
		{"BOT_FEEDBACK_PERSON_DAY_ADDITIONS", &cfg.FeedbackPersonDayAdditions, 1, 1000},
		{"BOT_FEEDBACK_REPORT_ADDITIONS", &cfg.FeedbackReportAdditions, 1, 1000},
	} {
		if v := strings.TrimSpace(getenv(l.name)); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < l.least || n > l.most {
				return Config{}, fmt.Errorf("%s must be a whole number from %d to %d", l.name, l.least, l.most)
			}
			*l.field = n
		}
	}
	for _, l := range []struct {
		name  string
		field *int64
	}{
		{"BOT_ASSISTANT_PERSON_DAY_USD", &cfg.AssistantPersonDay},
		{"BOT_ASSISTANT_PERSON_30_DAYS_USD", &cfg.AssistantPerson30Days},
	} {
		if v := strings.TrimSpace(getenv(l.name)); v != "" {
			n, err := price.ParseUSD(v)
			if err != nil || n == 0 {
				return Config{}, fmt.Errorf("%s must be an amount in US dollars above 0, such as 0.50", l.name)
			}
			*l.field = n
		}
	}
	// api-v1 v1.95: the links in mails open the console.
	if cfg.MailConfigured() {
		if err := checkConsoleOrigin(cfg.ConsoleOrigin); err != nil {
			return Config{}, err
		}
	}
	for _, a := range []struct{ name, value string }{{"BOT_API_MAIL_FROM", cfg.MailFrom}, {"BOT_API_MAIL_REPLY_TO", cfg.MailReplyTo}} {
		if a.value == "" {
			continue
		}
		if _, err := mail.ParseAddress(a.value); err != nil {
			return Config{}, fmt.Errorf("%s must be one address, such as Name <name@example.com>", a.name)
		}
	}
	if v := strings.TrimSpace(getenv("BOT_API_MAIL_HOURLY_CAP")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100000 {
			return Config{}, fmt.Errorf("BOT_API_MAIL_HOURLY_CAP must be from 1 to 100000")
		}
		cfg.MailHourlyCap = n
	}
	if v := strings.TrimSpace(getenv("BOT_API_MAIL_DAILY_CAP")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 100 || n > 100000 {
			return Config{}, fmt.Errorf("BOT_API_MAIL_DAILY_CAP must be from 100 to 100000")
		}
		cfg.MailDailyCap = n
	}
	return cfg, nil
}

// EmailConfigured reports whether email sign-in is on: the account salt is
// set. FromEnv then requires the mail settings too.
func (c Config) EmailConfigured() bool {
	return c.AccountSalt != "" || c.AccountSaltFile != ""
}

// MailConfigured reports whether the server sends mail (api-v1 v1.95): the
// key and the sender are set, or FromEnv refuses. Without the account salt
// that is only the emails about host problems.
func (c Config) MailConfigured() bool {
	return c.ResendAPIKey != "" || c.ResendAPIKeyFile != "" || c.MailFrom != "" || c.EmailConfigured()
}

// HumanCheckConfigured reports whether any setting of the check for a person
// is set. FromEnv then requires both keys and email sign-in.
func (c Config) HumanCheckConfigured() bool {
	return c.TurnstileSiteKey != "" || c.TurnstileSecretKey != "" || c.TurnstileSecretKeyFile != ""
}

// GitHubConfigured reports whether both Connect GitHub settings are set.
func (c Config) GitHubConfigured() bool {
	return c.GitHubClientID != "" && (c.GitHubClientSecretFile != "" || c.GitHubClientSecret != "")
}

// GitHubSignInConfigured reports whether both settings of GitHub sign-in are
// set.
func (c Config) GitHubSignInConfigured() bool {
	return c.GitHubSignInID != "" && (c.GitHubSignInSecret != "" || c.GitHubSignInSecretFile != "")
}

// RedirectAllowed reports whether uri is on the OAuth allowlist.
func (c Config) RedirectAllowed(uri string) bool {
	for _, allowed := range c.OAuthRedirectURIs {
		if allowed == uri {
			return true
		}
	}
	return false
}

// checkConsoleOrigin requires an http or https origin with no path, query or
// user when the embedded console is on: its host picks the console requests
// and it is the Origin the CSRF rule expects.
func checkConsoleOrigin(origin string) error {
	const msg = "BOT_API_CONSOLE_EMBED=on and BOT_API_MAIL_FROM need BOT_API_CONSOLE_ORIGIN set to an origin such as https://console.example.com"
	u, err := url.Parse(strings.TrimRight(origin, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%s", msg)
	}
	// A browser's Origin never names the default port, so with one written
	// out every cookie write would fail the CSRF rule.
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		return fmt.Errorf("BOT_API_CONSOLE_ORIGIN must not name the default port (%s)", u.Port())
	}
	return nil
}

// CallerAddr is the caller's address for r, as the kit's clientip decides it
// with trustedProxy (BOT_API_TRUSTED_PROXY) as the one trusted proxy: the TCP
// peer, or behind that proxy the nearest X-Forwarded-For hop that is not the
// proxy itself. It is "" when the peer address cannot be read. A
// trustedProxy that is not an IP address trusts nothing.
func CallerAddr(r *http.Request, trustedProxy string) string {
	var who clientip.Resolver
	if ip, err := netip.ParseAddr(trustedProxy); err == nil {
		ip = ip.Unmap()
		who.Trusted = []netip.Prefix{netip.PrefixFrom(ip, ip.BitLen())}
	}
	if a := who.Addr(r); a.IsValid() {
		return a.String()
	}
	return ""
}
