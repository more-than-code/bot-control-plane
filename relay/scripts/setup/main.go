// Command setup prints relay-setup.sh of one release, for
// scripts/release-bundle.sh: go run ./relay/scripts/setup vX.Y.Z SHA256.
package main

import (
	"fmt"
	"os"

	"github.com/more-than-code/bot-control-plane/relay/scripts"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: setup vX.Y.Z SHA256")
		os.Exit(2)
	}
	text, err := scripts.Setup(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(text)
}
