// Package changelog reads CHANGELOG.md, embedded at build time, so the MCP
// server and its whats_new tool name the same releases the console shows
// (spec-update-awareness §2). The file is parsed once at init by the kit's
// release parser (product-kit server/release, the one changelog format of
// every product). A malformed file leaves the package empty instead of
// stopping a server; its test fails.
package changelog

import (
	_ "embed"
	"errors"
	"fmt"

	"github.com/more-than-code/product-kit/server/release"
)

//go:embed CHANGELOG.md
var raw string

// Entry is one release: its version (X.Y.Z, no leading v), its date
// (YYYY-MM-DD) and its bullets, as written. It is the shape of MCP
// whats_new and the release notifications.
type Entry struct {
	Version string   `json:"version"`
	Date    string   `json:"date"`
	Items   []string `json:"items"`
}

var (
	// entries are the released versions, newest first: an "## Unreleased"
	// section is not a release and is left out.
	entries  []Entry
	parseErr error
)

func init() {
	entries, parseErr = Parse(raw)
}

// Err is the embedded file's parse error, nil when it parsed.
func Err() error { return parseErr }

// Version is the newest release's version, or "unknown" when the file did
// not parse.
func Version() string {
	if len(entries) == 0 {
		return "unknown"
	}
	return entries[0].Version
}

// Latest is the newest release. ok is false when the file did not parse.
func Latest() (Entry, bool) {
	if len(entries) == 0 {
		return Entry{}, false
	}
	return copyEntry(entries[0]), true
}

// Entries returns up to n releases, newest first.
func Entries(n int) []Entry {
	if n > len(entries) {
		n = len(entries)
	}
	out := make([]Entry, 0, max(n, 0))
	for i := 0; i < n; i++ {
		out = append(out, copyEntry(entries[i]))
	}
	return out
}

// Highlights is the newest release's first n changes joined with "; ",
// each without its closing full stop (the MCP instructions line).
func Highlights(n int) string {
	if len(entries) == 0 {
		return ""
	}
	e := entries[0]
	return release.Highlights(release.Release{Version: e.Version, Date: e.Date, Changes: e.Items}, n)
}

func copyEntry(e Entry) Entry {
	e.Items = append([]string(nil), e.Items...)
	return e
}

// Parse reads the kit's changelog format and returns the released versions,
// newest first. Deploybot names its releases by semantic version only, so a
// release name such as release-2026-12-06c is refused here.
func Parse(text string) ([]Entry, error) {
	rs, err := release.Parse(text)
	if err != nil {
		return nil, err
	}
	released := release.Released(rs, -1)
	if len(released) == 0 {
		return nil, errNoRelease
	}
	out := make([]Entry, 0, len(released))
	for _, r := range released {
		if !r.Semver() {
			return nil, fmt.Errorf("%s: Deploybot releases are named vX.Y.Z", r.Title())
		}
		out = append(out, Entry{Version: r.Version, Date: r.Date, Items: r.Changes})
	}
	return out, nil
}

var errNoRelease = errors.New("no release headings")
