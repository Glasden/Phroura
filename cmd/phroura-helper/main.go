// Command phroura-helper is the helper Phroura deploys to the server as
// ~/.phroura/bin/phroura: the CLI coding agents call to use the terminal
// (docs/protocol.md §7).
package main

import (
	"os"

	"phroura/internal/helper"
)

func main() { os.Exit(helper.Main(os.Args[1:], os.Stdout, os.Stderr)) }
