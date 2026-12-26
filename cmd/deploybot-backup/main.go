// Command deploybot-backup is the program in the deploybot-backup image
// (build/docker/backup.Dockerfile). It does one backup run and exits.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/more-than-code/bot-control-plane/backup"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	code := backup.Run(ctx, os.Getenv, os.Stdout)
	stop()
	os.Exit(code)
}
