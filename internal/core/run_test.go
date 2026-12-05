package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

// upstream makes another upstream repo with one commit, listed under name.
func (f *fixture) upstream(name string) core.Repo {
	up := gittest.NewRepo(f.t, f.git)
	up.Commit("one")
	return core.Repo{Host: "example.com", Owner: "o", Name: name, CloneURL: up.Dir}
}

// updatedPaths returns the cache paths a fake destination was sent, sorted.
func updatedPaths(d *coretest.Destination) []string {
	var paths []string
	for _, c := range d.Calls() {
		paths = append(paths, c.CachePath)
	}
	slices.Sort(paths)
	return paths
}

func TestRunBacksUpOthersWhenOneRepoFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	other := f.upstream("other")
	bad := core.Repo{Host: "example.com", Owner: "o", Name: "bad", CloneURL: filepath.Join(t.TempDir(), "missing")}
	opts := f.options(coretest.NewSource("src", f.repo(), bad, other))
	opts.Concurrency = 2

	s := f.runWith(opts)

	if !s.Failed() {
		t.Error("Failed() = false, want true when a repo failed")
	}
	got := []core.Status{s.Repos[0].Status, s.Repos[1].Status, s.Repos[2].Status}
	if want := []core.Status{core.StatusOK, core.StatusFailed, core.StatusOK}; !slices.Equal(got, want) {
		t.Errorf("statuses = %v, want %v (err %v)", got, want, s.Repos[1].Err)
	}
	if d := s.Repos[1].Destinations[0]; d.Status != core.StatusSkipped {
		t.Errorf("failed repo's destination = %+v, want skipped", d)
	}
	want := []string{f.cacheDir(), filepath.Join(f.root, "example.com", "o", "other.git")}
	slices.Sort(want)
	if got := updatedPaths(f.dst); !slices.Equal(got, want) {
		t.Errorf("destination got %v, want %v", got, want)
	}
}

func TestRunDestinationFailureAffectsOnlyThatDestination(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	sent := f.repo()
	sent.DefaultBranch = "main"
	f.dst.FailFor(sent, errors.New("disk full"))
	ok := coretest.NewDestination("ok")
	opts := f.options()
	opts.Destinations = append(opts.Destinations, ok)

	s := f.runWith(opts)

	r := s.Repos[0]
	if r.Status != core.StatusOK || r.Destinations[0].Status != core.StatusFailed || r.Destinations[1].Status != core.StatusOK {
		t.Errorf("repo %s, destinations %+v; want ok, then failed and ok", r.Status, r.Destinations)
	}
	if !s.Failed() {
		t.Error("Failed() = false, want true when a destination failed")
	}
}

func TestRunSourceFailureFailsTheRunButNotTheOthers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	broken := coretest.NewSource("broken")
	broken.Fail(errors.New("API down"))

	s := f.runWith(f.options(broken, coretest.NewSource("src", f.repo())))

	if s.Sources[0].Err == nil || s.Sources[1].Err != nil {
		t.Errorf("sources = %+v, want only the first failed", s.Sources)
	}
	if len(s.Repos) != 1 || s.Repos[0].Status != core.StatusOK {
		t.Errorf("repos = %+v, want the working source's repo backed up", s.Repos)
	}
	if !s.Failed() {
		t.Error("Failed() = false, want true when a source failed")
	}
}

func TestRunWhileLockedExits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	held, err := lock.Acquire(f.lock)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := held.Release(); err != nil {
			t.Error(err)
		}
	}()
	src := coretest.NewSource("src", f.repo())

	_, err = core.Run(t.Context(), f.options(src))

	if !errors.Is(err, lock.ErrLocked) {
		t.Fatalf("Run() error = %v, want lock.ErrLocked", err)
	}
	if src.Calls() != 0 {
		t.Errorf("source listed %d times while locked out, want 0", src.Calls())
	}
}

// A lock file left by a process that died is just a file; the OS dropped its lock.
func TestRunIgnoresLeftoverLockFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	if err := os.MkdirAll(filepath.Dir(f.lock), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.run()
}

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

	if !s.Canceled {
		t.Error("Canceled = false, want true")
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

// Two sources listing the same repo resolve to one cache repo, fetched once.
func TestRunFetchesDuplicateOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")

	s := f.runWith(f.options(coretest.NewSource("a", f.repo()), coretest.NewSource("b", f.repo())))

	if len(s.Repos) != 1 || !slices.Equal(s.Repos[0].Sources, []string{"a", "b"}) {
		t.Errorf("repos = %+v, want one listed by a and b", s.Repos)
	}
	if n := len(f.dst.Calls()); n != 1 {
		t.Errorf("destination updated %d times, want 1", n)
	}
}

func TestRunDryRunWritesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	opts := f.options()
	opts.DryRun = true

	s := f.runWith(opts)

	if r := s.Repos[0]; r.Status != core.StatusPlanned || r.Destinations[0].Status != core.StatusPlanned {
		t.Errorf("repo %+v, want fetch and update planned", r)
	}
	if !s.DryRun || s.Failed() {
		t.Errorf("DryRun = %v, Failed() = %v; want true, false", s.DryRun, s.Failed())
	}
	for _, p := range []string{f.root, f.lock} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("dry run made %s: %v", p, err)
		}
	}
	if n := len(f.dst.Calls()); n != 0 {
		t.Errorf("destination updated %d times, want 0", n)
	}
}

func TestRunRejectsUnsafeRepoPath(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	unsafe := core.Repo{Host: "example.com", Owner: "o", Name: "../../x", CloneURL: f.up.Dir}

	s := f.runWith(f.options(coretest.NewSource("src", unsafe, f.repo())))

	if r := s.Repos[0]; r.Status != core.StatusFailed || r.CachePath != "" {
		t.Errorf("unsafe repo = %+v, want failed with no cache path", r)
	}
	if s.Repos[1].Status != core.StatusOK {
		t.Errorf("safe repo = %+v, want ok", s.Repos[1])
	}
}

func TestRunReadsDefaultBranchFromRemote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.up.Git("branch", "--move", "trunk")

	s := f.run()

	if got := f.head(); got != "refs/heads/trunk" {
		t.Errorf("cache HEAD = %s, want refs/heads/trunk", got)
	}
	if got := s.Repos[0].Repo.DefaultBranch; got != "trunk" {
		t.Errorf("summary DefaultBranch = %q, want trunk", got)
	}
	if got := f.dst.Calls()[0].Repo.DefaultBranch; got != "trunk" {
		t.Errorf("destination got DefaultBranch %q, want trunk", got)
	}
}

// A default branch the fetch didn't bring leaves HEAD where it was, and destinations are told
// there is none, so they leave theirs too.
func TestRunMissingDefaultBranchLeavesHEAD(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	missing := f.repo()
	missing.DefaultBranch = "nope"

	s := f.runWith(f.options(coretest.NewSource("src", missing)))

	if got := f.head(); got != "refs/heads/main" {
		t.Errorf("cache HEAD = %s, want refs/heads/main", got)
	}
	if got := s.Repos[0].Repo.DefaultBranch; got != "" {
		t.Errorf("summary DefaultBranch = %q, want empty", got)
	}
	if calls := f.dst.Calls(); calls[len(calls)-1].Repo.DefaultBranch != "" {
		t.Errorf("destination got DefaultBranch %q, want empty", calls[len(calls)-1].Repo.DefaultBranch)
	}
}

func TestRunBacksUpEmptyRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	s := f.run()

	if r := s.Repos[0]; r.Status != core.StatusOK || r.Repo.DefaultBranch != "" {
		t.Errorf("repo = %+v, want ok with no default branch", r)
	}
	if n := len(f.dst.Calls()); n != 1 {
		t.Errorf("destination updated %d times, want 1", n)
	}
}

func TestRunRejectsBadOptions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for name, edit := range map[string]func(*core.RunOptions){
		"no concurrency": func(o *core.RunOptions) { o.Concurrency = 0 },
		"relative cache": func(o *core.RunOptions) { o.CacheRoot = "mirrors" },
		"no lock path":   func(o *core.RunOptions) { o.LockPath = "" },
		"no clock":       func(o *core.RunOptions) { o.Clock = nil },
	} {
		opts := f.options()
		edit(&opts)
		if _, err := core.Run(t.Context(), opts); err == nil {
			t.Errorf("%s: Run() error = nil, want one", name)
		}
	}
}
