package config

import (
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
)

// The small copies of the pictures people send with a report (api-v1 v1.136,
// docs/spec-report-picture-copies.md). Four settings say where their files are,
// all or none; two say how much space they may take.
const (
	FilesProjectName  = "BOT_FILES_PROJECT"
	FilesKeyName      = "BOT_FILES_KEY"
	FilesEmailName    = "BOT_FILES_EMAIL"
	FilesPasswordName = "BOT_FILES_PASSWORD"

	pictureSpacePersonName = "BOT_REPORT_PICTURES_PERSON_MB"
	pictureSpaceAllName    = "BOT_REPORT_PICTURES_TOTAL_MB"

	DefaultPictureSpacePerson = 50
	DefaultPictureSpaceAll    = 2048
	maxPictureSpace           = 1 << 20 // a terabyte, so that no sum in bytes overflows
)

var (
	filesProjectRE = regexp.MustCompile(`^[a-z]{20}$`)
	filesKeyRE     = regexp.MustCompile(`^sb_publishable_[A-Za-z0-9_-]{10,200}$`)
)

// FilesConfigured says whether the storage of the copies is set.
func (c Config) FilesConfigured() bool { return c.FilesProject != "" }

// FilesURL is the storage's address. The domain is fixed here: the project's id
// is the only part a setting chooses (spec-server-keys-in-console.md, rule 4).
func FilesURL(project string) string { return "https://" + project + ".supabase.co" }

// LoadFilesPassword is the account's password from BOT_FILES_PASSWORD (value)
// or BOT_FILES_PASSWORD_FILE (path).
func LoadFilesPassword(value, path string) (string, error) {
	return loadSecretLine(value, path, FilesPasswordName)
}

// checkFiles checks the settings that are not secret. No error holds a value.
func checkFiles(project, key, email string) error {
	if !filesProjectRE.MatchString(project) {
		return errors.New(FilesProjectName + " must be a Supabase project's id: 20 small letters")
	}
	if !filesKeyRE.MatchString(key) {
		return errors.New(FilesKeyName + " must be the project's publishable key (sb_publishable_…)")
	}
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return errors.New(FilesEmailName + " must be one email address")
	}
	return nil
}

func (c *Config) loadFiles(getenv func(string) string) error {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	c.FilesProject, c.FilesKey, c.FilesEmail = get(FilesProjectName), get(FilesKeyName), get(FilesEmailName)
	c.FilesPassword, c.FilesPasswordFile = get(FilesPasswordName), get(FilesPasswordName+"_FILE")
	if c.FilesPassword != "" && c.FilesPasswordFile != "" {
		return fmt.Errorf("%s and %s_FILE are both set; set only one", FilesPasswordName, FilesPasswordName)
	}
	hasPassword := c.FilesPassword != "" || c.FilesPasswordFile != ""
	if c.FilesProject != "" || c.FilesKey != "" || c.FilesEmail != "" || hasPassword {
		if !hasPassword {
			return errors.New(FilesPasswordName + " is missing: set all four BOT_FILES_ settings or none")
		}
		if err := checkFiles(c.FilesProject, c.FilesKey, c.FilesEmail); err != nil {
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
