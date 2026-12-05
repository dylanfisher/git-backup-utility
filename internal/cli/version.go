package cli

import (
	"context"
	"flag"
)

// runVersion prints gbu's version.
func runVersion(_ context.Context, o Options, args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	if code, ok := parse(o, fs, "version", args); !ok {
		return code
	}
	return write(o.Stderr, o.Stdout, o.Version+"\n", ExitOK)
}
