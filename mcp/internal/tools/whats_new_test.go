package tools

import (
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/more-than-code/product-kit/server/release"

	changelog "github.com/more-than-code/bot-control-plane"
)

// spec-update-awareness §2.3: whats_new is read-only and says it calls nothing.
func TestWhatsNewDescription(t *testing.T) {
	d, ok := listToolDescriptions(t)["whats_new"]
	if !ok {
		t.Fatal("whats_new not registered")
	}
	for _, phrase := range []string{"newest first", "count is 1–10 (default 3)", "Does not contact any host or call the API"} {
		if !strings.Contains(d, phrase) {
			t.Errorf("description %q missing %q", d, phrase)
		}
	}
}

func TestInstructionsNameVersionAndNewestItems(t *testing.T) {
	latest, ok := changelog.Latest()
	if !ok {
		t.Fatal("changelog did not parse")
	}
	got := Instructions()
	if n := utf8.RuneCountInString(got); n > instructionsRunes {
		t.Fatalf("instructions are %d runes; keep them to %d", n, instructionsRunes)
	}
	if !strings.HasPrefix(got, "Deploybot ") {
		t.Fatalf("instructions start %q", got)
	}
	items := latest.Items
	if len(items) > instructionsItems {
		items = items[:instructionsItems]
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = strings.TrimRight(item, ".")
	}
	want := " Server v" + latest.Version + " (" + latest.Date + "). New in this release: " + strings.Join(parts, "; ") + ". Call whats_new for the full list."
	if !strings.HasSuffix(got, want) {
		t.Fatalf("instructions\n got %q\nwant suffix %q", got, want)
	}
	if len(latest.Items) > instructionsItems && strings.Contains(got, strings.TrimRight(latest.Items[instructionsItems], ".")) {
		t.Fatalf("instructions carry more than %d items", instructionsItems)
	}
}

// The Unreleased section becomes the next release's instructions, so a PR
// that adds a long bullet at the top fails here, not at the release gate
// (DD zcrr). The version and date stand in for the next release's.
func TestUnreleasedInstructionsFitTheCap(t *testing.T) {
	raw, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	rs, err := release.Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) == 0 || rs[0].Version != release.Unreleased {
		return
	}
	got := instructionsFor("0.99.99", "2099-12-31", release.Highlights(rs[0], instructionsItems))
	if n := utf8.RuneCountInString(got); n > instructionsRunes {
		t.Fatalf("released as it stands, the instructions would be %d runes (cap %d): shorten the first %d Unreleased bullets in CHANGELOG.md", n, instructionsRunes, instructionsItems)
	}
}

func TestSummarizeWhatsNew(t *testing.T) {
	got := summarizeWhatsNew("0.2.37", []changelog.Entry{
		{Version: "0.2.37", Date: "2026-11-17", Items: []string{"A.", "B `x`."}},
		{Version: "0.2.36", Date: "2026-11-16", Items: []string{"C."}},
	})
	want := "Deploybot server v0.2.37\n\nv0.2.37 (2026-11-17)\n- A.\n- B `x`.\n\nv0.2.36 (2026-11-16)\n- C."
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	long := summarizeWhatsNew("1.0.0", []changelog.Entry{{Version: "1.0.0", Date: "2026-11-17\n", Items: []string{strings.Repeat("x", 400)}}})
	if strings.Contains(long, "2026-11-17\n") || strings.Contains(long, strings.Repeat("x", 300)) || !strings.Contains(long, strings.Repeat("x", 299)+"…") {
		t.Fatalf("summary not clamped: %q", long)
	}
}

// api-v1 v1.34 item 3: list_hosts names the newer agent for a host that has one.
func TestSummarizeHostsAgentUpdate(t *testing.T) {
	payload := []byte(`{"items":[
		{"name":"pi1","status":"online","access_level":"deploy","agent_version":"0.2.9","latest_agent_version":"0.2.10","update_available":true},
		{"name":"pi2","status":"online","access_level":"metrics","agent_version":"0.2.10","latest_agent_version":"0.2.10","update_available":false},
		{"name":"pi3","status":"online","agent_version":"0.2.9","latest_agent_version":null,"update_available":false},
		{"name":"pi4","status":"online","agent_version":"0.2.9"}
	]}`)
	want := "4 hosts: pi1 online (deploy) (agent update available: 0.2.10), pi2 online (metrics), pi3 online, pi4 online"
	if got := summarizeHosts(payload, false); got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	org := []byte(`{"items":[{"name":"pi1","status":"online","access_level":null,"latest_agent_version":"1.0.0","update_available":true}]}`)
	if got, want := summarizeHosts(org, true), "1 hosts: pi1 online (agent update available: 1.0.0)"; got != want {
		t.Fatalf("org got %q", got)
	}
}

// TestInstructionsNameRequestToolsAndLinkFields: the instructions send the
// agent to the link-making tools (DD 47fs) and name every field a link for
// the person is in (DD 9h8s).
func TestInstructionsNameRequestToolsAndLinkFields(t *testing.T) {
	got := Instructions()
	for _, want := range []string{"request_env_value", "request_file", "connect_registry", "propose_setup", "console_url", "url (", "github_url", "never write out console steps"} {
		if !strings.Contains(got, want) {
			t.Errorf("instructions lack %q", want)
		}
	}
}
