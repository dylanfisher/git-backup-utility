package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// LockFile is the name of the run's lock file in the state folder (record 0004).
const LockFile = "run.lock"

// gitTimeout is the deadline for each git command. It is long enough for a first clone of a
// large repo over a slow link, and stops a hung fetch from blocking every scheduled run after
// it (record 0009).
const gitTimeout = 2 * time.Hour

// runRun backs up every repo the config lists, once, and prints the summary.
func runRun(ctx context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	dryRun := flags.Bool("dry-run", false, "list the repos and what would be backed up, and write nothing")
	if code, ok := parse(o, flags, "run [--dry-run] [--config <path>]", args); !ok {
		return code
	}
	path, err := configPath(*cfgFlag, o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	cfg, err := config.Load(path, o.Env)
	if errs := config.Errors(nil); errors.As(err, &errs) {
		return write(o.Stderr, o.Stderr, fmt.Sprintf("%v\ngbu: the config has %d %s; nothing was backed up\n",
			errs, len(errs), plural(len(errs), "problem")), ExitFailed)
	}
	if err != nil {
		return fail(o.Stderr, err)
	}
	// Every credential is read before anything else, so a broken one stops the run with its
	// own error instead of failing each repo that needs it (record 0003).
	creds := o.Credentials(cfg, o.Env)
	for _, c := range cfg.Credentials {
		if _, err := creds.Resolve(ctx, c.Name); err != nil {
			return fail(o.Stderr, err)
		}
	}
	opts, err := runOptions(o.Env, *dryRun)
	if err != nil {
		return fail(o.Stderr, err)
	}
	opts.Git, err = git.New(ctx, git.Options{Timeout: gitTimeout})
	if err != nil {
		return fail(o.Stderr, err)
	}
	opts.Log = slog.New(slog.NewTextHandler(o.Stderr, nil))
	opts.Credentials = creds
	opts.Sources, opts.Destinations = o.Build(cfg, opts.Git, creds, opts.Log)
	opts.Concurrency = cfg.Concurrency
	if !opts.DryRun {
		// The cache holds private repos' contents and the state folder will hold their names, so
		// both are the user's alone. Folders that exist keep their mode: the user chose it.
		for _, dir := range []string{opts.CacheRoot, filepath.Dir(opts.LockPath)} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return fail(o.Stderr, err)
			}
		}
	}

	s, err := core.Run(ctx, opts)
	if errors.Is(err, lock.ErrLocked) {
		fail(o.Stderr, err)
		return ExitLocked
	}
	if err != nil {
		return fail(o.Stderr, err)
	}
	code := ExitOK
	if s.Failed() {
		code = ExitFailed
	}
	return write(o.Stderr, o.Stdout, summary(s), code)
}

// runOptions returns the run's options that come from gbu's folders: the cache under the data
// folder and the lock file in the state folder.
func runOptions(env config.Env, dryRun bool) (core.RunOptions, error) {
	state, err := config.StateDir(env)
	if err != nil {
		return core.RunOptions{}, err
	}
	data, err := config.DataDir(env)
	if err != nil {
		return core.RunOptions{}, err
	}
	return core.RunOptions{
		CacheRoot: filepath.Join(data, "mirrors"),
		LockPath:  filepath.Join(state, LockFile),
		Clock:     clock.Real{},
		DryRun:    dryRun,
	}, nil
}
