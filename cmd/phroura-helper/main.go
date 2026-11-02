// Command glaterm-helper is the helper glaterm deploys to the server as
// ~/.glaterm/bin/glaterm: the CLI coding agents call to use the terminal
// (docs/protocol.md §7).
package main

import (
	"os"

	"glaterm/internal/helper"
)

func main() { os.Exit(helper.Main(os.Args[1:], os.Stdout, os.Stderr)) }
