package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// The owner's Server settings page (api-v1 v1.102).

// shownFields are the Config fields whose value the page shows. Every other
// field counts as a secret in the tests below, so a new one is a secret until
// someone writes it here.
var shownFields = []string{
	"Listen", "PublicOrigin", "ConsoleOrigin", "ConsoleEmbed", "TrustedProxy", "DeviceVerificationURI", "AccountsAdoptionApproved", "ProblemsOff", "ServerHost", "FeedbackURL",
	"AssistantModel", "AssistantTrialOff", "AssistantActions",
	"FilesAccount", "FilesBucket", "FilesAccessKeyID", "PictureSpacePerson", "PictureSpaceAll",
	"RelaySessionMinutes", "RelayRequestMinutes", "RelayPersonRequests", "RelaySessionCommands", "RelayLogDays", "RelayHeldHours", "RelayAwayMinutes",
	"RelayConnections", "RelayMessages", "RelayMegabytes",
	"GoogleClientID", "GoogleIssuer", "OAuthRedirectURIs", "GitHubSignInID",
	"MailFrom", "MailReplyTo", "TurnstileSiteKey",
	"KMSKey", "RecoveryRecipient", "KMSCacheMinutes",
	"GitHubClientID", "GitHubRefreshOff", "RegistryAllowPrivate",
	"MCPResource", "ProjectViewClients", "AgentWSURL", "LatestAgentVersion", "AgentReleaseCheckOff", "EnrollApprovalOff", "EnrollRequestTTL", "EdgeTLSIssuer",
}

// notListed are the fields the running server does not use (see settingEntries).
var notListed = []string{"OrgMappingFile"}

// fill sets one field to a value that is not its default.
func fill(t *testing.T, f reflect.Value, marker string) {
	t.Helper()
	switch v := f.Addr().Interface().(type) {
	case *string:
		*v = marker
	case *bool:
		*v = !*v
	case *int:
		*v = 7
	case *int64:
		*v = 7_000_000
	case *time.Duration:
		*v = 42 * time.Minute
	case *uuid.UUID:
		*v = uuid.New()
	case *[]string:
		*v = []string{marker}
	default:
		t.Fatalf("a Config field of type %s: teach this test to fill it", f.Type())
	}
}

func emptyConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := FromEnv(func(k string) string {
		return map[string]string{"BOT_API_MIGRATE_DATABASE_URL": "x"}[k]
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MigrateDatabaseURL = ""
	return cfg
}

func TestEverySettingIsListed(t *testing.T) {
	base := emptyConfig(t).Settings()
	names := map[string]bool{}
	for i, e := range settingEntries {
		if names[e.name] || (e.plain == nil) == (e.secret == nil) || e.secret != nil && e.def != "" {
			t.Errorf("bad entry %s", e.name)
		}
		names[e.name] = true
		if base[i].Set {
			t.Errorf("%s is set in an empty config", e.name)
		}
	}
	typ := reflect.TypeOf(Config{})
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		cfg := emptyConfig(t)
		fill(t, reflect.ValueOf(&cfg).Elem().Field(i), "marker-"+name)
		var changed []Setting
		for j, s := range cfg.Settings() {
			if s != base[j] {
				changed = append(changed, s)
			}
		}
		if slices.Contains(notListed, name) {
			if len(changed) != 0 {
				t.Errorf("Config.%s shows as %v", name, changed)
			}
			continue
		}
		if len(changed) != 1 || !changed[0].Set {
			t.Errorf("Config.%s needs exactly one entry in settingEntries, has %v", name, changed)
			continue
		}
		if shown := slices.Contains(shownFields, name); changed[0].Secret == shown || (changed[0].Value != "") != shown {
			t.Errorf("Config.%s: secret %v, value %q", name, changed[0].Secret, changed[0].Value)
		}
	}
}

func TestSettingsHoldNoSecret(t *testing.T) {
	const marker = "qzx"
	cfg := emptyConfig(t)
	v := reflect.ValueOf(&cfg).Elem()
	for i := range v.NumField() {
		if !slices.Contains(shownFields, v.Type().Field(i).Name) {
			fill(t, v.Field(i), "/"+marker+"/"+strings.Repeat(marker, 5))
		}
	}
	raw, err := json.Marshal(cfg.Settings())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), marker) {
		t.Fatalf("a secret or a path in %s", raw)
	}
}

func TestSettingsStates(t *testing.T) {
	cfg := emptyConfig(t)
	cfg.ResendAPIKeyFile = "/etc/x"
	cfg.SecretsKey = "k"
	cfg.EnrollApprovalOff = true
	cfg.EnrollRequestTTL = 20 * time.Minute
	cfg.OAuthRedirectURIs = []string{"https://a.example/x", "https://b.example/x"}
	got := map[string]Setting{}
	for _, s := range cfg.Settings() {
		got[s.Name] = s
	}
	for _, want := range []Setting{
		{Name: "BOT_API_RESEND_API_KEY", Group: "mail", Section: SectionEmail, Secret: true, Set: true, Source: "file"},
		{Name: "BOT_SECRETS_KEY", Group: "secrets", Section: SectionSecrets, Secret: true, Set: true, Source: "value"},
		{Name: "DATABASE_URL", Group: "database", Section: SectionServer, Secret: true},
		{Name: "BOT_API_ENROLL_APPROVAL", Group: "agents", Section: SectionHosts, Set: true, Value: "off"},
		{Name: "BOT_API_ENROLL_REQUEST_TTL", Group: "agents", Section: SectionHosts, Set: true, Value: "20"},
		{Name: "BOT_API_AGENT_RELEASE_CHECK", Group: "agents", Section: SectionHosts, Default: "on"},
		{Name: "BOT_API_GOOGLE_ISSUER", Group: "sign_in", Section: SectionSignIn, Default: defaultIssuer},
		{Name: "BOT_API_MAIL_FROM", Group: "mail", Section: SectionEmail},
		{Name: "BOT_API_OAUTH_REDIRECT_URIS", Group: "sign_in", Section: SectionSignIn, Set: true, Value: "https://a.example/x, https://b.example/x"},
	} {
		if got[want.Name] != want {
			t.Errorf("got %+v, want %+v", got[want.Name], want)
		}
	}
}

// A user name and password written into an address never reach the page.
func TestSettingsHideAddressUser(t *testing.T) {
	for in, want := range map[string]string{
		"wss://user:qzx@a.example/ws":                  "wss://***@a.example/ws",
		"https://qzx@a.example":                        "https://***@a.example",
		"https://user:q@z/x?q#z x@a.example:8443/path": "https://***@a.example:8443/path",
		"user:qzx@a.example:80":                        "***@a.example:80",
		"https://a.example:8443/x?y=1":                 "https://a.example:8443/x?y=1",
		"[::1]:8090":                                   "[::1]:8090",
	} {
		if got := hideUser(in); got != want {
			t.Errorf("hideUser(%q) = %q, want %q", in, got, want)
		}
	}

	// Every shown text setting, so a new one is covered too.
	const address = "https://user:qzx@a.example"
	cfg := emptyConfig(t)
	v := reflect.ValueOf(&cfg).Elem()
	for _, name := range shownFields {
		switch f := v.FieldByName(name).Addr().Interface().(type) {
		case *string:
			*f = address
		case *[]string:
			*f = []string{"https://b.example", "https://user:qzx,qzx@a.example"}
		}
	}
	cfg.MailFrom, cfg.MailReplyTo = "Deploybot <no-reply@example.com>", "help@example.com"
	for _, s := range cfg.Settings() {
		if strings.Contains(s.Value, "qzx") {
			t.Errorf("%s shows %q", s.Name, s.Value)
		}
		if s.Name == "BOT_API_MAIL_FROM" && s.Value != cfg.MailFrom || s.Name == "BOT_API_MAIL_REPLY_TO" && s.Value != cfg.MailReplyTo {
			t.Errorf("%s shows %q", s.Name, s.Value)
		}
	}
}
