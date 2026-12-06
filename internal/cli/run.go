package cli

import (
	"context"
	"errors"
	"flag"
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

// StateFile is the name of the run state's file in the state folder (record 0006).
const StateFile = "state.json"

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
	cfg, code, ok := loadConfig(o, path, "nothing was backed up")
	if !ok {
		return code
	}
	started := o.Clock.Now()
	log := slog.New(slog.NewTextHandler(o.Stderr, nil))
	s, err := backUp(ctx, o, cfg, *dryRun, log)
	if errors.Is(err, lock.ErrLocked) {
		// The run that holds the lock runs the hooks for its own outcome.
		fail(o.Stderr, err)
		return ExitLocked
	}
	outcome, env := outcomeFailed, []string(nil)
	if err != nil {
		code = fail(o.Stderr, err)
		env = stoppedHookEnv(started, o.Clock.Now(), err)
	} else {
		outcome = runOutcome(s.Canceled, s.Failed())
		code = ExitOK
		if s.Failed() {
			code = ExitFailed
		}
		code = write(o.Stderr, o.Stdout, summary(s), code)
		env = runHookEnv(s)
	}
	// A dry run backs nothing up, so it runs no hook: a dead-man's-switch ping would report a
	// backup that didn't happen (record 0019). The hook runs after the summary is written,
	// so a slow one doesn't hold it back.
	if !*dryRun {
		if h, ok := pickHook(cfg.Hooks, outcome); ok {
			h.run(context.WithoutCancel(ctx), hookEnv(cfg, env), o.Stderr, log)
		}
	}
	return code
}

// backUp reads the config's credentials, starts git, creates gbu's folders and runs the backup.
func backUp(ctx context.Context, o Options, cfg config.Config, dryRun bool, log *slog.Logger) (core.Summary, error) {
	// Every credential is read before anything else, so a broken one stops the run with its
	// own error instead of failing each repo that needs it (record 0003).
	creds := o.Credentials(cfg, o.Env)
	for _, c := range cfg.Credentials {
		if _, err := creds.Resolve(ctx, c.Name); err != nil {
			return core.Summary{}, err
		}
	}
	opts, err := runOptions(o.Env, dryRun)
	if err != nil {
		return core.Summary{}, err
	}
	opts.Git, err = git.New(ctx, git.Options{Timeout: gitTimeout})
	if err != nil {
		return core.Summary{}, err
	}
	opts.Log = log
	opts.Credentials = creds
	opts.Sources, opts.Destinations = o.Build(cfg, opts.Git, creds, opts.Log)
	opts.Concurrency = cfg.Concurrency
	opts.RepackInterval = cfg.RepackInterval
	opts.ArchiveRetention = cfg.ArchiveRetention
	if !opts.DryRun {
		// The cache holds private repos' contents and the state folder will hold their names, so
		// both are the user's alone. Folders that exist keep their mode: the user chose it.
		for _, dir := range []string{opts.CacheRoot, filepath.Dir(opts.LockPath)} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return core.Summary{}, err
			}
		}
	}
	return core.Run(ctx, opts)
}

// runOptions returns the run's options that come from gbu's folders: the cache under the data
// folder, and the lock file and the run state in the state folder.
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
		StatePath: filepath.Join(state, StateFile),
		Clock:     clock.Real{},
		DryRun:    dryRun,
	}, nil
}
