package core_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// An optional repo the remote doesn't have, such as a GitHub wiki nobody has written, is
// absent: the run doesn't fail, no cache repo is made for it, and no destination hears of it.
// The same missing remote on a repo that isn't optional fails the run.
func TestRunOptionalRepoMissingUpstreamIsAbsent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	missing := filepath.Join(t.TempDir(), "missing.wiki.git")
	wiki := core.Repo{Host: "example.com", Owner: "o", Name: "up.wiki", CloneURL: missing, Optional: true}

	s := f.runWith(f.options(coretest.NewSource("src", f.repo(), wiki)))

	if s.Failed() {
		t.Errorf("Failed() = true, want false: %+v", s.Repos)
	}
	r := s.Repos[1]
	if r.Status != core.StatusAbsent || !errors.Is(r.Err, git.ErrNotFound) {
		t.Errorf("wiki status = %s, err = %v; want absent with ErrNotFound", r.Status, r.Err)
	}
	if d := r.Destinations[0]; d.Status != core.StatusSkipped {
		t.Errorf("wiki destination = %+v, want skipped", d)
	}
	if _, err := os.Stat(filepath.Join(f.root, "example.com", "o", "up.wiki.git")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cache repo for the absent wiki: stat error = %v, want it not to exist", err)
	}
	if got := updatedPaths(f.dst); len(got) != 1 || got[0] != f.cacheDir() {
		t.Errorf("destination got %v, want only %s", got, f.cacheDir())
	}

	wiki.Optional = false
	s = f.runWith(f.options(coretest.NewSource("src", wiki)))
	if !s.Failed() || s.Repos[0].Status != core.StatusFailed {
		t.Errorf("a repo that isn't optional: status = %s, Failed() = %v; want failed", s.Repos[0].Status, s.Failed())
	}
}

// An optional repo whose remote fails some other way, here a transport git refuses, still
// fails: only "no repository there" makes it absent.
func TestRunOptionalRepoOtherFailureFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	wiki := core.Repo{Host: "example.com", Owner: "o", Name: "up.wiki", CloneURL: "fd::3", Optional: true}

	s := f.runWith(f.options(coretest.NewSource("src", wiki)))

	if !s.Failed() || s.Repos[0].Status != core.StatusFailed {
		t.Errorf("status = %s, Failed() = %v, err = %v; want failed", s.Repos[0].Status, s.Failed(), s.Repos[0].Err)
	}
}
