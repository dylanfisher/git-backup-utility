package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// hooks is a config's on_success and on_failure, each writing its GBU_* variables to a file
// of its own, or exiting with a code when exit is set.
type hooks struct {
	success, failure string // the files the hooks write
	exit             string // appended to both hooks, such as "; exit 7"
}

func newHooks(t *testing.T) hooks {
	dir := t.TempDir()
	return hooks{success: filepath.Join(dir, "success"), failure: filepath.Join(dir, "failure")}
}

// writeConfig writes a config with one list source of repos, one local destination, the hooks
// and extra top-level keys.
func (k hooks) writeConfig(h *home, repos []string, extra map[string]any) {
	h.t.Helper()
	cfg := map[string]any{
		"sources":      []any{map[string]any{"kind": "list", "name": "mine", "repos": repos}},
		"destinations": []any{map[string]any{"kind": "local", "name": "disk", "path": h.dest}},
		"on_success":   "env | grep ^GBU_ > " + k.success + "; echo hook-said-hi" + k.exit,
		"on_failure":   "env | grep ^GBU_ > " + k.failure + "; echo hook-said-hi" + k.exit,
	}
	for key, v := range extra {
		cfg[key] = v
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		h.t.Fatal(err)
	}
	h.writeFile(h.config, body)
}

// ran returns what the hook that writes file saw, or "" when it didn't run.
func ran(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRunStartsOnSuccessAfterABackup(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	k := newHooks(t)
	k.writeConfig(h, []string{h.newSource().Dir}, nil)

	res := h.gbu("run")

	if res.code != cli.ExitOK {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	env := ran(t, k.success)
	for _, want := range []string{"GBU_OUTCOME=ok\n", "GBU_REPOS=1\n", "GBU_REPOS_OK=1\n", "GBU_SUMMARY=run ok: 1 repo, 1 ok"} {
		if !strings.Contains(env, want) {
			t.Errorf("on_success env lacks %q:\n%s", want, env)
		}
	}
	if got := ran(t, k.failure); got != "" {
		t.Errorf("on_failure ran after a backup that succeeded:\n%s", got)
	}
	// stdout carries only the summary; the hook's output goes to the log stream.
	if strings.Contains(res.stdout, "hook-said-hi") || !strings.Contains(res.stderr, "hook-said-hi") {
		t.Errorf("the hook's output isn't on stderr only\nstdout:\n%s\nstderr:\n%s", res.stdout, res.stderr)
	}
}

func TestRunStartsOnFailureAfterAFailedBackup(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	k := newHooks(t)
	missing := filepath.Join(t.TempDir(), "gone")
	k.writeConfig(h, []string{missing, h.newSource().Dir}, nil)

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	env := ran(t, k.failure)
	for _, want := range []string{"GBU_OUTCOME=failed\n", "GBU_REPOS_FAILED=1\n", "GBU_FAILED_REPOS=" + h.relPath(missing) + "\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("on_failure env lacks %q:\n%s", want, env)
		}
	}
	if got := ran(t, k.success); got != "" {
		t.Errorf("on_success ran after a failed backup:\n%s", got)
	}
}

// A hook's own result never shows in gbu's exit code, in either direction.
func TestHookKeepsTheRunsExitCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		fail   bool   // whether the backup fails
		exit   string // how the hooks end
		code   int
		failed bool // whether the log reports a failed hook
	}{
		{name: "failing on_success", exit: "; exit 7", code: cli.ExitOK, failed: true},
		{name: "failing on_failure", fail: true, exit: "; exit 7", code: cli.ExitFailed, failed: true},
		{name: "succeeding on_failure", fail: true, exit: "; exit 0", code: cli.ExitFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHome(t)
			k := newHooks(t)
			k.exit = tc.exit
			repos := []string{h.newSource().Dir}
			if tc.fail {
				repos = append(repos, filepath.Join(t.TempDir(), "gone"))
			}
			k.writeConfig(h, repos, nil)

			res := h.gbu("run")

			if res.code != tc.code {
				t.Errorf("exit = %d, want %d\nstderr:\n%s", res.code, tc.code, res.stderr)
			}
			if got := strings.Contains(res.stderr, "hook failed") && strings.Contains(res.stderr, "exit status 7"); got != tc.failed {
				t.Errorf("stderr reports a failed hook: %v, want %v\n%s", got, tc.failed, res.stderr)
			}
		})
	}
}

// A dry run backs nothing up, so it starts neither hook, whatever its outcome.
func TestDryRunStartsNoHook(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		gh   bool // adds a github source whose credential is missing, which fails the dry run
		code int
	}{
		{name: "ok", code: cli.ExitOK},
		{name: "failed", gh: true, code: cli.ExitFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newHome(t)
			k := newHooks(t)
			src := h.newSource()
			var extra map[string]any
			if tc.gh {
				extra = map[string]any{"sources": []any{
					map[string]any{"kind": "list", "name": "mine", "repos": []string{src.Dir}},
					map[string]any{"kind": "github", "name": "gh", "credential": "nope"},
				}}
			}
			k.writeConfig(h, []string{src.Dir}, extra)

			res := h.gbu("run", "--dry-run")

			if res.code != tc.code {
				t.Errorf("exit = %d, want %d\nstdout:\n%s", res.code, tc.code, res.stdout)
			}
			if ran(t, k.success) != "" || ran(t, k.failure) != "" {
				t.Errorf("a dry run started a hook\nstderr:\n%s", res.stderr)
			}
		})
	}
}

// A run that stops before it backs anything up, here on a credential it can't read, starts
// on_failure with the error as its summary.
func TestRunThatStopsEarlyStartsOnFailure(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	k := newHooks(t)
	k.writeConfig(h, []string{h.newSource().Dir}, map[string]any{
		"credentials": []any{map[string]any{"kind": "env", "name": "gh", "variable": "GBU_UNSET_TOKEN"}},
	})

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	env := ran(t, k.failure)
	want := `GBU_SUMMARY=run failed: credential "gh": environment variable GBU_UNSET_TOKEN is unset or empty`
	if !strings.Contains(env, "GBU_OUTCOME=failed\n") || !strings.Contains(env, want) {
		t.Errorf("on_failure env lacks the outcome or %q:\n%s", want, env)
	}
}

// The run that holds the lock starts the hooks for its own outcome; one turned away starts
// none.
func TestRunWhileLockedStartsNoHook(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	k := newHooks(t)
	k.writeConfig(h, []string{h.newSource().Dir}, nil)
	l, err := lock.Acquire(filepath.Join(h.state, cli.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Release(); err != nil {
			t.Error(err)
		}
	})

	res := h.gbu("run")

	if res.code != cli.ExitLocked {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitLocked)
	}
	if ran(t, k.success) != "" || ran(t, k.failure) != "" {
		t.Errorf("a run turned away by the lock started a hook")
	}
}

// A canceled run starts on_failure, though the run's context is done.
func TestCanceledRunStartsOnFailure(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	k := newHooks(t)
	k.writeConfig(h, []string{h.newSource().Dir}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var stdout, stderr bytes.Buffer

	code := cli.Main(ctx, cli.Options{
		Args: []string{"run"}, Env: h.env, Stdout: &stdout, Stderr: &stderr, Version: buildVersion(), Clock: clock.Real{},
		Build: func(cfg config.Config, g *git.Runner, creds *core.Credentials, log *slog.Logger) ([]core.Source, []core.Destination) {
			srcs, dsts := githubCom.build(cfg, g, creds, log)
			return append([]core.Source{cancelingSource{cancel}}, srcs...), dsts
		},
		Credentials: credentials,
	})

	if code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", code, cli.ExitFailed)
	}
	if env := ran(t, k.failure); !strings.Contains(env, "GBU_OUTCOME=canceled\n") {
		t.Errorf("on_failure env lacks the canceled outcome:\n%s\nstderr:\n%s", env, stderr.String())
	}
}
