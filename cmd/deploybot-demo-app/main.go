// Command deploybot-demo-app is the sample app of the public demo, the only
// program in the image ghcr.io/more-than-code/deploybot-demo-app
// (build/docker/demo-app.Dockerfile, package demo/app).
package main

import (
	"context"
	"os"

	"github.com/more-than-code/bot-control-plane/demo/app"
)

// version is v1, v2 or broken, set when the image is built
// (-ldflags "-X main.version=v1").
var version string

func main() {
	os.Exit(app.Main(context.Background(), version, os.Args[1:], os.Stdout))
}
