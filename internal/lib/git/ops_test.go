package git_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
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

// A lock held on one ref, as a git killed mid-write leaves behind, must stop the whole fetch:
// no other ref moves and nothing is pruned.
func TestFetchUpdatesRefsAllOrNothing(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Commit("one")
	src.Git("branch", "feature")
	src.Git("branch", "other")
	cache := newBare(t, r)
	refspecs := []string{"+refs/heads/*:refs/heads/*"}
	if err := r.Fetch(t.Context(), cache, src.Dir, refspecs, true); err != nil {
		t.Fatal(err)
	}
	before := listRefs(t, r, cache, "")
	src.Commit("two")
	src.Git("branch", "--force", "other", "main")
	src.Git("branch", "--delete", "--force", "feature")
	if err := os.WriteFile(filepath.Join(cache, "refs", "heads", "other.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := r.Fetch(t.Context(), cache, src.Dir, refspecs, true)

	if err == nil {
		t.Fatal("Fetch succeeded with a ref locked, want an error")
	}
	if got := listRefs(t, r, cache, ""); !maps.Equal(got, before) {
		t.Errorf("refs = %v, want them unchanged at %v", got, before)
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

// A clone has refs/remotes/origin/HEAD, which `ls-remote <remote> HEAD` also lists, because
// the pattern matches the end of a ref name. Only the line for HEAD itself counts.
func TestDefaultBranchIgnoresOtherSymrefsEndingInHEAD(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Commit("one")
	src.Git("switch", "--quiet", "--create", "trunk")
	src.Git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/heads/main")

	got, err := r.DefaultBranch(t.Context(), src.Dir)
	if err != nil || got != "refs/heads/trunk" {
		t.Errorf("DefaultBranch = %q, %v; want refs/heads/trunk", got, err)
	}

	src.Git("switch", "--quiet", "--detach")
	if _, err := r.DefaultBranch(t.Context(), src.Dir); !errors.Is(err, git.ErrNoHEAD) {
		t.Errorf("with HEAD detached, DefaultBranch = %v, want ErrNoHEAD", err)
	}

	// ls-remote lists no symref for a HEAD whose branch doesn't exist, so the clone's
	// refs/remotes/origin/HEAD is the only symref line left.
	src.Git("symbolic-ref", "HEAD", "refs/heads/missing")
	if _, err := r.DefaultBranch(t.Context(), src.Dir); !errors.Is(err, git.ErrNoHEAD) {
		t.Errorf("with HEAD naming a missing branch, DefaultBranch = %v, want ErrNoHEAD", err)
	}
}

func TestFetchRefusesTransportsOutsideTheAllowList(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	cache := newBare(t, r)

	err := r.Fetch(t.Context(), cache, "fd::3", []string{"refs/heads/*:refs/x/*"}, false)

	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("Fetch over fd:: = %v, want git's \"not allowed\" error", err)
	}
}

func TestFetchRejectsRelativeLocalRemote(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	cache := newBare(t, r)

	for _, remote := range []string{"src", "./src", "../src", "dir/src", "dir/a:b"} {
		err := r.Fetch(t.Context(), cache, remote, []string{"refs/heads/*:refs/x/*"}, false)
		var gerr *git.Error
		if err == nil || errors.As(err, &gerr) || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("Fetch from %q = %v, want an error saying it must be absolute, before git runs", remote, err)
		}
	}
}

func TestOperationsRejectRelativeGitDir(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	c := src.Commit("one")
	ctx := t.Context()
	const rel = "cache.git"

	calls := map[string]func() error{
		"Init":       func() error { return r.Init(ctx, rel, git.InitOptions{}) },
		"Fetch":      func() error { return r.Fetch(ctx, rel, src.Dir, []string{"refs/heads/*:refs/x/*"}, false) },
		"ListRefs":   func() error { _, err := r.ListRefs(ctx, rel, ""); return err },
		"UpdateRefs": func() error { return r.UpdateRefs(ctx, rel, []git.RefUpdate{{Ref: "refs/heads/x", New: c}}) },
		"SetHEAD":    func() error { return r.SetHEAD(ctx, rel, "refs/heads/main") },
		"IsAncestor": func() error { _, err := r.IsAncestor(ctx, rel, c, c); return err },
		"Push":       func() error { return r.Push(ctx, rel, src.Dir, []string{"refs/heads/*:refs/heads/*"}, false) },
	}
	for name, call := range calls {
		err := call()
		var gerr *git.Error
		if err == nil || errors.As(err, &gerr) || !strings.Contains(err.Error(), "absolute") {
			t.Errorf("%s with a relative git dir = %v, want an error saying it must be absolute, before git runs", name, err)
		}
	}
}
