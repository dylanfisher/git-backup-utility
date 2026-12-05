package core_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// cancelOnUpdate cancels the run when a destination is first updated.
type cancelOnUpdate struct {
	*coretest.Destination
	cancel context.CancelFunc
}

func (d cancelOnUpdate) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	d.cancel()
	return d.Destination.Update(ctx, repo, cachePath)
}

func TestRunCanceledStartsNoNewWork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := f.options(coretest.NewSource("src", f.repo(), f.upstream("b"), f.upstream("c")))
	opts.Concurrency = 1
	opts.Destinations = []core.Destination{cancelOnUpdate{f.dst, cancel}}

	s, err := core.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}

	if !s.Canceled || !s.Failed() {
		t.Errorf("Canceled = %v, Failed() = %v; want both true", s.Canceled, s.Failed())
	}
	if r := s.Repos[0]; r.Status != core.StatusOK || !errors.Is(r.Destinations[0].Err, context.Canceled) {
		t.Errorf("first repo = %s, destination %+v; want fetched, update canceled", r.Status, r.Destinations[0])
	}
	for _, r := range s.Repos[1:] {
		if r.Status != core.StatusSkipped || r.Destinations[0].Status != core.StatusSkipped {
			t.Errorf("repo %s = %s, destination %s; want both skipped", r.Repo.Name, r.Status, r.Destinations[0].Status)
		}
		if _, err := os.Stat(r.CachePath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("cache repo for %s exists after the cancel: %v", r.Repo.Name, err)
		}
	}
}

// cancelAfterList cancels the run as soon as the source has listed its repos.
type cancelAfterList struct {
	*coretest.Source
	cancel context.CancelFunc
}

func (s cancelAfterList) List(ctx context.Context) ([]core.Repo, error) {
	defer s.cancel()
	return s.Source.List(ctx)
}

// A cancel that lands before any repo starts leaves every repo skipped and no step failed, and
// the run still fails, so a CLI that tests only Failed exits non-zero.
func TestRunCanceledBeforeAnyRepoFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := f.options(cancelAfterList{coretest.NewSource("src", f.repo()), cancel})

	s, err := core.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}

	if s.Repos[0].Status != core.StatusSkipped {
		t.Errorf("repo = %s, want skipped", s.Repos[0].Status)
	}
	if !s.Canceled || !s.Failed() {
		t.Errorf("Canceled = %v, Failed() = %v; want both true", s.Canceled, s.Failed())
	}
}

// cancelAfterUpdate cancels the run once a destination has finished an update.
type cancelAfterUpdate struct {
	*coretest.Destination
	cancel context.CancelFunc
}

func (d cancelAfterUpdate) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	defer d.cancel()
	return d.Destination.Update(ctx, repo, cachePath)
}

// A cancel that lands after the last step finished is not a canceled run.
func TestRunCanceledAfterFinishingIsNotCanceled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	opts := f.options()
	opts.Destinations = []core.Destination{cancelAfterUpdate{f.dst, cancel}}

	s, err := core.Run(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}

	if s.Canceled || s.Failed() {
		t.Errorf("Canceled = %v, Failed() = %v; want both false: %+v", s.Canceled, s.Failed(), s.Repos)
	}
}

// TestRunCancelStopsGitInFlight cancels a real fetch that waits on a remote that never answers.
// It isn't parallel, so the goroutine count it compares belongs to this test alone: Go runs
// parallel tests only after the sequential ones.
func TestRunCancelStopsGitInFlight(t *testing.T) {
	f := newFixture(t)
	f.up.Commit("one")
	started := filepath.Join(t.TempDir(), "started")
	f.git = stallingRunner(t, started)
	var repos []core.Repo
	for _, r := range []core.Repo{f.repo(), f.upstream("b"), f.upstream("c")} {
		// Known default branches keep ls-remote out of it: the fetch is what stalls.
		r.DefaultBranch = "main"
		repos = append(repos, r)
	}
	opts := f.options(coretest.NewSource("src", repos...))
	opts.Concurrency = 1
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	goroutines := runtime.NumGoroutine()

	done := make(chan core.Summary, 1)
	go func() {
		s, err := core.Run(ctx, opts)
		if err != nil {
			t.Error(err)
		}
		done <- s
	}()
	waitFor(t, "the fetch to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	cancel()
	s := <-done

	if r := s.Repos[0]; r.Status != core.StatusFailed || !errors.Is(r.Err, context.Canceled) {
		t.Errorf("first repo = %s (%v), want failed by the cancel", r.Status, r.Err)
	}
	for _, r := range s.Repos[1:] {
		if r.Status != core.StatusSkipped {
			t.Errorf("repo %s = %s, want skipped", r.Repo.Name, r.Status)
		}
	}
	if !s.Canceled || !s.Failed() {
		t.Errorf("Canceled = %v, Failed() = %v; want both true", s.Canceled, s.Failed())
	}
	waitFor(t, "the run's goroutines to exit", func() bool { return runtime.NumGoroutine() <= goroutines })
}

// stallingRunner returns a runner whose git is the real one, except that a fetch runs with an
// upload-pack that creates the file started and then waits forever.
func stallingRunner(t *testing.T, started string) *git.Runner {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stall := filepath.Join(dir, "stall")
	writeScript(t, stall, "touch '"+started+"'\nexec sleep 600")
	// The runner puts --git-dir=... first and the subcommand second.
	writeScript(t, filepath.Join(dir, "git"), `if [ "$2" = fetch ]; then
	gitdir=$1; shift 2
	exec '`+gitPath+`' "$gitdir" fetch --upload-pack='`+stall+`' "$@"
fi
exec '`+gitPath+`' "$@"`)
	r, err := git.New(t.Context(), git.Options{Path: filepath.Join(dir, "git"), Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls cond until it holds, failing the test after a generous bound.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}
