package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Settings the owner may save in the console (api-v1 v1.118,
// docs/spec-server-keys-in-console.md). A name joins this list only by the rule
// in that spec, "What stays on the host, always", in its own reviewed change.

// The groups. A group is saved, cleared and used as a whole.
const (
	SavedRobotCheck          = "robot-check"
	SavedAgentReleaseWebhook = "agent-release-webhook"
	SavedSupportAgent        = "support-agent"
	SavedAssistantActions    = "assistant-actions"
	SavedReportPictures      = "report-pictures"
)

// AssistantAPIKeyName is the support agent's model key.
const AssistantAPIKeyName = "BOT_ASSISTANT_API_KEY"

// AssistantActionsName is who the support agent may prepare changes for
// (api-v1 v1.124, docs/spec-deploy-agent.md, D12), and its values.
const (
	AssistantActionsName  = "BOT_ASSISTANT_ACTIONS"
	AssistantActionsOff   = "off"
	AssistantActionsOwner = "owner"
	AssistantActionsOn    = "on"
)

func validAssistantActions(v string) bool {
	return v == AssistantActionsOff || v == AssistantActionsOwner || v == AssistantActionsOn
}

// maxSavedValue is the longest saved value, in bytes.
const maxSavedValue = 512

// SavedGroup is the settings that are saved together.
type SavedGroup struct {
	ID    string
	Names []string
	// Retired are names the group had before. A value saved under one is not
	// read, and the next save or clear of the group deletes it.
	Retired []string
}

// SavedGroups is the whole list.
var SavedGroups = []SavedGroup{
	{ID: SavedRobotCheck, Names: []string{"BOT_API_TURNSTILE_SITE_KEY", "BOT_API_TURNSTILE_SECRET_KEY"}},
	{ID: SavedAgentReleaseWebhook, Names: []string{agentReleaseWebhookName}},
	{ID: SavedSupportAgent, Names: []string{AssistantAPIKeyName}},
	{ID: SavedAssistantActions, Names: []string{AssistantActionsName}},
	{ID: SavedReportPictures, Names: []string{FilesAccountName, FilesBucketName, FilesAccessKeyIDName, FilesSecretAccessKeyName}, Retired: retiredFilesNames},
}

// FindSavedGroup is the group with id.
func FindSavedGroup(id string) (SavedGroup, bool) {
	for _, g := range SavedGroups {
		if g.ID == id {
			return g, true
		}
	}
	return SavedGroup{}, false
}

// SavedGroupOf is the group that name belongs to.
func SavedGroupOf(name string) (SavedGroup, bool) {
	for _, g := range SavedGroups {
		for _, n := range g.Names {
			if n == name {
				return g, true
			}
		}
	}
	return SavedGroup{}, false
}

// Check refuses values that are not exactly the group's names, each with a
// value the server can start with. An error names the setting, never a value.
func (g SavedGroup) Check(values map[string]string) error {
	if len(values) != len(g.Names) {
		return errors.New("send every setting of the group: " + strings.Join(g.Names, ", "))
	}
	for _, name := range g.Names {
		v, ok := values[name]
		switch {
		case !ok || v == "":
			return errors.New(name + " is missing")
		case len(v) > maxSavedValue:
			return fmt.Errorf("%s is longer than %d bytes", name, maxSavedValue)
		case !utf8.ValidString(v) || strings.ContainsFunc(v, unicode.IsControl):
			return errors.New(name + " has a line break or another control character")
		}
	}
	if g.ID == SavedAgentReleaseWebhook {
		_, err := LoadAgentReleaseWebhookSecret(values[agentReleaseWebhookName], "")
		return err
	}
	if g.ID == SavedReportPictures {
		if !filesSecretRE.MatchString(values[FilesSecretAccessKeyName]) {
			return errors.New(FilesSecretAccessKeyName + " must be the key's secret, without spaces")
		}
		return checkFiles(values[FilesAccountName], values[FilesBucketName], values[FilesAccessKeyIDName])
	}
	if g.ID == SavedAssistantActions && !validAssistantActions(values[AssistantActionsName]) {
		return errors.New(AssistantActionsName + " must be off, owner or on")
	}
	return nil
}

// Sets reports whether c sets any setting of the group, as a value or a file.
func (c Config) Sets(g SavedGroup) bool {
	for _, s := range c.Settings() {
		if got, ok := SavedGroupOf(s.Name); ok && got.ID == g.ID && s.Set {
			return true
		}
	}
	return false
}

// WithSaved is c with the saved values in place. The caller has checked them
// and that the host does not set their groups. AssistantActions is not among
// them: it is read where it is used, so a change needs no restart.
func (c Config) WithSaved(values map[string]string) Config {
	for name, v := range values {
		switch name {
		case "BOT_API_TURNSTILE_SITE_KEY":
			c.TurnstileSiteKey = v
		case "BOT_API_TURNSTILE_SECRET_KEY":
			c.TurnstileSecretKey = v
		case agentReleaseWebhookName:
			c.AgentReleaseWebhookSecret = v
		case AssistantAPIKeyName:
			c.AssistantAPIKey = v
		case FilesAccountName:
			c.FilesAccount = v
		case FilesBucketName:
			c.FilesBucket = v
		case FilesAccessKeyIDName:
			c.FilesAccessKeyID = v
		case FilesSecretAccessKeyName:
			c.FilesSecretAccessKey = v
		}
	}
	return c
}
