package git_test

import (
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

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

func TestUpdateRefsRejectsBadInputBeforeRunningGit(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	one := repo.Commit("one")
	two := repo.Commit("two")
	repo.Git("branch", "other", one)
	gitDir := filepath.Join(repo.Dir, ".git")
	before := listRefs(t, r, gitDir, "")
	// In the -z stream a NUL ends a field, so each of these would run a second command that
	// moves refs/heads/other.
	smuggled := "\x00update refs/heads/other\x00" + two + "\x00"

	for name, u := range map[string]git.RefUpdate{
		"NUL in Ref": {Ref: "refs/heads/x" + smuggled, New: one},
		"NUL in New": {Ref: "refs/heads/x", New: one + smuggled},
		"NUL in Old": {Ref: "refs/heads/main", New: one, Old: two + smuggled},
		"HEAD":       {Ref: "HEAD", New: one},
		"no refs/":   {Ref: "heads/main", New: one},
	} {
		err := r.UpdateRefs(t.Context(), gitDir, []git.RefUpdate{u})
		var gerr *git.Error
		if err == nil || errors.As(err, &gerr) {
			t.Errorf("%s: UpdateRefs = %v, want an error before git runs", name, err)
		}
	}
	if got := listRefs(t, r, gitDir, ""); !maps.Equal(got, before) {
		t.Errorf("refs = %v, want them unchanged at %v", got, before)
	}
	if head := repo.Git("rev-parse", "HEAD"); head != two {
		t.Errorf("HEAD = %s, want it unchanged at %s", head, two)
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
