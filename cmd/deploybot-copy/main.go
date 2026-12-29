// Command deploybot-copy is the program in the deploybot-copy image
// (build/docker/copy.Dockerfile). It does one side of one volume copy and
// exits.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/more-than-code/bot-control-plane/volumecopy"
)

func main() {
	// Before anything else: one side is read by strangers until the login.
	if err := volumecopy.DropRights(os.Getenv(volumecopy.EnvSide)); err != nil {
		fmt.Println("step rights")
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	code := volumecopy.Run(ctx, os.Getenv, os.Stdout)
	stop()
	os.Exit(code)
}
