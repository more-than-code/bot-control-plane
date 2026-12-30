package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The small copies of the pictures people send with a report (api-v1 v1.136,
// docs/spec-report-picture-copies.md), in a Cloudflare R2 bucket (v1.149,
// docs/spec-report-pictures-r2.md). Four settings say where their files are,
// all or none; two say how much space they may take.
const (
	FilesAccountName         = "BOT_FILES_ACCOUNT"
	FilesBucketName          = "BOT_FILES_BUCKET"
	FilesAccessKeyIDName     = "BOT_FILES_ACCESS_KEY_ID"
	FilesSecretAccessKeyName = "BOT_FILES_SECRET_ACCESS_KEY"

	pictureSpacePersonName = "BOT_REPORT_PICTURES_PERSON_MB"
	pictureSpaceAllName    = "BOT_REPORT_PICTURES_TOTAL_MB"

	DefaultPictureSpacePerson = 50
	DefaultPictureSpaceAll    = 2048
	maxPictureSpace           = 1 << 20 // a terabyte, so that no sum in bytes overflows
)

// retiredFilesNames are the settings of the storage before R2 (v1.136).
var retiredFilesNames = []string{"BOT_FILES_PROJECT", "BOT_FILES_KEY", "BOT_FILES_EMAIL", "BOT_FILES_PASSWORD"}

var (
	// The shapes of Cloudflare's account ids and of R2's bucket names.
	filesAccountRE     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	filesBucketRE      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
	filesAccessKeyIDRE = regexp.MustCompile(`^[!-+.0-~-]+$`) // visible, without / and ,
	filesSecretRE      = regexp.MustCompile(`^[!-~]+$`)
)

// FilesConfigured says whether the storage of the copies is set.
func (c Config) FilesConfigured() bool { return c.FilesAccount != "" }

// FilesEndpoint is the storage's address. The domain is fixed here: the
// account's id is the only part a setting chooses (spec-server-keys-in-console.md,
// rule 4).
func FilesEndpoint(account string) string {
	return "https://" + account + ".r2.cloudflarestorage.com"
}

// LoadFilesSecretAccessKey is the key's secret from BOT_FILES_SECRET_ACCESS_KEY
// (value) or BOT_FILES_SECRET_ACCESS_KEY_FILE (path).
func LoadFilesSecretAccessKey(value, path string) (string, error) {
	return loadSecretLine(value, path, FilesSecretAccessKeyName)
}

// RetiredFilesSet is the names of the storage before R2 that are still set.
// They are not used and do not stop the start.
func RetiredFilesSet(getenv func(string) string) []string {
	var set []string
	for _, name := range append(slices.Clone(retiredFilesNames), "BOT_FILES_PASSWORD_FILE") {
		if strings.TrimSpace(getenv(name)) != "" {
			set = append(set, name)
		}
	}
	return set
}

// checkFiles checks the settings that are not secret. No error holds a value.
func checkFiles(account, bucket, accessKeyID string) error {
	switch {
	case !filesAccountRE.MatchString(account):
		return errors.New(FilesAccountName + " must be a Cloudflare account's id: 32 characters of 0-9 and a-f")
	case !filesBucketRE.MatchString(bucket):
		return errors.New(FilesBucketName + " must be a bucket's name: 3 to 63 small letters, digits and -, starting and ending with a letter or digit")
	case !filesAccessKeyIDRE.MatchString(accessKeyID):
		return errors.New(FilesAccessKeyIDName + " must be the key's ID, without spaces")
	}
	return nil
}

func (c *Config) loadFiles(getenv func(string) string) error {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	c.FilesAccount, c.FilesBucket, c.FilesAccessKeyID = get(FilesAccountName), get(FilesBucketName), get(FilesAccessKeyIDName)
	c.FilesSecretAccessKey, c.FilesSecretAccessKeyFile = get(FilesSecretAccessKeyName), get(FilesSecretAccessKeyName+"_FILE")
	if c.FilesSecretAccessKey != "" && c.FilesSecretAccessKeyFile != "" {
		return fmt.Errorf("%s and %s_FILE are both set; set only one", FilesSecretAccessKeyName, FilesSecretAccessKeyName)
	}
	hasSecret := c.FilesSecretAccessKey != "" || c.FilesSecretAccessKeyFile != ""
	if c.FilesAccount != "" || c.FilesBucket != "" || c.FilesAccessKeyID != "" || hasSecret {
		if !hasSecret {
			return errors.New(FilesSecretAccessKeyName + " is missing: set all four BOT_FILES_ settings or none")
		}
		if err := checkFiles(c.FilesAccount, c.FilesBucket, c.FilesAccessKeyID); err != nil {
			return err
		}
	}
	for _, limit := range []struct {
		name string
		to   *int
	}{{pictureSpacePersonName, &c.PictureSpacePerson}, {pictureSpaceAllName, &c.PictureSpaceAll}} {
		if v := get(limit.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > maxPictureSpace {
				return fmt.Errorf("%s must be a whole number of megabytes from 1 to %d", limit.name, maxPictureSpace)
			}
			*limit.to = n
		}
	}
	return nil
}
