package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	runner "github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

const (
	// hookShell runs a hook, so the config can hold a line as the user would type it.
	hookShell = "/bin/sh"
	// hookTimeout is how long a hook may run (record 0019). A ping or a notification takes
	// seconds; a hook stuck on a dead network fails instead of holding the run's exit.
	hookTimeout = time.Minute
	// hookWaitDelay is how long a hook's output may stay open after the hook exits or is
	// killed, held by a child it left in the background.
	hookWaitDelay = 5 * time.Second
	// maxHookRepos caps how many repos GBU_FAILED_REPOS names, so a run where every repo
	// failed can't make the environment too large to start the hook.
	maxHookRepos = 20
	// maxHookSummary caps GBU_SUMMARY for a run that stopped early, whose error has no
	// length limit of its own.
	maxHookSummary = 1000
)

// hook is one of the config's hooks, ready to run.
type hook struct {
	// name is the config key, for the log.
	name    string
	command string
	timeout time.Duration
}

// pickHook returns the hook for a run's outcome: on_success for ok, on_failure for failed
// and canceled. It returns false when the config sets no hook for the outcome.
func pickHook(h config.Hooks, outcome string) (hook, bool) {
	name, line := "on_failure", h.OnFailure
	if outcome == outcomeOK {
		name, line = "on_success", h.OnSuccess
	}
	return hook{name: name, command: line, timeout: hookTimeout}, line != ""
}

// run runs the hook with env, its stdin empty and its stdout and stderr sent to out, gbu's
// log stream. It logs a hook that fails or times out and returns nothing: a hook never
// changes the run's exit code. ctx stops it too; the run passes one that a cancel doesn't
// reach, so a canceled run's on_failure still runs.
func (h hook) run(ctx context.Context, env []string, out io.Writer, log *slog.Logger) {
	tctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, hookShell, "-c", h.command)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = out, out
	log.Info("run hook", "hook", h.name)
	// Its own process group holds the shell and everything it starts, so a timeout kills
	// them all, not just the shell.
	err := runner.RunInGroup(tctx, cmd, runner.Group{Signal: syscall.SIGKILL, WaitDelay: hookWaitDelay})
	if err == nil {
		return
	}
	if ctx.Err() == nil && tctx.Err() != nil {
		err = fmt.Errorf("timed out after %v", h.timeout)
	}
	log.Error("hook failed; the run's exit code is unchanged", "hook", h.name, "err", err)
}

// hookEnv returns the environment a hook runs with: gbu's own, without the variables that
// credentials of kind env read, then vars.
func hookEnv(cfg config.Config, vars []string) []string {
	secret := map[string]bool{}
	for _, c := range cfg.Credentials {
		if e, ok := c.Settings.(config.EnvCredential); ok {
			secret[e.Variable] = true
		}
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return secret[name]
	})
	return append(env, vars...)
}

// runHookEnv returns the GBU_* variables for a run that finished with summary s. They hold
// counts, times, repo folders and the summary's last line, never a clone URL or a secret.
func runHookEnv(s core.Summary) []string {
	var t totals
	var failed []string
	for _, r := range s.Repos {
		t.add(r)
		if r.Status == core.StatusFailed || slices.ContainsFunc(r.Destinations, func(d core.DestResult) bool {
			return d.Status == core.StatusFailed
		}) {
			failed = append(failed, r.Repo.Label())
		}
	}
	if len(failed) > maxHookRepos {
		failed = append(failed[:maxHookRepos], fmt.Sprintf("and %d more", len(failed)-maxHookRepos))
	}
	outcome := runOutcome(s.Canceled, s.Failed())
	return hookVars(outcome, s.Started, s.Finished, t, countFailedSources(s), failed, strings.TrimSuffix(t.line(s), "\n"))
}

// stoppedHookEnv returns the GBU_* variables for a run that stopped with err before it backed
// anything up, such as on a credential that couldn't be read.
func stoppedHookEnv(started, finished time.Time, err error) []string {
	msg, _, _ := strings.Cut(err.Error(), "\n")
	if len(msg) > maxHookSummary {
		cut := maxHookSummary
		for cut > 0 && !utf8.RuneStart(msg[cut]) {
			cut--
		}
		msg = msg[:cut] + "…"
	}
	return hookVars(outcomeFailed, started, finished, totals{}, 0, nil, "run "+outcomeFailed+": "+msg)
}

// hookVars returns the GBU_* variables, in the order record 0019 lists them. NUL bytes are
// dropped from the text values: exec refuses an environment that holds one, and the hook
// wouldn't start.
func hookVars(outcome string, started, finished time.Time, t totals, sourcesFailed int, failedRepos []string, summary string) []string {
	n := strconv.Itoa
	noNUL := func(s string) string { return strings.ReplaceAll(s, "\x00", "") }
	return []string{
		"GBU_OUTCOME=" + outcome,
		"GBU_STARTED=" + started.Format(time.RFC3339),
		"GBU_FINISHED=" + finished.Format(time.RFC3339),
		"GBU_REPOS=" + n(t.repos),
		"GBU_REPOS_OK=" + n(t.ok),
		"GBU_REPOS_FAILED=" + n(t.failed),
		"GBU_REPOS_SKIPPED=" + n(t.skipped),
		"GBU_DESTINATIONS_FAILED=" + n(t.destFailed),
		"GBU_SOURCES_FAILED=" + n(sourcesFailed),
		"GBU_REFS_ARCHIVED=" + n(t.archived),
		"GBU_FAILED_REPOS=" + noNUL(strings.Join(failedRepos, "\n")),
		"GBU_SUMMARY=" + noNUL(summary),
	}
}
