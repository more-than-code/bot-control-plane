package config

import (
	"strings"
	"testing"
)

// The KMS key is off, or set completely; a wrong value is refused by its name.
func TestKMSSettings(t *testing.T) {
	const (
		arn = "arn:aws:kms:ap-southeast-2:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"
		rec = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"
	)
	load := func(changes map[string]string) (Config, error) {
		env := map[string]string{
			"BOT_API_LISTEN": ":8090", "DATABASE_URL": "postgres://x", "BOT_API_GOOGLE_CLIENT_ID": "id",
			"BOT_API_GOOGLE_CLIENT_SECRET": "s", "BOT_API_DEVICE_VERIFICATION_URI": "http://127.0.0.1/device",
			"BOT_API_AGENT_WS_URL": "ws://127.0.0.1/agent/v1/ws", "BOT_API_OAUTH_REDIRECT_URIS": "http://127.0.0.1/cb",
			"BOT_KMS_KEY": arn, "BOT_KMS_ACCESS_KEY_ID": "marker-id", "BOT_KMS_SECRET_ACCESS_KEY": "marker-secret", "BOT_RECOVERY_RECIPIENT": rec,
		}
		for k, v := range changes {
			env[k] = v
		}
		return FromEnv(func(k string) string { return env[k] }, false)
	}
	cfg, err := load(nil)
	if err != nil || !cfg.KMSConfigured() || cfg.KMSCacheMinutes != DefaultKMSCacheMinutes {
		t.Fatalf("%+v %v", cfg.KMSCacheMinutes, err)
	}
	if cfg, err = load(map[string]string{"BOT_KMS_CACHE_MINUTES": "0"}); err != nil || cfg.KMSCacheMinutes != 0 {
		t.Fatalf("no memory: %d %v", cfg.KMSCacheMinutes, err)
	}
	none := map[string]string{"BOT_KMS_KEY": "", "BOT_KMS_ACCESS_KEY_ID": "", "BOT_KMS_SECRET_ACCESS_KEY": "", "BOT_RECOVERY_RECIPIENT": ""}
	if cfg, err = load(none); err != nil || cfg.KMSConfigured() {
		t.Fatalf("without: %v", err)
	}
	if _, err = load(map[string]string{"BOT_KMS_SECRET_ACCESS_KEY": "", "BOT_KMS_SECRET_ACCESS_KEY_FILE": "/etc/kms"}); err != nil {
		t.Fatalf("from a file: %v", err)
	}
	for name, set := range map[string]map[string]string{
		"BOT_KMS_KEY must":               {"BOT_KMS_KEY": "alias/deploybot"},
		"needs BOT_KMS_ACCESS_KEY_ID":    {"BOT_KMS_ACCESS_KEY_ID": ""},
		"needs BOT_KMS_SECRET":           {"BOT_KMS_SECRET_ACCESS_KEY": ""},
		"BOT_KMS_SECRET_ACCESS_KEY":      {"BOT_KMS_SECRET_ACCESS_KEY_FILE": "/etc/kms"},
		"needs BOT_RECOVERY_RECIPIENT":   {"BOT_RECOVERY_RECIPIENT": ""},
		"BOT_RECOVERY_RECIPIENT must":    {"BOT_RECOVERY_RECIPIENT": "age1marker"},
		"BOT_KMS_ACCESS_KEY_ID needs":    {"BOT_KMS_KEY": ""},
		"BOT_KMS_CACHE_MINUTES must be ": {"BOT_KMS_CACHE_MINUTES": "61"},
		"BOT_KMS_CACHE_MINUTES must":     {"BOT_KMS_CACHE_MINUTES": "5m"},
	} {
		if _, err := load(set); err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "marker") {
			t.Errorf("%v: %v", set, err)
		}
	}
}
