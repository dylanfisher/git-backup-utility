package git_test

import (
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// newBare creates an empty bare repository under t.TempDir() with Init.
func newBare(t *testing.T, r *git.Runner) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "bare.git")
	if err := r.Init(t.Context(), dir, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func listRefs(t *testing.T, r *git.Runner, gitDir, prefix string) map[string]string {
	t.Helper()
	refs, err := r.ListRefs(t.Context(), gitDir, prefix)
	if err != nil {
		t.Fatal(err)
	}
	return refs
}

func TestInitWritesSettings(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir := filepath.Join(t.TempDir(), "cache.git")

	err := r.Init(t.Context(), dir, git.InitOptions{
		RefFormat: "files",
		Config:    []git.Setting{{"gc.auto", "0"}, {"fetch.unpackLimit", "1"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]string{"gc.auto": "0", "fetch.unpackLimit": "1", "core.bare": "true"} {
		out, err := r.Run(t.Context(), git.Cmd{GitDir: dir, Args: []string{"config", "--get", key}})
		if err != nil {
			t.Fatal(err)
		}
		if got := string(out); got != want+"\n" {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestFetchStagesRefspecsAndPrunes(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	one := src.Commit("one")
	src.Git("branch", "feature")
	src.Git("tag", "v1")
	two := src.Commit("two")
	cache := newBare(t, r)
	refspecs := []string{"+refs/heads/*:refs/staged/heads/*"}

	if err := r.Fetch(t.Context(), cache, src.Dir, refspecs, true); err != nil {
		t.Fatal(err)
	}

	// Only the refspec's refs land: no tag follows, and nothing outside refs/staged/.
	want := map[string]string{"refs/staged/heads/main": two, "refs/staged/heads/feature": one}
	if got := listRefs(t, r, cache, ""); !maps.Equal(got, want) {
		t.Errorf("after the first fetch, refs = %v, want %v", got, want)
	}

	src.Git("branch", "--delete", "--force", "feature")
	if err := r.Fetch(t.Context(), cache, src.Dir, refspecs, true); err != nil {
		t.Fatal(err)
	}

	want = map[string]string{"refs/staged/heads/main": two}
	if got := listRefs(t, r, cache, "refs/staged/"); !maps.Equal(got, want) {
		t.Errorf("after the pruning fetch, refs = %v, want %v", got, want)
	}
}

func TestFetchRejectsRemoteThatLooksLikeAnOption(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	cache := newBare(t, r)

	if err := r.Fetch(t.Context(), cache, "--upload-pack=touch /tmp/x", []string{"refs/heads/*:refs/x/*"}, false); err == nil {
		t.Fatal("Fetch accepted a remote starting with '-'")
	}
}

func TestListRefsLimitsToPrefix(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	c := repo.Commit("one")
	repo.Git("tag", "v1")

	got := listRefs(t, r, filepath.Join(repo.Dir, ".git"), "refs/tags/")

	if want := map[string]string{"refs/tags/v1": c}; !maps.Equal(got, want) {
		t.Errorf("refs = %v, want %v", got, want)
	}
}

func TestUpdateRefsAppliesAll(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	one := src.Commit("one")
	two := src.Commit("two")
	cache := newBare(t, r)
	if err := r.Fetch(t.Context(), cache, src.Dir, []string{"refs/heads/main:refs/heads/main", "refs/heads/main:refs/heads/old"}, false); err != nil {
		t.Fatal(err)
	}

	err := r.UpdateRefs(t.Context(), cache, []git.RefUpdate{
		{Ref: "refs/heads/main", New: one, Old: two},
		{Ref: "refs/archive/main", New: two, MustNotExist: true},
		{Ref: "refs/heads/old", Old: two},
	})
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"refs/heads/main": one, "refs/archive/main": two}
	if got := listRefs(t, r, cache, ""); !maps.Equal(got, want) {
		t.Errorf("refs = %v, want %v", got, want)
	}
}

func TestUpdateRefsAppliesNoneWhenOneFails(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	one := src.Commit("one")
	two := src.Commit("two")
	cache := newBare(t, r)
	if err := r.Fetch(t.Context(), cache, src.Dir, []string{"refs/heads/main:refs/heads/main"}, false); err != nil {
		t.Fatal(err)
	}
	before := listRefs(t, r, cache, "")

	err := r.UpdateRefs(t.Context(), cache, []git.RefUpdate{
		{Ref: "refs/heads/new", New: one},
		{Ref: "refs/heads/main", New: one, Old: one}, // main is at two, so this fails
	})

	var gerr *git.Error
	if !errors.As(err, &gerr) {
		t.Fatalf("UpdateRefs = %v, want a *git.Error", err)
	}
	if got := listRefs(t, r, cache, ""); !maps.Equal(got, before) {
		t.Errorf("refs = %v, want them unchanged at %v (main at %s)", got, before, two)
	}
}

func TestUpdateRefsRejectsMustNotExistOnExistingRef(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	c := repo.Commit("one")

	err := r.UpdateRefs(t.Context(), filepath.Join(repo.Dir, ".git"), []git.RefUpdate{{Ref: "refs/heads/main", New: c, MustNotExist: true}})

	if err == nil {
		t.Fatal("UpdateRefs created a ref that exists")
	}
}

func TestUpdateRefsKeepsNewlineInsideOneCommand(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	one := repo.Commit("one")
	two := repo.Commit("two")
	gitDir := filepath.Join(repo.Dir, ".git")

	// Read as lines, this would be a second command that moves main.
	err := r.UpdateRefs(t.Context(), gitDir, []git.RefUpdate{{Ref: "refs/heads/x\nupdate refs/heads/main " + one, New: one}})

	if err == nil {
		t.Error("UpdateRefs accepted a ref name with a newline")
	}
	if got := listRefs(t, r, gitDir, "refs/heads/")["refs/heads/main"]; got != two {
		t.Errorf("main = %s, want it unchanged at %s", got, two)
	}
}

func TestSetHEADAndDefaultBranch(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Commit("one")
	src.Git("switch", "--quiet", "--create", "trunk")
	cache := newBare(t, r)

	branch, err := r.DefaultBranch(t.Context(), src.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "refs/heads/trunk" {
		t.Fatalf("DefaultBranch = %q, want refs/heads/trunk", branch)
	}
	if err := r.SetHEAD(t.Context(), cache, branch); err != nil {
		t.Fatal(err)
	}

	out, err := r.Run(t.Context(), git.Cmd{GitDir: cache, Args: []string{"symbolic-ref", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "refs/heads/trunk\n" {
		t.Errorf("HEAD = %q, want refs/heads/trunk", out)
	}
}

func TestDefaultBranchOfEmptyRemote(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)

	_, err := r.DefaultBranch(t.Context(), newBare(t, r))

	if !errors.Is(err, git.ErrNoHEAD) {
		t.Fatalf("DefaultBranch = %v, want ErrNoHEAD", err)
	}
}

func TestDefaultBranchOfDetachedHEAD(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Commit("one")
	src.Git("switch", "--quiet", "--detach")

	_, err := r.DefaultBranch(t.Context(), src.Dir)

	if !errors.Is(err, git.ErrNoHEAD) {
		t.Fatalf("DefaultBranch = %v, want ErrNoHEAD", err)
	}
}

func TestIsAncestor(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	one := repo.Commit("one")
	two := repo.Commit("two")
	gitDir := filepath.Join(repo.Dir, ".git")

	for _, tt := range []struct {
		ancestor, descendant string
		want                 bool
	}{{one, two, true}, {two, one, false}, {two, two, true}} {
		got, err := r.IsAncestor(t.Context(), gitDir, tt.ancestor, tt.descendant)
		if err != nil {
			t.Fatal(err)
		}
		if got != tt.want {
			t.Errorf("IsAncestor(%s, %s) = %v, want %v", tt.ancestor, tt.descendant, got, tt.want)
		}
	}
}

func TestIsAncestorFailsOnMissingCommit(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	one := repo.Commit("one")

	_, err := r.IsAncestor(t.Context(), filepath.Join(repo.Dir, ".git"), "1111111111111111111111111111111111111111", one)

	if err == nil {
		t.Fatal("IsAncestor of a missing commit succeeded, want an error")
	}
}
