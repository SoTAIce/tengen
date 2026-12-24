package main

import (
	"fmt"
	"os"

	"tengen/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "tengen:", err)
		os.Exit(1)
	}
}
