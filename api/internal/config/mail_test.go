package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// api-v1 v1.84: email sign-in is off, or set completely; Google is then
// optional, but never half set.
func TestEmailSettings(t *testing.T) {
	load := func(changes map[string]string) (Config, error) {
		env := map[string]string{
			"BOT_API_LISTEN": ":8090", "DATABASE_URL": "postgres://x", "BOT_API_DEVICE_VERIFICATION_URI": "http://127.0.0.1/device",
			"BOT_API_AGENT_WS_URL": "ws://127.0.0.1/agent/v1/ws", "BOT_API_CONSOLE_EMBED": "on", "BOT_API_CONSOLE_ORIGIN": "https://console.example.com",
			"BOT_API_RESEND_API_KEY": "s3cret-key", "BOT_API_ACCOUNT_SALT_FILE": "/etc/salt", "BOT_API_MAIL_FROM": "Deploybot <no-reply@example.com>",
		}
		for k, v := range changes {
			env[k] = v
		}
		return FromEnv(func(k string) string { return env[k] }, false)
	}
	if cfg, err := load(nil); err != nil || !cfg.EmailConfigured() || cfg.GoogleClientID != "" || cfg.MailHourlyCap != 0 {
		t.Fatalf("email only: %v", err)
	}
	if cfg, err := load(map[string]string{"BOT_API_MAIL_HOURLY_CAP": "50"}); err != nil || cfg.MailHourlyCap != 50 {
		t.Fatalf("cap %d %v", cfg.MailHourlyCap, err)
	}
	if cfg, err := load(map[string]string{"BOT_API_MAIL_DAILY_CAP": "1000"}); err != nil || cfg.MailDailyCap != 1000 {
		t.Fatalf("daily cap %d %v", cfg.MailDailyCap, err)
	}
	if cfg, err := load(nil); err != nil || cfg.AssistantPersonMessages != 40 || cfg.AssistantPersonChanges != 30 || cfg.AssistantPersonDay != 200_000 || cfg.AssistantPerson30Days != 1_000_000 || cfg.AssistantRunning != 20 {
		t.Fatalf("the assistant's limits, unset: %v", err)
	}
	if cfg, err := load(map[string]string{"BOT_ASSISTANT_PERSON_DAY_MESSAGES": "0", "BOT_ASSISTANT_PERSON_DAY_CHANGES": "5", "BOT_ASSISTANT_PERSON_DAY_USD": "0.35",
		"BOT_ASSISTANT_PERSON_30_DAYS_USD": "4", "BOT_ASSISTANT_RUNNING": "8"}); err != nil || cfg.AssistantPersonMessages != 0 || cfg.AssistantPersonChanges != 5 || cfg.AssistantPersonDay != 350_000 || cfg.AssistantPerson30Days != 4_000_000 || cfg.AssistantRunning != 8 {
		t.Fatalf("the assistant's limits, set: %v", err)
	}
	limits := func(c Config) [8]int {
		return [8]int{c.MailNoticesHour, c.MailNoticesPersonDay, c.MailProblemGap, c.MailProblemQuiet, c.FeedbackDayReports, c.FeedbackPersonDayReports, c.FeedbackPersonDayAdditions, c.FeedbackReportAdditions}
	}
	if cfg, err := load(nil); err != nil || limits(cfg) != [8]int{60, 20, 10, 6, 50, 10, 10, 5} {
		t.Fatalf("the limits of emails and reports, unset: %v %v", limits(cfg), err)
	}
	if cfg, err := load(map[string]string{"BOT_API_MAIL_NOTICES_HOUR": "1", "BOT_API_MAIL_NOTICES_PERSON_DAY": "2", "BOT_API_MAIL_PROBLEM_GAP_MINUTES": "3", "BOT_API_MAIL_PROBLEM_QUIET_HOURS": "4",
		"BOT_FEEDBACK_DAY_REPORTS": "5", "BOT_FEEDBACK_PERSON_DAY_REPORTS": "6", "BOT_FEEDBACK_PERSON_DAY_ADDITIONS": "7", "BOT_FEEDBACK_REPORT_ADDITIONS": "8"}); err != nil || limits(cfg) != [8]int{1, 2, 3, 4, 5, 6, 7, 8} {
		t.Fatalf("the limits of emails and reports, set: %v %v", limits(cfg), err)
	}
	// api-v1 v1.107: the check for a person is off, or has both its keys.
	if cfg, err := load(map[string]string{"BOT_API_TURNSTILE_SITE_KEY": "site", "BOT_API_TURNSTILE_SECRET_KEY_FILE": "/etc/turnstile"}); err != nil || !cfg.HumanCheckConfigured() {
		t.Fatalf("check for a person: %v", err)
	}
	// api-v1 v1.95: the key and the sender alone turn on only the emails about
	// host problems; people still need Google to sign in.
	google := map[string]string{"BOT_API_ACCOUNT_SALT_FILE": "", "BOT_API_CONSOLE_EMBED": "off", "BOT_API_GOOGLE_CLIENT_ID": "id",
		"BOT_API_GOOGLE_CLIENT_SECRET": "s", "BOT_API_OAUTH_REDIRECT_URIS": "http://127.0.0.1/callback"}
	if cfg, err := load(google); err != nil || cfg.EmailConfigured() || !cfg.MailConfigured() {
		t.Fatalf("host emails only: %v", err)
	}
	google["BOT_API_CONSOLE_ORIGIN"] = ""
	if _, err := load(google); err == nil || !strings.Contains(err.Error(), "BOT_API_CONSOLE_ORIGIN") {
		t.Fatalf("host emails without a console address: %v", err)
	}
	none := map[string]string{"BOT_API_RESEND_API_KEY": "", "BOT_API_ACCOUNT_SALT_FILE": "", "BOT_API_MAIL_FROM": ""}
	for name, c := range map[string]struct {
		changes map[string]string
		names   string
	}{
		"no key":                {map[string]string{"BOT_API_RESEND_API_KEY": ""}, "BOT_API_RESEND_API_KEY"},
		"no salt":               {map[string]string{"BOT_API_ACCOUNT_SALT_FILE": ""}, "BOT_API_GOOGLE_CLIENT_ID"},
		"no from":               {map[string]string{"BOT_API_MAIL_FROM": ""}, "BOT_API_MAIL_FROM"},
		"half Google":           {map[string]string{"BOT_API_GOOGLE_CLIENT_ID": "id"}, "BOT_API_GOOGLE_CLIENT_SECRET"},
		"no redirect":           {map[string]string{"BOT_API_GOOGLE_CLIENT_ID": "id", "BOT_API_GOOGLE_CLIENT_SECRET": "s"}, "BOT_API_OAUTH_REDIRECT_URIS"},
		"no method at all":      {none, "BOT_API_GOOGLE_CLIENT_ID"},
		"console apart":         {map[string]string{"BOT_API_CONSOLE_EMBED": "off"}, "BOT_API_CONSOLE_EMBED=on"},
		"key twice":             {map[string]string{"BOT_API_RESEND_API_KEY_FILE": "/etc/key"}, "are both set"},
		"bad sender":            {map[string]string{"BOT_API_MAIL_FROM": "Deploybot"}, "BOT_API_MAIL_FROM"},
		"bad reply-to":          {map[string]string{"BOT_API_MAIL_REPLY_TO": "a@example.com, b@example.com"}, "BOT_API_MAIL_REPLY_TO"},
		"reports, no key":       {map[string]string{"BOT_FEEDBACK_URL": "https://dd.example.com"}, "BOT_FEEDBACK_URL needs BOT_SEAL_KEY"},
		"seal key twice":        {map[string]string{"BOT_SEAL_KEY": "k", "BOT_SEAL_KEY_FILE": "/etc/seal"}, "BOT_SEAL_KEY and BOT_SEAL_KEY_FILE are both set"},
		"assistant key twice":   {map[string]string{"BOT_ASSISTANT_API_KEY": "k", "BOT_ASSISTANT_API_KEY_FILE": "/etc/key"}, "BOT_ASSISTANT_API_KEY and BOT_ASSISTANT_API_KEY_FILE are both set"},
		"assistant budget 0":    {map[string]string{"BOT_ASSISTANT_DAY_BUDGET_USD": "0"}, "BOT_ASSISTANT_DAY_BUDGET_USD must be a whole number from 1 to 100"},
		"assistant budget":      {map[string]string{"BOT_ASSISTANT_DAY_BUDGET_USD": "2.5"}, "BOT_ASSISTANT_DAY_BUDGET_USD must be a whole number"},
		"assistant messages":    {map[string]string{"BOT_ASSISTANT_PERSON_DAY_MESSAGES": "-1"}, "BOT_ASSISTANT_PERSON_DAY_MESSAGES must be a whole number from 0 to 10000"},
		"assistant changes":     {map[string]string{"BOT_ASSISTANT_PERSON_DAY_CHANGES": "0"}, "BOT_ASSISTANT_PERSON_DAY_CHANGES must be a whole number from 1 to 10000"},
		"assistant running":     {map[string]string{"BOT_ASSISTANT_RUNNING": "1001"}, "BOT_ASSISTANT_RUNNING must be a whole number from 1 to 1000"},
		"assistant person":      {map[string]string{"BOT_ASSISTANT_PERSON_DAY_USD": "0"}, "BOT_ASSISTANT_PERSON_DAY_USD must be an amount in US dollars above 0"},
		"assistant 30 days":     {map[string]string{"BOT_ASSISTANT_PERSON_30_DAYS_USD": "1,50"}, "BOT_ASSISTANT_PERSON_30_DAYS_USD must be an amount in US dollars above 0"},
		"assistant trial":       {map[string]string{"BOT_ASSISTANT_TRIAL": "no"}, "BOT_ASSISTANT_TRIAL must be on or off"},
		"assistant actions":     {map[string]string{"BOT_ASSISTANT_ACTIONS": "yes"}, "BOT_ASSISTANT_ACTIONS must be off, owner or on"},
		"files, no password":    {map[string]string{"BOT_FILES_PROJECT": "abcdefghijabcdefghij", "BOT_FILES_KEY": "sb_publishable_abcdefghij", "BOT_FILES_EMAIL": "f@example.com"}, "BOT_FILES_PASSWORD is missing"},
		"files, password only":  {map[string]string{"BOT_FILES_PASSWORD": "s3cret-key"}, "BOT_FILES_PROJECT must be"},
		"files, an address":     {map[string]string{"BOT_FILES_PROJECT": "abcdefghijabcdefghi.", "BOT_FILES_PASSWORD": "s3cret-key"}, "BOT_FILES_PROJECT must be"},
		"files, password twice": {map[string]string{"BOT_FILES_PASSWORD": "s3cret-key", "BOT_FILES_PASSWORD_FILE": "/etc/key"}, "are both set"},
		"no space for pictures": {map[string]string{"BOT_REPORT_PICTURES_TOTAL_MB": "0"}, "BOT_REPORT_PICTURES_TOTAL_MB must be a whole number"},
		"notices an hour":       {map[string]string{"BOT_API_MAIL_NOTICES_HOUR": "0"}, "BOT_API_MAIL_NOTICES_HOUR must be a whole number from 1 to 100000"},
		"notices a person":      {map[string]string{"BOT_API_MAIL_NOTICES_PERSON_DAY": "x"}, "BOT_API_MAIL_NOTICES_PERSON_DAY must be a whole number"},
		"problem gap":           {map[string]string{"BOT_API_MAIL_PROBLEM_GAP_MINUTES": "1441"}, "BOT_API_MAIL_PROBLEM_GAP_MINUTES must be a whole number from 1 to 1440"},
		"problem quiet":         {map[string]string{"BOT_API_MAIL_PROBLEM_QUIET_HOURS": "169"}, "BOT_API_MAIL_PROBLEM_QUIET_HOURS must be a whole number from 1 to 168"},
		"reports a day":         {map[string]string{"BOT_FEEDBACK_DAY_REPORTS": "0"}, "BOT_FEEDBACK_DAY_REPORTS must be a whole number from 1 to 10000"},
		"reports a person":      {map[string]string{"BOT_FEEDBACK_PERSON_DAY_REPORTS": "0"}, "BOT_FEEDBACK_PERSON_DAY_REPORTS must be a whole number from 1 to 1000"},
		"additions a person":    {map[string]string{"BOT_FEEDBACK_PERSON_DAY_ADDITIONS": "0"}, "BOT_FEEDBACK_PERSON_DAY_ADDITIONS must be a whole number from 1 to 1000"},
		"additions a report":    {map[string]string{"BOT_FEEDBACK_REPORT_ADDITIONS": "0"}, "BOT_FEEDBACK_REPORT_ADDITIONS must be a whole number from 1 to 1000"},
		"assistant, no console": {map[string]string{"BOT_ASSISTANT_API_KEY": "k", "BOT_API_CONSOLE_EMBED": "off", "BOT_API_RESEND_API_KEY": "", "BOT_API_ACCOUNT_SALT_FILE": "", "BOT_API_MAIL_FROM": "",
			"BOT_API_GOOGLE_CLIENT_ID": "id", "BOT_API_GOOGLE_CLIENT_SECRET": "s", "BOT_API_OAUTH_REDIRECT_URIS": "http://127.0.0.1/callback"}, "BOT_ASSISTANT_API_KEY needs BOT_API_CONSOLE_EMBED=on"},
		"cap 0":             {map[string]string{"BOT_API_MAIL_HOURLY_CAP": "0"}, "BOT_API_MAIL_HOURLY_CAP"},
		"cap too high":      {map[string]string{"BOT_API_MAIL_HOURLY_CAP": "100001"}, "BOT_API_MAIL_HOURLY_CAP"},
		"daily cap too low": {map[string]string{"BOT_API_MAIL_DAILY_CAP": "99"}, "BOT_API_MAIL_DAILY_CAP must be from 100"},
		"site key alone":    {map[string]string{"BOT_API_TURNSTILE_SITE_KEY": "site"}, "BOT_API_TURNSTILE_SECRET_KEY"},
		"secret key alone":  {map[string]string{"BOT_API_TURNSTILE_SECRET_KEY": "s3cret-key"}, "BOT_API_TURNSTILE_SITE_KEY"},
		"secret key twice":  {map[string]string{"BOT_API_TURNSTILE_SITE_KEY": "site", "BOT_API_TURNSTILE_SECRET_KEY": "s3cret-key", "BOT_API_TURNSTILE_SECRET_KEY_FILE": "/etc/key"}, "are both set"},
		"check, no email": {map[string]string{"BOT_API_TURNSTILE_SITE_KEY": "site", "BOT_API_TURNSTILE_SECRET_KEY": "s3cret-key", "BOT_API_ACCOUNT_SALT_FILE": "",
			"BOT_API_GOOGLE_CLIENT_ID": "id", "BOT_API_GOOGLE_CLIENT_SECRET": "s", "BOT_API_OAUTH_REDIRECT_URIS": "http://127.0.0.1/callback"}, "BOT_API_ACCOUNT_SALT"},
		"cap not a number": {map[string]string{"BOT_API_MAIL_HOURLY_CAP": "many"}, "BOT_API_MAIL_HOURLY_CAP"},
	} {
		_, err := load(c.changes)
		if err == nil || !strings.Contains(err.Error(), c.names) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoadMailSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte("0123456789abcdef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if key, err := LoadResendAPIKey("", path); err != nil || key != "0123456789abcdef" {
		t.Fatalf("key file: %v", err)
	}
	if salt, err := LoadAccountSalt("", path); err != nil || string(salt) != "0123456789abcdef" {
		t.Fatalf("salt file: %v", err)
	}
	if salt, err := LoadAccountSalt("0123456789abcdefg", ""); err != nil || len(salt) != 17 {
		t.Fatalf("salt value: %v", err)
	}
	if _, err := LoadAccountSalt("fifteen-letters", ""); err == nil || strings.Contains(err.Error(), "fifteen") {
		t.Fatalf("short salt: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadResendAPIKey("", path); err == nil {
		t.Fatal("a key file everyone can read was taken")
	}
}
