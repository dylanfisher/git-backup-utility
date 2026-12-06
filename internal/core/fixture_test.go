package core_test

import (
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// t0 is the fake clock's time in every test; archive refs made then live under stamp0.
var t0 = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

const stamp0 = core.RefsArchive + "20261205T090000Z/"

// fixture is one run's collaborators: an upstream repo, the cache root, a fake destination and
// a fake clock that stands still unless a test moves it.
type fixture struct {
	t     *testing.T
	git   *git.Runner
	up    *gittest.Repo
	root  string
	lock  string
	state string
	clock *clocktest.Clock
	dst   *coretest.Destination
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	r := gittest.Runner(t)
	dir := t.TempDir()
	return &fixture{
		t:     t,
		git:   r,
		up:    gittest.NewRepo(t, r),
		root:  filepath.Join(dir, "mirrors"),
		lock:  filepath.Join(dir, "state", "run.lock"),
		state: filepath.Join(dir, "state", "state.json"),
		clock: clocktest.New(t0),
		dst:   coretest.NewDestination("dst"),
	}
}

// repo is the upstream repo as a source lists it, with no default branch, as the list source
// reports it.
func (f *fixture) repo() core.Repo {
	return core.Repo{Host: "example.com", Owner: "o", Name: "up", CloneURL: f.up.Dir}
}

// cacheDir is where the cache keeps f.repo().
func (f *fixture) cacheDir() string {
	return filepath.Join(f.root, "example.com", "o", "up.git")
}

func (f *fixture) options(sources ...core.Source) core.RunOptions {
	if len(sources) == 0 {
		sources = []core.Source{coretest.NewSource("src", f.repo())}
	}
	return core.RunOptions{
		Git:            f.git,
		CacheRoot:      f.root,
		LockPath:       f.lock,
		StatePath:      f.state,
		Sources:        sources,
		Destinations:   []core.Destination{f.dst},
		Concurrency:    4,
		RepackInterval: week,
		Clock:          f.clock,
		Log:            slog.New(slog.DiscardHandler),
	}
}

// run runs a backup of f.repo() and fails the test unless it succeeded.
func (f *fixture) run() core.Summary {
	f.t.Helper()
	s := f.runWith(f.options())
	if s.Failed() {
		f.t.Fatalf("run failed: %+v", s.Repos)
	}
	return s
}

func (f *fixture) runWith(opts core.RunOptions) core.Summary {
	f.t.Helper()
	s, err := core.Run(f.t.Context(), opts)
	if err != nil {
		f.t.Fatalf("Run() error: %v", err)
	}
	return s
}

// refs returns the cache repo's refs under prefix.
func (f *fixture) refs(prefix string) map[string]string {
	f.t.Helper()
	refs, err := f.git.ListRefs(f.t.Context(), f.cacheDir(), prefix)
	if err != nil {
		f.t.Fatal(err)
	}
	return refs
}

// kept returns the cache repo's live and archive refs: every ref but staging, which each fetch
// empties and fills again.
func (f *fixture) kept() map[string]string {
	f.t.Helper()
	refs := f.refs("")
	maps.DeleteFunc(refs, func(ref, _ string) bool { return strings.HasPrefix(ref, core.RefsIncoming) })
	return refs
}

// head returns the ref the cache repo's HEAD points at.
func (f *fixture) head() string {
	f.t.Helper()
	out, err := f.git.Run(f.t.Context(), git.Cmd{GitDir: f.cacheDir(), Args: []string{"symbolic-ref", "HEAD"}})
	if err != nil {
		f.t.Fatal(err)
	}
	return string(out[:len(out)-1])
}
