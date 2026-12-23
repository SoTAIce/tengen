package main

import (
	"fmt"
	"os"

	"narwhal/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "narwhal:", err)
		os.Exit(1)
	}
}
