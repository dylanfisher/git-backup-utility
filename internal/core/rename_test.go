package core_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// renamed returns repo under a new owner and name, as a source lists it after a rename.
func renamed(repo core.Repo, owner, name string) core.Repo {
	repo.Owner, repo.Name = owner, name
	return repo
}

func TestRunMovesTheCacheOfARenamedRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, _ := f.twoRepos()
	moved := renamed(a, "p", "c")

	s := f.runWith(f.options(coretest.NewSource("src", moved)))

	if s.Failed() || s.Repos[0].MovedFrom != "example.com/o/a.git" {
		t.Fatalf("run: %+v, want ok and moved from example.com/o/a.git", s.Repos)
	}
	if _, err := os.Stat(filepath.Join(f.root, "example.com", "o", "a.git")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old cache folder: %v, want gone", err)
	}
	if e := f.repoState(moved); e.Place != (core.Place{Host: "example.com", Owner: "p", Name: "c"}) || !e.UnlistedSince.IsZero() {
		t.Errorf("state = %+v, want the new place and listed", e)
	}
	// The fake destination is no Renamer, so its old copy stays, and the summary says where.
	if d := s.Repos[0].Destinations[0]; d.Left != "example.com/o/a.git" || d.Status != core.StatusOK {
		t.Errorf("destination = %+v, want ok with the old copy left at example.com/o/a.git", d)
	}
	if d := f.repoState(moved).Destinations["dst"]; d.Place != (core.Place{Host: "example.com", Owner: "p", Name: "c"}) {
		t.Errorf("destination place = %+v, want the new one", d.Place)
	}
}

// A rename onto a cache folder that is taken fails the repo loudly, moves nothing, fetches
// nothing and keeps the old place in the state, so the next run tries again.
func TestRunFailsACacheRenameOntoATakenFolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, _ := f.twoRepos()
	moved := renamed(a, "o", "c")
	taken := filepath.Join(f.root, "example.com", "o", "c.git")
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	sent := len(f.dst.Calls())

	s := f.runWith(f.options(coretest.NewSource("src", moved)))

	r := s.Repos[0]
	if r.Status != core.StatusFailed || !errors.Is(r.Err, fs.ErrExist) || !s.Failed() {
		t.Fatalf("repo = %s, %v; want failed with fs.ErrExist", r.Status, r.Err)
	}
	if _, err := os.Stat(filepath.Join(f.root, "example.com", "o", "a.git", "HEAD")); err != nil {
		t.Errorf("old cache folder: %v", err)
	}
	if got := len(f.dst.Calls()); got != sent {
		t.Errorf("destination got %d more updates, want none", got-sent)
	}
	if e := f.repoState(moved); e.Name != "a" || e.Result.Status != core.StatusFailed {
		t.Errorf("state = %+v, want the old place and a failed result", e)
	}

	if err := os.Remove(taken); err != nil {
		t.Fatal(err)
	}
	if s := f.runWith(f.options(coretest.NewSource("src", moved))); s.Failed() || s.Repos[0].MovedFrom == "" {
		t.Fatalf("next run: %+v, want the cache moved", s.Repos)
	}
}

// Two renames in a chain, b to c and a to b, both go through in one run, whatever their order.
func TestRunMovesAChainOfRenames(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.upstream("a"), f.upstream("b")
	a.ID, b.ID = "example.com/1", "example.com/2"
	if s := f.runWith(f.options(coretest.NewSource("src", a, b))); s.Failed() {
		t.Fatalf("first run failed: %+v", s.Repos)
	}

	s := f.runWith(f.options(coretest.NewSource("src", renamed(a, "o", "b"), renamed(b, "o", "c"))))

	if s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}
	for _, repo := range []core.Repo{renamed(a, "o", "b"), renamed(b, "o", "c")} {
		if e := f.repoState(repo); e.Name != repo.Name {
			t.Errorf("%s at %+v, want %s", repo.ID, e.Place, repo.Name)
		}
	}
	// a is listed first, so its move waits for b's.
	if got := []string{s.Repos[0].MovedFrom, s.Repos[1].MovedFrom}; !slices.Equal(got, []string{"example.com/o/a.git", "example.com/o/b.git"}) {
		t.Errorf("moved from %v, want a's and b's old folders", got)
	}
	des, err := os.ReadDir(filepath.Join(f.root, "example.com", "o"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	if !slices.Equal(names, []string{"b.git", "c.git"}) {
		t.Errorf("cache holds %v, want [b.git c.git]", names)
	}
}
