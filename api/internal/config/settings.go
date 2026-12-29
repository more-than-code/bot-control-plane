package config

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The groups of the owner's Server settings page (api-v1 v1.102,
// docs/spec-server-settings-page.md).
const (
	groupServer   = "server"
	groupDatabase = "database"
	groupSignIn   = "sign_in"
	groupMail     = "mail"
	groupSecrets  = "secrets"
	groupAgents   = "agents"
)

// The two forms a secret can be set in.
const (
	SourceValue = "value"
	SourceFile  = "file"
)

// Setting is the state of one setting. A secret has no Value and no Default:
// only whether it is set, and as a value or from a file.
type Setting struct {
	Name    string `json:"name"`
	Group   string `json:"group"`
	Secret  bool   `json:"secret"`
	Set     bool   `json:"set"`
	Source  string `json:"source,omitempty"`
	Value   string `json:"value,omitempty"`
	Default string `json:"default,omitempty"`
}

// settingEntry is one row of the table below. Exactly one of plain and secret
// is set, and a secret's entry can only say in which form it is set.
type settingEntry struct {
	name, group string
	plain       func(Config) string
	def         string
	secret      func(Config) (value, file bool)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// usd writes an amount the way its setting takes it, such as 0.2.
func usd(micro int64) string { return strconv.FormatFloat(float64(micro)/1e6, 'f', -1, 64) }

// hideUser replaces the user name and password an address may carry with ***.
// It cuts at the last @, so a badly written password is hidden whole.
func hideUser(address string) string {
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return address
	}
	scheme := ""
	if i := strings.Index(address[:at], "://"); i >= 0 {
		scheme = address[:i+len("://")]
	}
	return scheme + "***" + address[at:]
}

// settingEntries is every setting of the running server. A Config field with
// no entry fails TestEverySettingIsListed. OrgMappingFile has none on purpose:
// only --migrate reads it, never the running server, and it is a file path.
var settingEntries = []settingEntry{
	{name: "BOT_API_LISTEN", group: groupServer, plain: func(c Config) string { return c.Listen }},
	{name: "BOT_API_PUBLIC_ORIGIN", group: groupServer, plain: func(c Config) string { return c.PublicOrigin }},
	{name: "BOT_API_CONSOLE_ORIGIN", group: groupServer, plain: func(c Config) string { return c.ConsoleOrigin }},
	{name: "BOT_API_CONSOLE_EMBED", group: groupServer, def: "off", plain: func(c Config) string { return onOff(c.ConsoleEmbed) }},
	{name: "BOT_API_TRUSTED_PROXY", group: groupServer, plain: func(c Config) string { return c.TrustedProxy }},
	{name: "BOT_API_DEVICE_VERIFICATION_URI", group: groupServer, plain: func(c Config) string { return c.DeviceVerificationURI }},
	{name: "BOT_API_ACCOUNTS_ADOPTION", group: groupServer, plain: func(c Config) string {
		if c.AccountsAdoptionApproved {
			return "approved"
		}
		return ""
	}},
	{name: "BOT_API_PROBLEMS", group: groupServer, def: "on", plain: func(c Config) string { return onOff(!c.ProblemsOff) }},
	{name: "BOT_API_SERVER_HOST", group: groupServer, plain: func(c Config) string {
		if c.ServerHost == uuid.Nil {
			return ""
		}
		return c.ServerHost.String()
	}},
	{name: "BOT_FEEDBACK_URL", group: groupServer, plain: func(c Config) string { return c.FeedbackURL }},
	{name: "BOT_FEEDBACK_DAY_REPORTS", group: groupServer, def: strconv.Itoa(DefaultFeedbackDayReports), plain: func(c Config) string { return strconv.Itoa(c.FeedbackDayReports) }},
	{name: "BOT_FEEDBACK_PERSON_DAY_REPORTS", group: groupServer, def: strconv.Itoa(DefaultFeedbackPersonDayReports), plain: func(c Config) string { return strconv.Itoa(c.FeedbackPersonDayReports) }},
	{name: "BOT_FEEDBACK_PERSON_DAY_ADDITIONS", group: groupServer, def: strconv.Itoa(DefaultFeedbackPersonDayAdditions), plain: func(c Config) string { return strconv.Itoa(c.FeedbackPersonDayAdditions) }},
	{name: "BOT_FEEDBACK_REPORT_ADDITIONS", group: groupServer, def: strconv.Itoa(DefaultFeedbackReportAdditions), plain: func(c Config) string { return strconv.Itoa(c.FeedbackReportAdditions) }},
	{name: "BOT_ASSISTANT_API_KEY", group: groupServer, secret: func(c Config) (bool, bool) { return c.AssistantAPIKey != "", c.AssistantAPIKeyFile != "" }},
	{name: "BOT_ASSISTANT_MODEL", group: groupServer, def: DefaultAssistantModel, plain: func(c Config) string { return c.AssistantModel }},
	{name: "BOT_ASSISTANT_DAY_BUDGET_USD", group: groupServer, def: strconv.Itoa(DefaultAssistantDayBudget), plain: func(c Config) string { return strconv.Itoa(c.AssistantDayBudget) }},
	{name: "BOT_ASSISTANT_PERSON_DAY_MESSAGES", group: groupServer, def: strconv.Itoa(DefaultAssistantPersonMessages), plain: func(c Config) string { return strconv.Itoa(c.AssistantPersonMessages) }},
	{name: "BOT_ASSISTANT_PERSON_DAY_CHANGES", group: groupServer, def: strconv.Itoa(DefaultAssistantPersonChanges), plain: func(c Config) string { return strconv.Itoa(c.AssistantPersonChanges) }},
	{name: "BOT_ASSISTANT_PERSON_DAY_USD", group: groupServer, def: usd(DefaultAssistantPersonDay), plain: func(c Config) string { return usd(c.AssistantPersonDay) }},
	{name: "BOT_ASSISTANT_PERSON_30_DAYS_USD", group: groupServer, def: usd(DefaultAssistantPerson30Days), plain: func(c Config) string { return usd(c.AssistantPerson30Days) }},
	{name: "BOT_ASSISTANT_RUNNING", group: groupServer, def: strconv.Itoa(DefaultAssistantRunning), plain: func(c Config) string { return strconv.Itoa(c.AssistantRunning) }},
	// No default here: an "off" on the host must count as set, over a value
	// saved in the console.
	{name: AssistantActionsName, group: groupServer, plain: func(c Config) string { return c.AssistantActions }},
	{name: "BOT_ASSISTANT_TRIAL", group: groupServer, def: "on", plain: func(c Config) string { return onOff(!c.AssistantTrialOff) }},
	{name: FilesProjectName, group: groupServer, plain: func(c Config) string { return c.FilesProject }},
	{name: FilesKeyName, group: groupServer, plain: func(c Config) string { return c.FilesKey }},
	{name: FilesEmailName, group: groupServer, plain: func(c Config) string { return c.FilesEmail }},
	{name: FilesPasswordName, group: groupServer, secret: func(c Config) (bool, bool) { return c.FilesPassword != "", c.FilesPasswordFile != "" }},
	{name: pictureSpacePersonName, group: groupServer, def: strconv.Itoa(DefaultPictureSpacePerson), plain: func(c Config) string { return strconv.Itoa(c.PictureSpacePerson) }},
	{name: pictureSpaceAllName, group: groupServer, def: strconv.Itoa(DefaultPictureSpaceAll), plain: func(c Config) string { return strconv.Itoa(c.PictureSpaceAll) }},
	{name: relaySessionMinutesName, group: groupServer, def: strconv.Itoa(DefaultRelaySessionMinutes), plain: func(c Config) string { return strconv.Itoa(c.RelaySessionMinutes) }},
	{name: relayRequestMinutesName, group: groupServer, def: strconv.Itoa(DefaultRelayRequestMinutes), plain: func(c Config) string { return strconv.Itoa(c.RelayRequestMinutes) }},
	{name: relayPersonRequestsName, group: groupServer, def: strconv.Itoa(DefaultRelayPersonRequests), plain: func(c Config) string { return strconv.Itoa(c.RelayPersonRequests) }},
	{name: relaySessionCommandsName, group: groupServer, def: strconv.Itoa(DefaultRelaySessionCommands), plain: func(c Config) string { return strconv.Itoa(c.RelaySessionCommands) }},
	{name: relayLogDaysName, group: groupServer, def: strconv.Itoa(DefaultRelayLogDays), plain: func(c Config) string { return strconv.Itoa(c.RelayLogDays) }},

	// Both addresses hold a password.
	{name: "DATABASE_URL", group: groupDatabase, secret: func(c Config) (bool, bool) { return c.DatabaseURL != "", false }},
	{name: "BOT_API_MIGRATE_DATABASE_URL", group: groupDatabase, secret: func(c Config) (bool, bool) { return c.MigrateDatabaseURL != "", false }},

	{name: "BOT_API_GOOGLE_CLIENT_ID", group: groupSignIn, plain: func(c Config) string { return c.GoogleClientID }},
	{name: "BOT_API_GOOGLE_CLIENT_SECRET", group: groupSignIn, secret: func(c Config) (bool, bool) { return c.GoogleClientSecret != "", false }},
	{name: "BOT_API_GOOGLE_ISSUER", group: groupSignIn, def: defaultIssuer, plain: func(c Config) string { return c.GoogleIssuer }},
	{name: "BOT_API_OAUTH_REDIRECT_URIS", group: groupSignIn, plain: func(c Config) string { return strings.Join(c.OAuthRedirectURIs, ", ") }},
	{name: "BOT_API_ACCOUNT_SALT", group: groupSignIn, secret: func(c Config) (bool, bool) { return c.AccountSalt != "", c.AccountSaltFile != "" }},
	{name: "BOT_API_TURNSTILE_SITE_KEY", group: groupSignIn, plain: func(c Config) string { return c.TurnstileSiteKey }},
	{name: "BOT_API_TURNSTILE_SECRET_KEY", group: groupSignIn, secret: func(c Config) (bool, bool) { return c.TurnstileSecretKey != "", c.TurnstileSecretKeyFile != "" }},
	{name: "BOT_API_GITHUB_SIGNIN_CLIENT_ID", group: groupSignIn, plain: func(c Config) string { return c.GitHubSignInID }},
	{name: "BOT_API_GITHUB_SIGNIN_CLIENT_SECRET", group: groupSignIn, secret: func(c Config) (bool, bool) { return c.GitHubSignInSecret != "", c.GitHubSignInSecretFile != "" }},

	{name: "BOT_API_RESEND_API_KEY", group: groupMail, secret: func(c Config) (bool, bool) { return c.ResendAPIKey != "", c.ResendAPIKeyFile != "" }},
	{name: "BOT_API_MAIL_FROM", group: groupMail, plain: func(c Config) string { return c.MailFrom }},
	{name: "BOT_API_MAIL_REPLY_TO", group: groupMail, plain: func(c Config) string { return c.MailReplyTo }},
	// The default is account.DefaultMailCap (TestSettingsMailCapDefault).
	{name: "BOT_API_MAIL_HOURLY_CAP", group: groupMail, def: "300", plain: func(c Config) string {
		if c.MailHourlyCap == 0 {
			return ""
		}
		return strconv.Itoa(c.MailHourlyCap)
	}},
	// The default is account.DefaultDailyMails (TestSettingsMailCapDefault).
	{name: "BOT_API_MAIL_DAILY_CAP", group: groupMail, def: "100", plain: func(c Config) string {
		if c.MailDailyCap == 0 {
			return ""
		}
		return strconv.Itoa(c.MailDailyCap)
	}},
	{name: "BOT_API_MAIL_NOTICES_HOUR", group: groupMail, def: strconv.Itoa(DefaultMailNoticesHour), plain: func(c Config) string { return strconv.Itoa(c.MailNoticesHour) }},
	{name: "BOT_API_MAIL_NOTICES_PERSON_DAY", group: groupMail, def: strconv.Itoa(DefaultMailNoticesPersonDay), plain: func(c Config) string { return strconv.Itoa(c.MailNoticesPersonDay) }},
	{name: "BOT_API_MAIL_PROBLEM_GAP_MINUTES", group: groupMail, def: strconv.Itoa(DefaultMailProblemGap), plain: func(c Config) string { return strconv.Itoa(c.MailProblemGap) }},
	{name: "BOT_API_MAIL_PROBLEM_QUIET_HOURS", group: groupMail, def: strconv.Itoa(DefaultMailProblemQuiet), plain: func(c Config) string { return strconv.Itoa(c.MailProblemQuiet) }},

	{name: "BOT_SECRETS_KEY", group: groupSecrets, secret: func(c Config) (bool, bool) { return c.SecretsKey != "", c.SecretsKeyFile != "" }},
	{name: "BOT_SEAL_KEY", group: groupSecrets, secret: func(c Config) (bool, bool) { return c.SealKey != "", c.SealKeyFile != "" }},
	{name: "BOT_API_GITHUB_CLIENT_ID", group: groupSecrets, plain: func(c Config) string { return c.GitHubClientID }},
	{name: "BOT_API_GITHUB_CLIENT_SECRET", group: groupSecrets, secret: func(c Config) (bool, bool) { return c.GitHubClientSecret != "", c.GitHubClientSecretFile != "" }},
	{name: "BOT_API_GITHUB_REFRESH", group: groupSecrets, def: "on", plain: func(c Config) string { return onOff(!c.GitHubRefreshOff) }},
	{name: "BOT_API_REGISTRY_ALLOW_PRIVATE", group: groupSecrets, def: "0", plain: func(c Config) string {
		if c.RegistryAllowPrivate {
			return "1"
		}
		return "0"
	}},

	{name: "BOT_API_MCP_CLIENT_SECRET", group: groupAgents, secret: func(c Config) (bool, bool) { return c.MCPClientSecret != "", c.MCPClientSecretFile != "" }},
	{name: "BOT_API_MCP_RESOURCE", group: groupAgents, plain: func(c Config) string { return c.MCPResource }},
	{name: "BOT_API_PROJECT_VIEW_CLIENTS", group: groupAgents, plain: func(c Config) string { return strings.Join(c.ProjectViewClients, ", ") }},
	{name: "BOT_API_AGENT_WS_URL", group: groupAgents, plain: func(c Config) string { return c.AgentWSURL }},
	{name: "BOT_API_LATEST_AGENT_VERSION", group: groupAgents, plain: func(c Config) string { return c.LatestAgentVersion }},
	{name: "BOT_API_AGENT_RELEASE_CHECK", group: groupAgents, def: "on", plain: func(c Config) string { return onOff(!c.AgentReleaseCheckOff) }},
	{name: "BOT_API_AGENT_RELEASE_WEBHOOK_SECRET", group: groupAgents, secret: func(c Config) (bool, bool) {
		return c.AgentReleaseWebhookSecret != "", c.AgentReleaseWebhookSecretFile != ""
	}},
	{name: "BOT_API_ENROLL_APPROVAL", group: groupAgents, def: "on", plain: func(c Config) string { return onOff(!c.EnrollApprovalOff) }},
	{name: "BOT_API_ENROLL_REQUEST_TTL", group: groupAgents, def: "15", plain: func(c Config) string {
		return strconv.Itoa(int(c.EnrollRequestTTL / time.Minute))
	}},
	{name: "BOT_API_EDGE_TLS_ISSUER", group: groupAgents, plain: func(c Config) string { return c.EdgeTLSIssuer }},
}

// Settings is the state of every setting, in the order of the page. Call it on
// the Config FromEnv returned: later start steps read a secret's file into its
// value field. A setting equal to its default counts as not set, since Config
// does not keep whether the default was written out.
func (c Config) Settings() []Setting {
	out := make([]Setting, 0, len(settingEntries))
	for _, e := range settingEntries {
		s := Setting{Name: e.name, Group: e.group}
		if e.secret != nil {
			s.Secret = true
			value, file := e.secret(c)
			switch {
			case value:
				s.Set, s.Source = true, SourceValue
			case file:
				s.Set, s.Source = true, SourceFile
			}
		} else if v := e.plain(c); v != "" && v != e.def {
			if e.group != groupMail { // a mail address keeps its @
				v = hideUser(v)
			}
			s.Set, s.Value = true, v
		} else {
			s.Default = e.def
		}
		out = append(out, s)
	}
	return out
}
