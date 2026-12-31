package config

import (
	"maps"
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
		"BOT_FILES_ACCOUNT", "BOT_FILES_BUCKET", "BOT_FILES_ACCESS_KEY_ID", "BOT_FILES_SECRET_ACCESS_KEY"}; !slices.Equal(names, want) {
		t.Fatalf("settings that can be saved: %v", names)
	}
}

func TestWithSavedSetsEveryName(t *testing.T) {
	for _, g := range SavedGroups {
		for _, name := range g.Names {
			if name == AssistantActionsName {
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
	if c := (Config{AssistantAPIKeyFile: "/x"}); !c.Sets(agent) || (Config{AssistantModel: "m", AssistantTrialOff: true}).Sets(agent) {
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

// The storage before R2 (api-v1 v1.149): its names are not used, stop nothing
// and are named in one log line.
func TestRetiredFilesSettings(t *testing.T) {
	old := map[string]string{"BOT_FILES_PROJECT": "abcdefghijabcdefghij", "BOT_FILES_KEY": "x", "BOT_FILES_PASSWORD_FILE": "/etc/key"}
	getenv := func(name string) string { return old[name] }
	var c Config
	if err := c.loadFiles(getenv); err != nil || c.FilesConfigured() {
		t.Fatalf("%v, %v", err, c.FilesConfigured())
	}
	if got := RetiredFilesSet(getenv); !slices.Equal(got, []string{"BOT_FILES_PROJECT", "BOT_FILES_KEY", "BOT_FILES_PASSWORD_FILE"}) {
		t.Fatal(got)
	}
	group, _ := FindSavedGroup(SavedReportPictures)
	for _, name := range group.Retired {
		if _, ok := SavedGroupOf(name); ok {
			t.Errorf("%s can still be saved", name)
		}
	}
	good := map[string]string{FilesAccountName: strings.Repeat("0f", 16), FilesBucketName: "deploybot", FilesAccessKeyIDName: "a1.b-2_c", FilesSecretAccessKeyName: "s+/="}
	if err := group.Check(good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string][]string{
		FilesAccountName:         {strings.Repeat("0F", 16), strings.Repeat("0", 31), strings.Repeat("0", 33), "https://evil.example.com/abcdef0", strings.Repeat("0", 31) + "."},
		FilesBucketName:          {"ab", "Deploybot", "a.b", "-ab", "ab-", "a/b", strings.Repeat("a", 64)},
		FilesAccessKeyIDName:     {"a b", "a/b", "a,b", "é"},
		FilesSecretAccessKeyName: {"a b", "é"},
	} {
		for _, v := range bad {
			values := maps.Clone(good)
			values[name] = v
			if err := group.Check(values); err == nil || !strings.HasPrefix(err.Error(), name) || strings.Contains(err.Error(), v) {
				t.Errorf("%s %q: %v", name, v, err)
			}
		}
	}
}
