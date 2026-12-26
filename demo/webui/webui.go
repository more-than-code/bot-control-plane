// Package webui holds the demo page's static build, embedded in the server
// binary (docs/spec-public-demo.md).
//
// In git, dist/ holds only a placeholder index.html, so the module builds and
// tests without Node. A release build copies demo/web/build/ into dist/ before
// go build (scripts/build-console-embed.sh).
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files is the page's build, rooted at dist/.
func Files() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		// fs.Sub fails only on an invalid name; "dist" is valid.
		panic(err)
	}
	return sub
}
