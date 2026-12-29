package config

import (
	"slices"
	"strings"
	"testing"
)

// Settings saved in the console (api-v1 v1.118).

// The list is short on purpose: a new name needs the rule of
// docs/spec-server-keys-in-console.md, "What stays on the host, always".
func TestSavedGroupsAreTheApprovedOnes(t *testing.T) {
	var names []string
	for _, g := range SavedGroups {
		names = append(names, g.Names...)
	}
	if want := []string{"BOT_API_TURNSTILE_SITE_KEY", "BOT_API_TURNSTILE_SECRET_KEY", "BOT_API_AGENT_RELEASE_WEBHOOK_SECRET", "BOT_ASSISTANT_API_KEY", "BOT_ASSISTANT_ACTIONS",
		"BOT_FILES_PROJECT", "BOT_FILES_KEY", "BOT_FILES_EMAIL", "BOT_FILES_PASSWORD", "VISITOR_CHATS_DAY_USD"}; !slices.Equal(names, want) {
		t.Fatalf("settings that can be saved: %v", names)
	}
}

func TestWithSavedSetsEveryName(t *testing.T) {
	for _, g := range SavedGroups {
		for _, name := range g.Names {
			if name == AssistantActionsName || name == VisitorChatsDayName {
				continue // read where it is used, so a change needs no restart
			}
			if c := (Config{}).WithSaved(map[string]string{name: "x"}); !c.Sets(g) {
				t.Errorf("%s: the saved value is not used", name)
			}
		}
	}
	if c := (Config{}).WithSaved(map[string]string{"BOT_API_LISTEN": "x"}); c.Listen != "" {
		t.Fatal("a name outside the list was used")
	}
}

func TestHostSetsGroup(t *testing.T) {
	robot, _ := FindSavedGroup(SavedRobotCheck)
	hook, _ := FindSavedGroup(SavedAgentReleaseWebhook)
	for _, c := range []Config{{TurnstileSiteKey: "x"}, {TurnstileSecretKey: "x"}, {TurnstileSecretKeyFile: "/x"}} {
		if !c.Sets(robot) || c.Sets(hook) {
			t.Errorf("%+v", c)
		}
	}
	agent, _ := FindSavedGroup(SavedSupportAgent)
	if c := (Config{AssistantAPIKeyFile: "/x"}); !c.Sets(agent) || (Config{AssistantModel: "m", AssistantDayBudget: 3, AssistantTrialOff: true}).Sets(agent) {
		t.Error("support agent key")
	}
	if c := (Config{AgentReleaseWebhookSecretFile: "/x"}); c.Sets(robot) || !c.Sets(hook) {
		t.Error("webhook file")
	}
}

func TestSavedGroupCheck(t *testing.T) {
	hook, _ := FindSavedGroup(SavedAgentReleaseWebhook)
	const name = "BOT_API_AGENT_RELEASE_WEBHOOK_SECRET"
	for v, ok := range map[string]bool{
		strings.Repeat("q", 32): true, strings.Repeat("q", 512): true, strings.Repeat("q", 513): false,
		strings.Repeat("q", 31): false, "": false, strings.Repeat("q", 32) + "\r": false, strings.Repeat("q", 32) + "\xff": false,
		strings.Repeat("q", 32) + "\u0085": false,
	} {
		err := hook.Check(map[string]string{name: v})
		if (err == nil) != ok || err != nil && strings.Contains(err.Error(), "qq") {
			t.Errorf("%d bytes: %v", len(v), err)
		}
	}
	if hook.Check(map[string]string{name: strings.Repeat("q", 32), "x": "y"}) == nil || hook.Check(map[string]string{"x": "y"}) == nil {
		t.Error("another name was taken")
	}
}
