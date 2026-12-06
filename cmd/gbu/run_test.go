package main

import (
	"bytes"
	"context"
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

func TestRunWithMissingSourceRepoBacksUpTheOthers(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	good := h.newSource()
	missing := filepath.Join(t.TempDir(), "gone")
	h.writeConfig([]string{missing, good.Dir}, h.dest)

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d\nstdout:\n%s", res.code, cli.ExitFailed, res.stdout)
	}
	if !exists(filepath.Join(h.dest, h.relPath(good.Dir))) {
		t.Errorf("the good repo wasn't backed up")
	}
	failed := h.relPath(missing) + ": failed: "
	if !strings.Contains(res.stdout, failed) || !strings.Contains(res.stdout, "does not appear to be a git repository") {
		t.Errorf("stdout doesn't say %q and why:\n%s", failed, res.stdout)
	}
}

// gbu status reads the state the run wrote: nothing before the first run, then the failed repo.
func TestStatusAfterAFailedRun(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	good := h.newSource()
	missing := filepath.Join(t.TempDir(), "gone")
	h.writeConfig([]string{missing, good.Dir}, h.dest)

	if res := h.gbu("status"); res.code != cli.ExitFailed || !strings.Contains(res.stdout, "no run has been recorded") {
		t.Errorf("status before a run = %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	h.gbu("run")
	res := h.gbu("status")

	failed := h.relPath(missing) + ": failed at "
	if res.code != cli.ExitFailed || !strings.Contains(res.stdout, failed) || !strings.HasSuffix(res.stdout, "status failed: the last run failed\n") {
		t.Errorf("status = %d, want %d naming %q\nstdout:\n%s\nstderr:\n%s", res.code, cli.ExitFailed, failed, res.stdout, res.stderr)
	}
}

// A github source whose credential the config doesn't define fails its listing with an error
// naming the credential, while the other sources are backed up. It makes no request: the token
// is asked for first.
func TestRunWithGitHubSourceNamesItsCredential(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	h.writeFile(h.config, []byte(`{
  "sources": [
    {"kind": "github", "name": "gh", "credential": "my-token"},
    {"kind": "list", "name": "mine", "repos": ["`+src.Dir+`"]},
  ],
  "destinations": [{"kind": "local", "name": "disk", "path": "`+h.dest+`"}],
}`))

	res := h.gbu("run", "--dry-run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d\nstdout:\n%s\nstderr:\n%s", res.code, cli.ExitFailed, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, `source gh: failed after 0 repos: github source gh: credential "my-token": no credential is called "my-token"`) {
		t.Errorf("stdout doesn't name the github source's credential:\n%s", res.stdout)
	}
	if !strings.Contains(res.stdout, "would back up "+h.relPath(src.Dir)) {
		t.Errorf("stdout doesn't list the other source's repo:\n%s", res.stdout)
	}
}

func TestRunWithMissingDestinationRootCreatesNothing(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	root := filepath.Join(h.dest, "unmounted")
	h.writeConfig([]string{src.Dir}, root)

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	if !strings.Contains(res.stdout, "check that the disk or share is mounted") {
		t.Errorf("stdout doesn't name the missing root:\n%s", res.stdout)
	}
	if got := entries(t, h.dest); got != nil {
		t.Errorf("destination's parent holds %v, want nothing", got)
	}
}

func TestRunWhileLockedBacksUpNothing(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.writeConfig([]string{h.newSource().Dir}, h.dest)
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
	if !strings.Contains(res.stderr, "another gbu run is in progress") {
		t.Errorf("stderr = %q, want the lock message", res.stderr)
	}
	if got := entries(t, h.dest); got != nil {
		t.Errorf("destination holds %v, want nothing", got)
	}
	if exists(filepath.Join(h.data, "mirrors")) && entries(t, filepath.Join(h.data, "mirrors")) != nil {
		t.Errorf("the cache was written")
	}
}

// cancelingSource cancels the run while it lists, and lists nothing, as a signal arriving
// during the listing would.
type cancelingSource struct{ cancel context.CancelFunc }

func (cancelingSource) Name() string { return "cancel" }

func (s cancelingSource) List(context.Context) ([]core.Repo, error) {
	s.cancel()
	return nil, nil
}

func TestRunCanceledFails(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	h.writeConfig([]string{src.Dir}, h.dest)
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
	if !strings.Contains(stdout.String(), "canceled") {
		t.Errorf("stdout doesn't say the run was canceled:\n%s", stdout.String())
	}
	if exists(filepath.Join(h.dest, h.relPath(src.Dir))) {
		t.Errorf("a canceled run backed up a repo")
	}
}

func TestRunWithConfigErrorsListsEveryOne(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.writeFile(h.config, []byte("{\n  \"concurrency\": \"four\",\n  \"colour\": 1,\n}\n"))

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	for _, want := range []string{h.config + ":2:18: concurrency", h.config + ":3:3: ", "sources"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
		}
	}
	if exists(h.state) || exists(h.data) {
		t.Errorf("a run with config errors created its folders")
	}
}

func TestRunWithoutConfigSuggestsInit(t *testing.T) {
	t.Parallel()
	h := newHome(t)

	res := h.gbu("run")

	if res.code != cli.ExitFailed {
		t.Errorf("exit = %d, want %d", res.code, cli.ExitFailed)
	}
	if !strings.Contains(res.stderr, h.config) || !strings.Contains(res.stderr, "gbu init") {
		t.Errorf("stderr = %q, want the path and gbu init", res.stderr)
	}
}

func TestRunDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	other := filepath.Join(t.TempDir(), "config.json")
	h.config = other
	h.writeConfig([]string{src.Dir}, h.dest)

	res := h.gbu("run", "--dry-run", "--config", other)

	if res.code != cli.ExitOK {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "would back up "+h.relPath(src.Dir)) {
		t.Errorf("stdout doesn't list the repo:\n%s", res.stdout)
	}
	for _, dir := range []string{h.state, h.data} {
		if exists(dir) {
			t.Errorf("dry run created %s", dir)
		}
	}
	if got := entries(t, h.dest); got != nil {
		t.Errorf("dry run wrote %v to the destination", got)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
