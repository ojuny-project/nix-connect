package main

import (
	"fmt"
	"os"

	"github.com/ojuny-project/nix-connect/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, cli.Message(err))
		os.Exit(1)
	}
}
