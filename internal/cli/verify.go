package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// runVerify checks the cache copy and each destination's copy of every repo the run state
// records, and prints a line per copy (record 0021). It holds the run lock, so it never reads a
// cache a run is writing, and exits 1 when any copy fails.
func runVerify(ctx context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("verify", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	if code, ok := parse(o, flags, "verify [--config <path>]", args); !ok {
		return code
	}
	path, err := configPath(*cfgFlag, o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	cfg, code, ok := loadConfig(o, path, "nothing was checked")
	if !ok {
		return code
	}
	opts, err := runOptions(o.Env, false)
	if err != nil {
		return fail(o.Stderr, err)
	}
	l, err := lock.Acquire(opts.LockPath)
	if errors.Is(err, lock.ErrLocked) {
		fail(o.Stderr, err)
		return ExitLocked
	} else if err != nil {
		return fail(o.Stderr, err)
	}
	defer func() {
		if err := l.Release(); err != nil {
			fail(o.Stderr, err)
		}
	}()
	st, err := core.ReadState(opts.StatePath)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && st.LastRun == nil:
		return write(o.Stderr, o.Stdout, fmt.Sprintf("verify failed: no run has been recorded in %s, so "+
			"nothing is known to check; run \"gbu run\" first\n", opts.StatePath), ExitFailed)
	case errors.Is(err, core.ErrStateMismatch):
		return write(o.Stderr, o.Stdout, fmt.Sprintf("verify failed: %s; the next run starts over and keeps the backups\n",
			indent(err)), ExitFailed)
	case err != nil:
		return fail(o.Stderr, fmt.Errorf("read the run state: %w", err))
	}
	g, err := git.New(ctx, git.Options{Timeout: gitTimeout})
	if err != nil {
		return fail(o.Stderr, err)
	}
	log := slog.New(slog.NewTextHandler(o.Stderr, nil))
	_, dests := o.Build(cfg, g, o.Credentials(cfg, o.Env), log)
	report := core.Verify(ctx, core.VerifyOptions{Git: g, CacheRoot: opts.CacheRoot, State: st, Destinations: dests, Log: log})
	text, code := verifyText(report)
	return write(o.Stderr, o.Stdout, text, code)
}

// verifyText describes r: a line per copy checked, the cache's first and then each
// destination's, and a last line that starts with the outcome, as the run summary's does.
func verifyText(r core.VerifyReport) (string, int) {
	var b strings.Builder
	copies, failed := 0, 0
	line := func(label, what string, err error) {
		copies++
		if err == nil {
			fmt.Fprintf(&b, "%s: %s ok\n", label, what)
			return
		}
		failed++
		fmt.Fprintf(&b, "%s: %s failed: %s\n", label, what, indent(err))
	}
	for _, repo := range r.Repos {
		line(repo.Label, "cache", repo.Cache)
		for _, d := range repo.Destinations {
			line(repo.Label, "destination "+d.Name, d.Err)
		}
	}
	switch {
	case r.Canceled:
		fmt.Fprintf(&b, "verify canceled: %d of %d %s failed before it stopped\n", failed, copies, copiesWord(copies))
	case r.Failed():
		fmt.Fprintf(&b, "verify failed: %d of %d %s failed\n", failed, copies, copiesWord(copies))
	default:
		fmt.Fprintf(&b, "verify ok: %d %s of %d %s passed\n", copies, copiesWord(copies), len(r.Repos), plural(len(r.Repos), "repo"))
		return b.String(), ExitOK
	}
	return b.String(), ExitFailed
}

// copiesWord returns "copy" or "copies" for n.
func copiesWord(n int) string {
	if n == 1 {
		return "copy"
	}
	return "copies"
}
