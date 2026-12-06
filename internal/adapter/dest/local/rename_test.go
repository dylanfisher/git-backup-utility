package local_test

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

var _ core.Renamer = (*local.Destination)(nil)

// renameRun is two runs of one upstream repo through the real cache and a local destination,
// listed by a source that renames it in between.
type renameRun struct {
	f      *fixture
	dir    string
	root   string
	dest   *local.Destination
	before core.Repo
	after  core.Repo
}

func newRenameRun(t *testing.T) *renameRun {
	t.Helper()
	f := newFixture(t)
	dir := t.TempDir()
	root := filepath.Join(dir, "backups")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	before := core.Repo{ID: "example.com/42", Host: "example.com", Owner: "me", Name: "old", CloneURL: f.src.Dir, DefaultBranch: "trunk"}
	after := before
	after.Owner, after.Name = "org", "new"
	return &renameRun{f: f, dir: dir, root: root, dest: local.New("disk", root, f.r, f.clk), before: before, after: after}
}

// run backs up repo, as a source called src lists it, and returns the summary.
func (rr *renameRun) run(t *testing.T, repo core.Repo) core.Summary {
	t.Helper()
	s, err := core.Run(t.Context(), core.RunOptions{
		Git:            rr.f.r,
		CacheRoot:      filepath.Join(rr.dir, "mirrors"),
		LockPath:       filepath.Join(rr.dir, "state", "run.lock"),
		StatePath:      filepath.Join(rr.dir, "state", "state.json"),
		Sources:        []core.Source{coretest.NewSource("src", repo)},
		Destinations:   []core.Destination{rr.dest},
		Concurrency:    1,
		RepackInterval: 24 * time.Hour,
		Clock:          rr.f.clk,
		Log:            slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// bareRepos returns the folders ending in .git under root, relative to it, sorted.
func bareRepos(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasSuffix(path, ".git") {
			rel, err := filepath.Rel(root, path)
			found = append(found, rel)
			if err != nil {
				return err
			}
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(found)
	return found
}

// The plan's check for a rename: afterwards the destination holds one copy, under the new
// name, with the history it had, and so does the cache.
func TestRunMovesARenamedRepo(t *testing.T) {
	t.Parallel()
	rr := newRenameRun(t)
	if s := rr.run(t, rr.before); s.Failed() {
		t.Fatalf("first run failed: %+v", s.Repos)
	}
	trunk := rr.f.src.Git("rev-parse", "trunk")

	s := rr.run(t, rr.after)

	if s.Failed() {
		t.Fatalf("second run failed: %+v", s.Repos)
	}
	oldRel, newRel := filepath.Join("example.com", "me", "old.git"), filepath.Join("example.com", "org", "new.git")
	if got := bareRepos(t, rr.root); !slices.Equal(got, []string{newRel}) {
		t.Errorf("destination holds %v, want only %s", got, newRel)
	}
	if got := bareRepos(t, filepath.Join(rr.dir, "mirrors")); !slices.Equal(got, []string{newRel}) {
		t.Errorf("cache holds %v, want only %s", got, newRel)
	}
	if got := rr.f.refs(t, filepath.Join(rr.root, newRel), "refs/heads/trunk")["refs/heads/trunk"]; got != trunk {
		t.Errorf("moved copy's trunk = %q, want %s", got, trunk)
	}
	r := s.Repos[0]
	if r.MovedFrom != oldRel || r.Destinations[0].MovedFrom != oldRel || r.Destinations[0].Left != "" {
		t.Errorf("repo moved from %q, destination %+v; want both moved from %s", r.MovedFrom, r.Destinations[0], oldRel)
	}
}

// A rename whose new place at the destination is taken fails the repo there and touches
// neither copy; the cache still moves and the run tries again next time.
func TestRunFailsARenameOntoATakenPlace(t *testing.T) {
	t.Parallel()
	rr := newRenameRun(t)
	if s := rr.run(t, rr.before); s.Failed() {
		t.Fatalf("first run failed: %+v", s.Repos)
	}
	taken := filepath.Join(rr.root, "example.com", "org", "new.git")
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(taken, "someone-elses")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	s := rr.run(t, rr.after)

	d := s.Repos[0].Destinations[0]
	if d.Status != core.StatusFailed || !errors.Is(d.Err, fs.ErrExist) {
		t.Fatalf("destination = %+v, want failed with fs.ErrExist", d)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the taken place changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rr.root, "example.com", "me", "old.git", "HEAD")); err != nil {
		t.Errorf("the old copy changed: %v", err)
	}

	// Once the place is free, the next run moves the copy.
	if err := os.RemoveAll(taken); err != nil {
		t.Fatal(err)
	}
	if s := rr.run(t, rr.after); s.Failed() || s.Repos[0].Destinations[0].MovedFrom == "" {
		t.Fatalf("third run: %+v, want the copy moved", s.Repos)
	}
	if got := bareRepos(t, rr.root); !slices.Equal(got, []string{filepath.Join("example.com", "org", "new.git")}) {
		t.Errorf("destination holds %v, want only the new name", got)
	}
}

func TestRenameWithNoOldCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	to := f.repo
	to.Name = "renamed"

	_, err := local.New("disk", root, f.r, f.clk).Rename(t.Context(), f.repo, to)

	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename() error = %v, want fs.ErrNotExist", err)
	}
	if got := bareRepos(t, root); len(got) != 0 {
		t.Errorf("Rename made %v", got)
	}
}

func TestRenameRefusesAMissingRoot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := filepath.Join(t.TempDir(), "unmounted")
	to := f.repo
	to.Name = "renamed"

	_, err := local.New("disk", root, f.r, f.clk).Rename(t.Context(), f.repo, to)

	if err == nil || errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "mounted") {
		t.Errorf("Rename() error = %v, want the missing root reported, not a missing copy", err)
	}
}
