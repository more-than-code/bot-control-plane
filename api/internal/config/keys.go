package config

import (
	"fmt"
	"strconv"
	"strings"

	"filippo.io/age"

	"github.com/more-than-code/bot-control-plane/api/internal/kms"
)

// The AWS KMS key that locks the server's stored secrets, and the recovery key
// beside it (docs/spec-keys-in-kms.md, "Settings").
const (
	kmsCacheMinutesName = "BOT_KMS_CACHE_MINUTES"

	// DefaultKMSCacheMinutes is how long an opened small key stays in memory.
	DefaultKMSCacheMinutes = 5
	// maxKMSCacheMinutes: after the key is disabled in AWS, secrets still open
	// for this long.
	maxKMSCacheMinutes = 60
)

// KMSConfigured reports whether the server has a KMS key.
func (c Config) KMSConfigured() bool { return c.KMSKey != "" }

func (c *Config) readKMS(getenv func(string) string) {
	c.KMSKey = strings.TrimSpace(getenv("BOT_KMS_KEY"))
	c.KMSAccessKeyID = strings.TrimSpace(getenv("BOT_KMS_ACCESS_KEY_ID"))
	c.KMSSecret = strings.TrimSpace(getenv("BOT_KMS_SECRET_ACCESS_KEY"))
	c.KMSSecretFile = strings.TrimSpace(getenv("BOT_KMS_SECRET_ACCESS_KEY_FILE"))
	c.RecoveryRecipient = strings.TrimSpace(getenv("BOT_RECOVERY_RECIPIENT"))
	c.KMSCacheMinutes = DefaultKMSCacheMinutes
}

// loadKeys checks what readKMS read.
func (c *Config) loadKeys(getenv func(string) string) error {
	if v := strings.TrimSpace(getenv(kmsCacheMinutesName)); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > maxKMSCacheMinutes {
			return fmt.Errorf("%s must be a whole number from 0 to %d", kmsCacheMinutesName, maxKMSCacheMinutes)
		}
		c.KMSCacheMinutes = n
	}
	if !c.KMSConfigured() {
		for _, set := range [][2]string{{"BOT_KMS_ACCESS_KEY_ID", c.KMSAccessKeyID}, {"BOT_KMS_SECRET_ACCESS_KEY", c.KMSSecret + c.KMSSecretFile}, {"BOT_RECOVERY_RECIPIENT", c.RecoveryRecipient}} {
			if set[1] != "" {
				return fmt.Errorf("%s needs BOT_KMS_KEY", set[0])
			}
		}
		return nil
	}
	if !kms.ValidKey(c.KMSKey) {
		return fmt.Errorf("BOT_KMS_KEY must be the full name (ARN) of a KMS key, arn:aws:kms:<region>:<account>:key/<id>")
	}
	switch {
	case c.KMSAccessKeyID == "":
		return fmt.Errorf("BOT_KMS_KEY needs BOT_KMS_ACCESS_KEY_ID")
	case c.KMSSecret == "" && c.KMSSecretFile == "":
		return fmt.Errorf("BOT_KMS_KEY needs BOT_KMS_SECRET_ACCESS_KEY or BOT_KMS_SECRET_ACCESS_KEY_FILE")
	case c.RecoveryRecipient == "":
		return fmt.Errorf("BOT_KMS_KEY needs BOT_RECOVERY_RECIPIENT, so that the secrets open without AWS too")
	}
	if _, err := age.ParseX25519Recipient(c.RecoveryRecipient); err != nil {
		return fmt.Errorf("BOT_RECOVERY_RECIPIENT must be the public half of an age key, age1...")
	}
	return nil
}

// LoadKMSSecret is the secret half of the login to AWS, from
// BOT_KMS_SECRET_ACCESS_KEY (value) or BOT_KMS_SECRET_ACCESS_KEY_FILE (path).
func LoadKMSSecret(value, path string) (string, error) {
	return loadSecretLine(value, path, "BOT_KMS_SECRET_ACCESS_KEY")
}
