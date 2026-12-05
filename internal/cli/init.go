package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/dylanfisher/git-backup-utility/internal/config"
)

// runInit writes the default config file, from the key table in config, where run will look
// for it. It never overwrites a file: the user's config would be lost.
func runInit(_ context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	if code, ok := parse(o, flags, "init [--config <path>]", args); !ok {
		return code
	}
	path, err := configPath(*cfgFlag, o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	// 0700 and 0600: the folder and file are the user's own, and a config may later name
	// private repos.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fail(o.Stderr, fmt.Errorf("create the config folder: %w", err))
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		if info, serr := os.Stat(path); serr == nil && info.IsDir() {
			return fail(o.Stderr, fmt.Errorf("%s is a folder; give --config the path of a file", path))
		}
		return fail(o.Stderr, fmt.Errorf("%s already exists; edit it, or move it away and run \"gbu init\" again", path))
	}
	if err != nil {
		return fail(o.Stderr, fmt.Errorf("create the config file: %w", err))
	}
	_, werr := f.Write(config.DefaultFile())
	if err := errors.Join(werr, f.Close()); err != nil {
		// A partial file would make the next init refuse to run.
		return fail(o.Stderr, errors.Join(fmt.Errorf("write %s: %w", path, err), os.Remove(path)))
	}
	run := "gbu run"
	if *cfgFlag != "" {
		run += " --config " + path
	}
	// A dry run reads only the config and the listing, so it can't promise more than a list.
	return write(o.Stderr, o.Stdout, fmt.Sprintf(
		"Wrote %s.\nEdit it to add at least one source and one destination, then run %q to list what it would back up and %q to back up.\n",
		path, run+" --dry-run", run), ExitOK)
}
