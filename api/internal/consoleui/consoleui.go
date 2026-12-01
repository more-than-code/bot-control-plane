// Package consoleui holds the console's static build, embedded in the API
// binary (api-v1 v1.65, docs/spec-console-embedded.md §4.3).
//
// In git, dist/ holds only a placeholder index.html, so the module builds and
// tests without Node. A release build copies console/build/ into dist/ before
// go build.
package consoleui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files is the console build, rooted at dist/.
func Files() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		// fs.Sub fails only on an invalid name; "dist" is valid.
		panic(err)
	}
	return sub
}
