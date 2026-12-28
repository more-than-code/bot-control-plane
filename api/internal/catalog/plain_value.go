package catalog

import (
	"maps"
	"regexp"
	"strings"
)

// secretValueForms are values that are a secret whatever their key is called
// (api-v1 v1.128 rule 4): a private key, an address with a password, and
// tokens known by their form. Forms their issuer calls public are left out on
// purpose: a Stripe publishable key, a JWT such as a Supabase anon key, a
// Google browser key, an AWS access key ID, a Sentry DSN (a user and no
// password).
var secretValueForms = regexp.MustCompile(strings.Join([]string{
	`-----BEGIN [A-Z0-9 ]*PRIVATE KEY`, `\bAGE-SECRET-KEY-[A-Z0-9]+`,
	`(?i:\b[a-z][a-z0-9+.-]*://[^\s/?#:@]*:[^\s/?#]+@)`,
	`\bgh[pousr]_[A-Za-z0-9]{16,}`, `\bgithub_pat_[A-Za-z0-9_]{16,}`, `\bglpat-[A-Za-z0-9_-]{16,}`,
	`\bxox[a-z]-[A-Za-z0-9-]{10,}`, `\bxapp-[A-Za-z0-9-]{10,}`,
	`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{10,}`, `\bwhsec_[A-Za-z0-9+/=]{16,}`, `\bsk-[A-Za-z0-9_-]{32,}`,
	`\bnpm_[A-Za-z0-9]{30,}`, `\bdckr_(?:pat|oat)_[A-Za-z0-9_-]{16,}`,
	`\b(?:bot|dd)_[a-z]+_[A-Za-z0-9_-]{16,}`,
}, "|"))

// SecretValue reports a value that is clearly a secret. It knows forms, not
// meanings: a client secret of 40 plain characters passes.
func SecretValue(value string) bool {
	return secretValueForms.MatchString(value)
}

// WithEnv is img with one inline env key set, checked with the env rules of
// an entry edit. img keeps its own map.
func WithEnv(img Image, key, value string) (Image, error) {
	env := maps.Clone(img.Env)
	if env == nil {
		env = map[string]string{}
	}
	env[key] = value
	if err := validateEnv(env); err != nil {
		return Image{}, err
	}
	img.Env = env
	return img, nil
}
