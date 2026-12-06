package core_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// week is the repack interval these tests run with.
const week = 7 * 24 * time.Hour

// repackingDest is a fake destination whose copies are repacked. Repack records the repo and
// returns failWith.
type repackingDest struct {
	*coretest.Destination

	mu       sync.Mutex
	repacked []string
	failWith error
}

var _ core.Repacker = (*repackingDest)(nil)

func (d *repackingDest) Repack(_ context.Context, repo core.Repo) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.repacked = append(d.repacked, repo.Label())
	return d.failWith
}

// repacks returns how many times Repack was called.
func (d *repackingDest) repacks() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.repacked)
}

// cachePacks returns how many pack files the cache repo holds.
func (f *fixture) cachePacks() int {
	f.t.Helper()
	packs, err := filepath.Glob(filepath.Join(f.cacheDir(), "objects", "pack", "pack-*.pack"))
	if err != nil {
		f.t.Fatal(err)
	}
	return len(packs)
}

// The cache turns off git's own maintenance as well as gc: newer gits repack on a fetch
// through `git maintenance run --auto` even with gc.auto=0.
func TestCacheTurnsOffAutomaticMaintenance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	for key, want := range map[string]string{"gc.auto": "0", "maintenance.auto": "false"} {
		out, err := f.git.Run(t.Context(), git.Cmd{GitDir: f.cacheDir(), Args: []string{"config", "--get", key}})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	for range 4 {
		f.up.Commit("more")
		f.run()
	}
	if got := f.cachePacks(); got != 5 {
		t.Errorf("the cache holds %d packs after 5 fetches and no repack due, want 5", got)
	}
}

// A cache made by an earlier gbu, without maintenance.auto, gets it on the next run.
func TestRunTurnsOffMaintenanceInAnOlderCache(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	old := git.InitOptions{RefFormat: "files", Config: []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "fetch.unpackLimit", Value: "1"}}}
	if err := f.git.Init(t.Context(), f.cacheDir(), old); err != nil {
		t.Fatal(err)
	}

	f.run()

	out, err := f.git.Run(t.Context(), git.Cmd{GitDir: f.cacheDir(), Args: []string{"config", "--get", "maintenance.auto"}})
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Errorf("maintenance.auto = %q, %v; want false", out, err)
	}
}

// The cache is repacked on the first run, then only once the interval has passed since the
// last repack, with an hour's slack for a schedule that starts a little early. The state
// keeps when.
func TestRunRepacksTheCacheOnTheInterval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	if got := f.repoState(f.repo()).LastRepack; !got.Equal(t0) {
		t.Errorf("LastRepack after the first run = %v, want %v", got, t0)
	}
	for range 3 {
		f.up.Commit("more")
		f.clock.Advance(24 * time.Hour)
		f.run()
	}
	if got := f.cachePacks(); got != 4 {
		t.Fatalf("the cache holds %d packs before the interval passed, want 4", got)
	}

	f.clock.Set(t0.Add(week - 30*time.Minute))
	f.run()

	if got := f.cachePacks(); got >= 4 {
		t.Errorf("the cache holds %d packs after the interval, want fewer than 4", got)
	}
	if got, want := f.repoState(f.repo()).LastRepack, t0.Add(week-30*time.Minute); !got.Equal(want) {
		t.Errorf("LastRepack = %v, want %v", got, want)
	}
	st := f.readState()
	r := core.Verify(t.Context(), core.VerifyOptions{Git: f.git, CacheRoot: f.root, State: &st})
	if len(r.Repos) != 1 || r.Repos[0].Cache != nil {
		t.Errorf("verify after the repack: %+v", r.Repos)
	}
}

// A repack that fails fails the repo, still updates its destinations, and leaves the last
// repack time as it was, so the next run tries again.
func TestRunFailedRepackFailsTheRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	f.up.Commit("two")
	f.clock.Advance(week)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "git")
	writeScript(t, wrapper, `for a in "$@"; do [ "$a" = repack ] && { echo 'fatal: no space left' >&2; exit 128; }; done
exec '`+gitPath+`' "$@"`)
	opts := f.options()
	if opts.Git, err = git.New(t.Context(), git.Options{Path: wrapper, Timeout: time.Minute}); err != nil {
		t.Fatal(err)
	}

	s := f.runWith(opts)

	r := s.Repos[0]
	if r.Status != core.StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "repack") {
		t.Errorf("repo = %v, %v; want failed with the repack's error", r.Status, r.Err)
	}
	if got := s.Repos[0].Destinations[0].Status; got != core.StatusOK {
		t.Errorf("destination = %v, want ok", got)
	}
	if got := f.repoState(f.repo()).LastRepack; !got.Equal(t0) {
		t.Errorf("LastRepack = %v, want the first run's %v", got, t0)
	}
}

// A destination that is a Repacker has its copy repacked after an update, on the same
// interval as the cache, tracked apart for each destination; one whose repack fails is
// failed and tried again on the next run.
func TestRunRepacksDestinationsOnTheInterval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	ok := &repackingDest{Destination: coretest.NewDestination("ok")}
	bad := &repackingDest{Destination: coretest.NewDestination("bad"), failWith: errors.New("disk full")}
	opts := f.options()
	opts.Destinations = []core.Destination{ok, bad}

	s := f.runWith(opts)
	if ok.repacks() != 1 || bad.repacks() != 1 {
		t.Fatalf("repacks on the first run: ok %d, bad %d; want 1 each", ok.repacks(), bad.repacks())
	}
	if d := s.Repos[0].Destinations[1]; d.Status != core.StatusFailed || d.Err == nil || !strings.Contains(d.Err.Error(), "disk full") {
		t.Errorf("bad = %v, %v; want failed with its repack's error", d.Status, d.Err)
	}

	f.clock.Advance(24 * time.Hour)
	bad.failWith = nil
	f.runWith(opts)
	if ok.repacks() != 1 || bad.repacks() != 2 {
		t.Errorf("repacks on the second run: ok %d, bad %d; want 1 and 2", ok.repacks(), bad.repacks())
	}
	e := f.repoState(f.repo())
	if got := e.Destinations["ok"].LastRepack; !got.Equal(t0) {
		t.Errorf("ok's LastRepack = %v, want %v", got, t0)
	}
	if got, want := e.Destinations["bad"].LastRepack, t0.Add(24*time.Hour); !got.Equal(want) {
		t.Errorf("bad's LastRepack = %v, want %v", got, want)
	}
}

func TestRunRefusesANonPositiveRepackInterval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	opts := f.options()
	opts.RepackInterval = 0
	if _, err := core.Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "repack interval") {
		t.Errorf("Run with no repack interval = %v, want an error naming it", err)
	}
}
