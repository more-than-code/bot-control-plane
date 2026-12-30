package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/more-than-code/bot-control-plane/api/internal/seal"
)

// Locked settings (docs/spec-keys-in-kms.md, "Settings"): a secret of the host's
// file may hold locked:v1:… instead of its value. The server opens it at its
// start with the KMS key, so neither the file nor `docker inspect` shows it.

// kmsLogin opens the others, so it can't be locked itself.
var kmsLogin = []string{"BOT_KMS_ACCESS_KEY_ID", "BOT_KMS_SECRET_ACCESS_KEY"}

// migrateURLName is the one setting that --migrate opens.
const migrateURLName = "BOT_API_MIGRATE_DATABASE_URL"

// LockableSettings are the settings that may be locked: every secret one but the
// login to AWS.
func LockableSettings() []string {
	var out []string
	for _, e := range settingEntries {
		if e.secret != nil && !slices.Contains(kmsLogin, e.name) {
			out = append(out, e.name)
		}
	}
	return out
}

// IsLocked reports whether value is the text of a locked setting.
func IsLocked(value string) bool {
	return strings.HasPrefix(strings.TrimSpace(value), seal.TextPrefix)
}

// LockedSettings are the settings that are locked now. migrateOnly looks at the
// one that --migrate needs. A locked text in any other setting is an error.
func LockedSettings(getenv func(string) string, migrateOnly bool) (map[string]seal.Sealed, error) {
	lockable := LockableSettings()
	if migrateOnly {
		lockable = []string{migrateURLName}
	} else {
		for _, e := range settingEntries {
			if !slices.Contains(lockable, e.name) && IsLocked(getenv(e.name)) {
				return nil, fmt.Errorf("%s can't be locked", e.name)
			}
		}
	}
	out := map[string]seal.Sealed{}
	for _, name := range lockable {
		text := strings.TrimSpace(getenv(name))
		if !IsLocked(text) {
			continue
		}
		v, ok := seal.ParseText(text)
		if !ok {
			return nil, fmt.Errorf("%s is locked, and its text is damaged", name)
		}
		out[name] = v
	}
	return out, nil
}

// WithValues is getenv with these values in place of its own.
func WithValues(getenv func(string) string, values map[string]string) func(string) string {
	return func(name string) string {
		if v, ok := values[name]; ok {
			return v
		}
		return getenv(name)
	}
}

// KMSFromEnv reads and checks the settings of the KMS key alone, which are in
// plain text always.
func KMSFromEnv(getenv func(string) string) (Config, error) {
	c := Config{}
	c.readKMS(getenv)
	return c, c.loadKeys(getenv)
}
