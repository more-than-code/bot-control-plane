// Command deploybot-relay opens approved sessions on hosts over SSH
// (docs/spec-ssh-relay.md, docs/relay.md). It runs on a server of its own.
// `deploybot-relay run-approved` is the part that runs on Deploybot's own server
// (docs/spec-ssh-own-server.md).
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
	code := run(ctx, os.Args[1:])
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string) int {
	if len(args) == 1 {
		switch args[0] {
		case "run-approved":
			return relay.RunApproved(ctx, os.Stdin, os.Stdout, os.Stderr)
		case "check-own-server":
			return relay.CheckOwnServer(os.Stdout, os.Stderr)
		}
	}
	return relay.Main(ctx, args, os.Stdout, os.Stderr)
}
