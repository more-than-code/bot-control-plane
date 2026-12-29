// Command deploybot-relay opens approved sessions on hosts over SSH
// (docs/spec-ssh-relay.md, docs/relay.md). It runs on a server of its own.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/more-than-code/bot-control-plane/relay"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	code := relay.Main(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
