package core_test

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
)

// readState returns the state file a run wrote.
func (f *fixture) readState() core.State {
	f.t.Helper()
	var st core.State
	if err := file.ReadJSON(f.state, &st); err != nil {
		f.t.Fatalf("read state: %v", err)
	}
	return st
}

// repoState returns the state's entry for repo, failing the test if there is none.
func (f *fixture) repoState(repo core.Repo) *core.RepoState {
	f.t.Helper()
	key, err := repo.Key()
	if err != nil {
		f.t.Fatal(err)
	}
	e := f.readState().Repos[key]
	if e == nil {
		f.t.Fatalf("state has no entry for %s", key)
	}
	return e
}

// twoRepos makes two upstream repos, a with a stable ID and b without one, and backs both up
// once from a source called src.
func (f *fixture) twoRepos() (core.Repo, core.Repo) {
	f.t.Helper()
	a, b := f.upstream("a"), f.upstream("b")
	a.ID = "example.com/1"
	if s := f.runWith(f.options(coretest.NewSource("src", a, b))); s.Failed() {
		f.t.Fatalf("first run failed: %+v", s.Repos)
	}
	return a, b
}

func TestRunRecordsResultsInTheState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")

	s := f.run()

	st := f.readState()
	if st.LastRun == nil || !st.LastRun.Started.Equal(t0) || st.LastRun.Failed || !st.LastSuccess.Equal(s.Finished) {
		t.Errorf("last run %+v, last success %v; want a run at %v that succeeded", st.LastRun, st.LastSuccess, t0)
	}
	if got := st.LastRun.Sources; len(got) != 1 || got[0] != (core.SourceRecord{Name: "src", Listed: 1}) {
		t.Errorf("sources = %+v, want src with 1 repo", got)
	}
	e := f.repoState(f.repo())
	want := core.Result{Status: core.StatusOK, At: s.Finished}
	if e.Result != want || e.Place != (core.Place{Host: "example.com", Owner: "o", Name: "up"}) || !slices.Equal(e.Sources, []string{"src"}) {
		t.Errorf("repo state = %+v, want ok at example.com/o/up from src", e)
	}
	if d := e.Destinations["dst"]; d == nil || d.Result != want || d.Place != e.Place {
		t.Errorf("destination state = %+v, want ok at %+v", d, e.Place)
	}
	info, err := os.Stat(f.state)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("state mode = %v, want 0600", perm)
	}
}

func TestRunRecordsAFailureInTheState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	bad := core.Repo{Host: "example.com", Owner: "o", Name: "bad", CloneURL: filepath.Join(t.TempDir(), "missing")}

	s := f.runWith(f.options(coretest.NewSource("src", bad)))

	st := f.readState()
	if !st.LastRun.Failed || !st.LastSuccess.IsZero() {
		t.Errorf("last run failed = %v, last success %v; want failed and none", st.LastRun.Failed, st.LastSuccess)
	}
	if e := f.repoState(bad); e.Result.Status != core.StatusFailed || e.Result.Error != s.Repos[0].Err.Error() {
		t.Errorf("result = %+v, want failed with %q", e.Result, s.Repos[0].Err)
	}
}

func TestDryRunWritesNoState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	opts := f.options()
	opts.DryRun = true

	f.runWith(opts)

	if _, err := os.Stat(f.state); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("state file after a dry run: %v", err)
	}
}

// The plan's check for a deletion: a repo the source no longer lists keeps its backup and is
// flagged as no longer listed, and the run doesn't fail for it. A source's filters can drop a
// repo as well as a deletion can, so the flag doesn't claim the repo is gone upstream.
func TestRunFlagsAnUnlistedRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.twoRepos()
	f.clock.Advance(time.Hour)

	s := f.runWith(f.options(coretest.NewSource("src", a)))

	if s.Failed() {
		t.Fatalf("run failed: %+v", s)
	}
	if !slices.Equal(s.Unlisted, []string{"example.com/o/b.git"}) {
		t.Errorf("summary Unlisted = %v, want [example.com/o/b.git]", s.Unlisted)
	}
	if e := f.repoState(b); !e.UnlistedSince.Equal(t0.Add(time.Hour)) {
		t.Errorf("b unlisted since %v, want %v", e.UnlistedSince, t0.Add(time.Hour))
	}
	if e := f.repoState(a); !e.UnlistedSince.IsZero() {
		t.Errorf("a unlisted since %v, want listed", e.UnlistedSince)
	}
	if _, err := os.Stat(filepath.Join(f.root, "example.com", "o", "b.git", "HEAD")); err != nil {
		t.Errorf("b's cache: %v", err)
	}

	// A later run keeps the date it first went.
	f.clock.Advance(time.Hour)
	f.runWith(f.options(coretest.NewSource("src", a)))
	if e := f.repoState(b); !e.UnlistedSince.Equal(t0.Add(time.Hour)) {
		t.Errorf("b unlisted since %v after another run, want %v", e.UnlistedSince, t0.Add(time.Hour))
	}
}

// The plan's check for a repo that comes back: listed again, it loses its flag.
func TestRunClearsTheFlagWhenARepoComesBack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.twoRepos()
	f.runWith(f.options(coretest.NewSource("src", a)))

	s := f.runWith(f.options(coretest.NewSource("src", a, b)))

	if s.Failed() || len(s.Unlisted) != 0 {
		t.Errorf("run failed = %v, Unlisted = %v; want ok and none unlisted", s.Failed(), s.Unlisted)
	}
	if e := f.repoState(b); !e.UnlistedSince.IsZero() || e.Result.Status != core.StatusOK {
		t.Errorf("b = %+v, want listed and ok", e)
	}
}

// The plan's check for a listing error: a source that fails to list, wholly or partly, flags
// none of its repos unlisted, and neither does a source that left the config.
func TestRunFlagsNothingAfterAListingError(t *testing.T) {
	t.Parallel()
	for name, src := range map[string]func(a core.Repo) *coretest.Source{
		"failed": func(core.Repo) *coretest.Source {
			s := coretest.NewSource("src")
			s.Fail(errors.New("API down"))
			return s
		},
		"partial": func(a core.Repo) *coretest.Source {
			s := coretest.NewSource("src", a)
			s.FailPartly(errors.New("page 2 failed"))
			return s
		},
		"removed": func(a core.Repo) *coretest.Source { return coretest.NewSource("other", a) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			a, b := f.twoRepos()

			s := f.runWith(f.options(src(a)))

			if len(s.Unlisted) != 0 {
				t.Errorf("Unlisted = %v, want none", s.Unlisted)
			}
			if e := f.repoState(b); !e.UnlistedSince.IsZero() {
				t.Errorf("b unlisted since %v, want not flagged", e.UnlistedSince)
			}
		})
	}
}

// A state file that doesn't match gbu's shape is discarded with a warning, and the run backs up
// as on a first run.
func TestRunDiscardsAStateThatDoesNotMatch(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"not JSON":    "{garbage",
		"unknown key": `{"version": 2, "repos": {}}`,
		"bad place":   `{"repos": {"id:x": {"host": "h", "owner": "..", "name": "n", "sources": [], "result": {"status": "ok", "at": "2026-12-05T09:00:00Z"}}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.up.Commit("one")
			if err := os.MkdirAll(filepath.Dir(f.state), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.state, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			opts := f.options()
			opts.Log = slog.New(slog.NewTextHandler(&log, nil))

			s := f.runWith(opts)

			if s.Failed() {
				t.Fatalf("run failed: %+v", s.Repos)
			}
			if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "discarded") {
				t.Errorf("log has no warning about the discarded state:\n%s", log.String())
			}
			if e := f.repoState(f.repo()); e.Result.Status != core.StatusOK {
				t.Errorf("state after the run = %+v, want the new run recorded", e)
			}
		})
	}
}

// A state file that can't be read at all stops the run before it changes anything: writing
// over it could hide why.
func TestRunStopsOnAnUnreadableState(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	if err := os.MkdirAll(f.state, 0o700); err != nil { // a folder where the file belongs
		t.Fatal(err)
	}

	if _, err := core.Run(t.Context(), f.options()); err == nil {
		t.Fatal("Run() error = nil, want the unreadable state reported")
	}
	if _, err := os.Stat(f.cacheDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("cache made despite the error: %v", err)
	}
}

// ReadState tells a missing file, a file that doesn't match gbu's shape, and a file it can't
// read apart, so gbu status can say which.
func TestReadState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good.json", `{"last_success": "2026-12-05T03:00:00Z", "repos": {"id:1": {"id": "1", "host": "h", "owner": "o", "name": "n", "sources": ["s"], "result": {"status": "ok", "at": "2026-12-05T03:00:00Z"}}}}`)
	st, err := core.ReadState(good)
	if err != nil {
		t.Fatalf("ReadState(good) error = %v", err)
	}
	if want := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC); !st.LastSuccess.Equal(want) || st.Repos["id:1"] == nil {
		t.Errorf("ReadState(good) = %+v, want the file's contents", st)
	}
	if _, err := core.ReadState(filepath.Join(dir, "missing.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadState(missing) error = %v, want fs.ErrNotExist", err)
	}
	for name, body := range map[string]string{
		"not JSON":  "{garbage",
		"bad place": `{"repos": {"id:x": {"host": "h", "owner": "..", "name": "n", "sources": [], "result": {"status": "ok", "at": "2026-12-05T09:00:00Z"}}}}`,
	} {
		if _, err := core.ReadState(write(name, body)); !errors.Is(err, core.ErrStateMismatch) {
			t.Errorf("ReadState(%s) error = %v, want ErrStateMismatch", name, err)
		}
	}
	if _, err := core.ReadState(dir); err == nil || errors.Is(err, core.ErrStateMismatch) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadState(a folder) error = %v, want a read error", err)
	}
}
