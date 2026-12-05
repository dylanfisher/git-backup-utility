package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/config"
)

// writeConfig writes the default config file's contents to f. A test replaces it with one that
// fails partway, which a real disk seldom does on demand.
var writeConfig = (*os.File).Write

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
	_, werr := writeConfig(f, config.DefaultFile())
	if err := errors.Join(werr, f.Close()); err != nil {
		// A partial file would make the next init refuse to run.
		return fail(o.Stderr, errors.Join(fmt.Errorf("write %s: %w", path, err), os.Remove(path)))
	}
	run := "gbu run"
	if *cfgFlag != "" {
		run += " --config " + shellQuote(path)
	}
	// Each command on its own line, so it can be copied into a shell as it is. A dry run reads
	// only the config and the listing, so it can't promise more than a list.
	return write(o.Stderr, o.Stdout, fmt.Sprintf(
		"Wrote %s.\nEdit it to add at least one source and one destination. Then, to list what it would back up:\n  %s --dry-run\nand to back up:\n  %s\n",
		path, run, run), ExitOK)
}

// shellQuote returns s as one word for a POSIX shell: as it is when every byte is one no shell
// treats specially, and otherwise in single quotes, with each single quote in s written as a
// closing quote, a backslash-escaped quote and an opening quote. = is quoted too, since zsh
// expands a word that starts with it.
func shellQuote(s string) string {
	safe := s != ""
	for i := 0; i < len(s) && safe; i++ {
		c := s[i]
		safe = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("@%+:,./_-", c) >= 0
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
