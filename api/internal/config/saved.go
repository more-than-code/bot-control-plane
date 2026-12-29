package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/more-than-code/product-kit/server/usage/price"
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
	SavedVisitorChats        = "visitor-chats"
)

// AssistantAPIKeyName is the support agent's model key.
const AssistantAPIKeyName = "BOT_ASSISTANT_API_KEY"

// VisitorChatsDayName is what the visitors' chats may cost in a day, in US
// dollars (api-v1 v1.138, docs/spec-visitor-chat-limit-page.md). It is no
// setting of this process: the demo server asks for it.
const VisitorChatsDayName = "VISITOR_CHATS_DAY_USD"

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
}

// SavedGroups is the whole list.
var SavedGroups = []SavedGroup{
	{SavedRobotCheck, []string{"BOT_API_TURNSTILE_SITE_KEY", "BOT_API_TURNSTILE_SECRET_KEY"}},
	{SavedAgentReleaseWebhook, []string{agentReleaseWebhookName}},
	{SavedSupportAgent, []string{AssistantAPIKeyName}},
	{SavedAssistantActions, []string{AssistantActionsName}},
	{SavedReportPictures, []string{FilesProjectName, FilesKeyName, FilesEmailName, FilesPasswordName}},
	{SavedVisitorChats, []string{VisitorChatsDayName}},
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
		return checkFiles(values[FilesProjectName], values[FilesKeyName], values[FilesEmailName])
	}
	if g.ID == SavedAssistantActions && !validAssistantActions(values[AssistantActionsName]) {
		return errors.New(AssistantActionsName + " must be off, owner or on")
	}
	if g.ID == SavedVisitorChats {
		if _, err := price.ParseUSD(values[VisitorChatsDayName]); err != nil {
			return errors.New(VisitorChatsDayName + " must be an amount in US dollars, such as 5 or 2.50")
		}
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
// and that the host does not set their groups. AssistantActions and the visitors'
// chats' amount are not among them: they are read where they are used, so a
// change needs no restart.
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
		case FilesProjectName:
			c.FilesProject = v
		case FilesKeyName:
			c.FilesKey = v
		case FilesEmailName:
			c.FilesEmail = v
		case FilesPasswordName:
			c.FilesPassword = v
		}
	}
	return c
}
