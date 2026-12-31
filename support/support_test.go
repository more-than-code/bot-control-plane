package support

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/anthropics/anthropic-sdk-go/v2"
)

func TestErrorKindTellsNothingOfTheMessage(t *testing.T) {
	refused := &sdk.Error{StatusCode: http.StatusUnauthorized}
	for err, want := range map[error]any{refused: http.StatusUnauthorized, context.DeadlineExceeded: "deadline", errors.New("private"): "other"} {
		if got := ErrorKind(err); got != want {
			t.Errorf("%v, want %v", got, want)
		}
	}
}

func TestFeatureTopicFollowsTheFacts(t *testing.T) {
	got := featureTopic("# X\n\n## Features\n\n- Safety: Audit log; A new thing (with; details).\n- Teams: Roles.\n\n## Components\n\nOther")
	if !strings.HasSuffix(got, "They are: Safety: Audit log, A new thing | Teams: Roles") {
		t.Error(got)
	}
	for _, want := range []string{"the SSH relay", "Scheduled backups", "Public addresses", "SQL", "File copy"} {
		if !strings.Contains(FeatureTopic(), want) {
			t.Errorf("the topic does not name %q: %s", want, FeatureTopic())
		}
	}
}

// "what is SELinux" was refused on the docs page that names it (DD ao0y). The
// words of the site's docs are in the topic, and so is the way people ask.
func TestBasicsTopicTakesTheWordsOfOurPages(t *testing.T) {
	for _, want := range []string{`"what is ..."`, "without the name Deploybot", "in any language", "every other word of this kind",
		"SELinux", "systemd", "kernel", "Linux and its distributions", "Docker", "ARM64", "SSH", "DNS", "HTTPS", "proxies", "passkeys", "MCP"} {
		if !strings.Contains(BasicsTopic, want) {
			t.Errorf("the topic does not say %q", want)
		}
	}
	if strings.Contains(BasicsTopic, ";") {
		t.Error("the check puts a ; between topics, so none may hold one")
	}
}
