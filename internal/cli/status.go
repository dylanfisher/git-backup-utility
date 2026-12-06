package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// runStatus prints what the run state says about the last run: its outcome, what failed, and
// the repos the sources no longer list. It exits 1 when the last run failed, when the last
// successful run is older than twice the schedule's interval, or when there is no usable record
// of a run (record 0009).
func runStatus(_ context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	if code, ok := parse(o, flags, "status [--config <path>]", args); !ok {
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
	dir, err := config.StateDir(o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	statePath := filepath.Join(dir, StateFile)
	st, err := core.ReadState(statePath)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && st.LastRun == nil:
		return write(o.Stderr, o.Stdout, fmt.Sprintf("status failed: no run has been recorded in %s; "+
			"run \"gbu run\" or install the schedule with \"gbu schedule install\"\n", statePath), ExitFailed)
	case errors.Is(err, core.ErrStateMismatch):
		return write(o.Stderr, o.Stdout, fmt.Sprintf("status failed: %s; the next run starts over and keeps the backups\n",
			indent(err)), ExitFailed)
	case errors.Is(err, core.ErrStateNewer):
		return write(o.Stderr, o.Stdout, fmt.Sprintf("status failed: %s\n", indent(err)), ExitFailed)
	case err != nil:
		return fail(o.Stderr, fmt.Errorf("read the run state: %w", err))
	}
	text, code := statusText(st, cfg.Schedule.Every, o.Clock.Now())
	return write(o.Stderr, o.Stdout, text, code)
}

// statusText describes st as of now, for a schedule that runs every: a line for the last run
// and one for the last success, a line per source that failed to list, per repo the run
// refused, per failed fetch and per failed destination update, a line per repo its sources no
// longer list, and a last line that starts with the outcome, as the run summary's does.
// A failed result is kept until the step runs again, so each says when it failed.
func statusText(st *core.State, every config.Every, now time.Time) (string, int) {
	var b strings.Builder
	run := st.LastRun
	outcome := runOutcome(run.Canceled, run.Failed)
	fmt.Fprintf(&b, "last run: %s, started %s, finished %s\n", outcome, run.Started.Format(time.RFC3339), run.Finished.Format(time.RFC3339))
	if st.LastSuccess.IsZero() {
		b.WriteString("last successful run: none\n")
	} else {
		fmt.Fprintf(&b, "last successful run: finished %s, %s ago\n", st.LastSuccess.Format(time.RFC3339), age(now.Sub(st.LastSuccess)))
	}
	for _, src := range run.Sources {
		if src.Error != "" {
			fmt.Fprintf(&b, "source %s: failed after %d %s: %s\n", src.Name, src.Listed, plural(src.Listed, "repo"), indentText(src.Error))
		}
	}
	for _, r := range run.Refused {
		fmt.Fprintf(&b, "%s: refused: %s\n", r.Repo, indentText(r.Error))
	}
	repos := slices.SortedFunc(maps.Values(st.Repos), func(a, b *core.RepoState) int {
		return strings.Compare(a.Label(), b.Label())
	})
	for _, r := range repos {
		if r.Result.Status == core.StatusFailed {
			fmt.Fprintf(&b, "%s: failed at %s: %s\n", r.Label(), r.Result.At.Format(time.RFC3339), indentText(r.Result.Error))
		}
		for _, name := range slices.Sorted(maps.Keys(r.Destinations)) {
			if d := r.Destinations[name].Result; d.Status == core.StatusFailed {
				fmt.Fprintf(&b, "%s: destination %s failed at %s: %s\n", r.Label(), name, d.At.Format(time.RFC3339), indentText(d.Error))
			}
		}
	}
	for _, r := range repos {
		if !r.UnlistedSince.IsZero() {
			fmt.Fprintf(&b, "%s: no longer listed by its sources since %s, backup kept\n", r.Label(), r.UnlistedSince.Format(time.RFC3339))
		}
	}

	var problems []string
	switch outcome {
	case outcomeCanceled:
		problems = append(problems, "the last run was canceled")
	case outcomeFailed:
		problems = append(problems, "the last run failed")
	}
	// A scheduled run that is a little late, or one missed run, is not yet a stopped schedule.
	since := now.Sub(st.LastSuccess)
	if !st.LastSuccess.IsZero() && since > 2*every.Interval() {
		problems = append(problems, fmt.Sprintf("no run has succeeded in %s, over twice the %s schedule's interval; "+
			"check that the schedule runs with \"gbu schedule status\"", age(since), every))
	}
	if len(problems) > 0 {
		fmt.Fprintf(&b, "status failed: %s\n", strings.Join(problems, "; "))
		return b.String(), ExitFailed
	}
	fmt.Fprintf(&b, "status ok: the last run succeeded %s ago\n", age(since))
	return b.String(), ExitOK
}

// age returns d in whole units, rounded down: minutes under an hour, hours under two days, and
// days after that.
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		n := int(d / time.Minute)
		return fmt.Sprintf("%d %s", n, plural(n, "minute"))
	case d < 48*time.Hour:
		n := int(d / time.Hour)
		return fmt.Sprintf("%d %s", n, plural(n, "hour"))
	}
	n := int(d / (24 * time.Hour))
	return fmt.Sprintf("%d %s", n, plural(n, "day"))
}
