package tools

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// howToWords are the snake_case words in a path that are not tools:
// arguments, result fields and states.
var howToWords = []string{
	"project_id", "org_id", "domain_id", "domain_pattern", "edge_on", "allow_project",
	"enrol_server_url", "console_url", "reveal_url", "github_url", "health_policy", "used_by",
	"org_restricted", "needs_root", "project_ids", "ssh_access", "remove_containers", "project_protected",
	"request_id",
}

var snakeWord = regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`)

// TestHowToPathsAndToolsMatch: a path names only tools that exist, and every
// tool is in a path, so a new tool cannot stay unknown to the agents that
// need it (DD ombo).
func TestHowToPathsAndToolsMatch(t *testing.T) {
	tools := listToolDescriptions(t)
	topics := howToTopics()
	named := map[string]bool{"how_to": true}
	for _, h := range howTos {
		if h.Goal == "" || len(h.Steps) == 0 || h.Person == "" {
			t.Errorf("%s: goal, steps and person are required", h.Topic)
		}
		text := strings.Join(append(slices.Clone(h.Steps), h.Person, h.Avoid), " ")
		if strings.Contains(text, "confirm") {
			named["confirm"] = true
		}
		for _, word := range snakeWord.FindAllString(text, -1) {
			switch {
			case tools[word] != "":
				named[word] = true
			case slices.Contains(topics, word) || slices.Contains(howToWords, word):
			default:
				t.Errorf("%s names %s, which is no tool, topic or known field", h.Topic, word)
			}
		}
	}
	for name := range tools {
		if !named[name] {
			t.Errorf("%s is in no how_to path: add it where it is the best way to a goal", name)
		}
	}
}

func TestHowToResults(t *testing.T) {
	list := howToResult("")
	if list.IsError {
		t.Fatalf("list: %s", toolText(t, list))
	}
	var all struct {
		Topics []struct{ Topic, Goal string }
		Rules  []string
	}
	decodeStructured(t, list.StructuredContent, &all)
	if len(all.Topics) != len(howTos) || len(all.Rules) == 0 {
		t.Fatalf("list %#v", all)
	}
	seen := map[string]bool{}
	for _, item := range all.Topics {
		if seen[item.Topic] {
			t.Errorf("topic %s twice", item.Topic)
		}
		seen[item.Topic] = true
		res := howToResult(item.Topic)
		var one struct {
			Topic, Goal, Person string
			Steps, Rules        []string
		}
		decodeStructured(t, res.StructuredContent, &one)
		if !slices.Contains(one.Rules, howToConfirmRule) {
			t.Errorf("%s does not say that confirm waits for the person's yes", item.Topic)
		}
		if res.IsError || one.Topic != item.Topic || one.Goal != item.Goal || len(one.Steps) == 0 || one.Person == "" || len(one.Rules) == 0 {
			t.Errorf("%s: %#v", item.Topic, one)
		}
	}
	bad := howToResult("nope")
	if !bad.IsError || !strings.Contains(toolText(t, bad), "new_app") {
		t.Fatalf("unknown topic: %s", toolText(t, bad))
	}
}

func decodeStructured(t *testing.T, from, to any) {
	t.Helper()
	raw, err := json.Marshal(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, to); err != nil {
		t.Fatal(err)
	}
}

// AI apps differ in what they show their model: some cut or drop the server
// instructions, some find tools only by searching their descriptions, some
// read only a result's JSON. So the pointer to how_to is in all three.
func TestHowToIsHardToMiss(t *testing.T) {
	const shownByAll = 512 // runes: some apps keep only the start
	head := []rune(instructionsBase())[:shownByAll]
	desc := listToolDescriptions(t)
	for where, text := range map[string]string{
		"instructions": string(head), "description": desc["how_to"], "best_way": howToHint,
	} {
		for _, want := range []string{"how_to", "browser", "screen control", "SSH", "terminal"} {
			if want == "how_to" && where == "description" {
				continue
			}
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q: %q", where, want, text)
			}
		}
	}
	for _, name := range []string{"list_projects", "list_orgs"} {
		if !strings.Contains(desc[name], "how_to") {
			t.Errorf("%s does not name how_to", name)
		}
	}
	got := withHowTo(json.RawMessage(`{"projects":[]}`))
	var body map[string]any
	if err := json.Unmarshal(got, &body); err != nil || body["best_way"] != howToHint || body["projects"] == nil {
		t.Fatalf("withHowTo %s: %v", got, err)
	}
	if got := withHowTo(json.RawMessage(`[1]`)); string(got) != `[1]` {
		t.Fatalf("withHowTo changed a list: %s", got)
	}
}

// Claude Code cuts a description at 4,096 characters.
func TestDescriptionsAreNotCut(t *testing.T) {
	const cutAt = 4096
	for name, d := range listToolDescriptions(t) {
		if n := utf8.RuneCountInString(d); n >= cutAt {
			t.Errorf("%s description is %d characters; keep it under %d", name, n, cutAt)
		}
	}
}

// The easier way stands before the harder one.
func TestDescriptionsPutTheBestWayFirst(t *testing.T) {
	desc := listToolDescriptions(t)
	for _, c := range []struct{ tool, first, then string }{
		{"host_policy_snippet", "Call propose_setup first", "runner.toml"},
		{"create_env_set", "never ask them to invent one", "placeholder"},
		{"request_env_value", "never ask the person to invent one", "they type or paste"},
	} {
		first, then := strings.Index(desc[c.tool], c.first), strings.Index(desc[c.tool], c.then)
		if first < 0 || then < 0 || first > then {
			t.Errorf("%s: %q must stand before %q: %q", c.tool, c.first, c.then, desc[c.tool])
		}
	}
}
