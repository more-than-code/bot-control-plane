// Package scripts holds the scripts of the relay's server and of its hosts,
// for the page that shows them. A value between @ signs is filled in there.
package scripts

import (
	_ "embed"
	"errors"
	"regexp"
	"strings"
)

//go:embed server-start.sh
var ServerStart string

//go:embed host-setup.sh
var HostSetup string

//go:embed host-remove.sh
var HostRemove string

// The two for the server that runs Deploybot itself.
//
//go:embed own-server-setup.sh
var OwnServerSetup string

//go:embed own-server-remove.sh
var OwnServerRemove string

//go:embed relay-setup.sh
var relaySetup string

//go:embed relay-setup.py
var relaySetupTool string

var (
	releasePattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Pattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Setup is relay-setup.sh of one release, whole in one file. sha256 is the
// one of that release's deploybot-relay-linux-amd64.
func Setup(version, sha256 string) (string, error) {
	if !releasePattern.MatchString(version) || !sha256Pattern.MatchString(sha256) {
		return "", errors.New("the setup script needs a release such as v1.2.3 and the SHA-256 of its relay program")
	}
	start := strings.NewReplacer("@VERSION@", version, "@SHA256@", sha256).Replace(ServerStart)
	return strings.NewReplacer(
		"@SETUP_VERSION@", version,
		"@SERVER_START@", strings.TrimSuffix(start, "\n"),
		"@TOOL@", strings.TrimSuffix(relaySetupTool, "\n"),
	).Replace(relaySetup), nil
}
