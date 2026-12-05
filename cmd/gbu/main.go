// Command gbu backs up git repositories to the destinations its config names.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=<VERSION>".
var version = "dev"

const usage = `usage: gbu <command>

commands:
  version   print the gbu version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one gbu invocation and returns its exit code, so tests can drive it without a
// process.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "version" {
		if _, err := fmt.Fprint(stderr, usage); err != nil {
			return 1
		}
		return 2
	}
	if _, err := fmt.Fprintln(stdout, version); err != nil {
		return 1
	}
	return 0
}
