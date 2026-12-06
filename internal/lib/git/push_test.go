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

func fileURL(path string) string { return "file://" + path }

func TestPushSendsRefspecsAndPrunes(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	c := src.Commit("one")
	src.Git("branch", "gone")
	src.Git("tag", "v1")
	src.Git("update-ref", "refs/other/x", c)
	target := newBare(t, r)
	specs := []string{"+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"}
	gitDir := filepath.Join(src.Dir, ".git")

	if err := r.Push(t.Context(), gitDir, fileURL(target), specs, true); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"refs/heads/main": c, "refs/heads/gone": c, "refs/tags/v1": c}
	if got := listRefs(t, r, target, ""); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}

	src.Git("branch", "--delete", "gone")
	if err := r.Push(t.Context(), gitDir, fileURL(target), specs, true); err != nil {
		t.Fatal(err)
	}
	delete(want, "refs/heads/gone")
	if got := listRefs(t, r, target, ""); !maps.Equal(got, want) {
		t.Errorf("after a prune, target refs = %v, want %v", got, want)
	}
}

// --atomic: a push that can't make one update makes none.
func TestPushUpdatesRefsAllOrNothing(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	one := src.Commit("one")
	target := newBare(t, r)
	gitDir := filepath.Join(src.Dir, ".git")
	if err := r.Push(t.Context(), gitDir, target, []string{"refs/heads/main:refs/heads/a"}, false); err != nil {
		t.Fatal(err)
	}
	src.Git("reset", "--quiet", "--hard", "HEAD")
	src.Git("commit", "--quiet", "--amend", "--allow-empty", "--message=rewritten")

	err := r.Push(t.Context(), gitDir, target, []string{"refs/heads/main:refs/heads/a", "refs/heads/main:refs/heads/b"}, false)

	if err == nil {
		t.Fatal("a non-forced push over a rewritten branch succeeded")
	}
	if got, want := listRefs(t, r, target, ""), map[string]string{"refs/heads/a": one}; !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want them unchanged at %v", got, want)
	}
}

func TestPushRejectsRemoteThatLooksLikeAnOption(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	err := r.Push(t.Context(), newBare(t, r), "--receive-pack=touch /tmp/x", []string{"refs/heads/*:refs/heads/*"}, false)
	var gerr *git.Error
	if err == nil || errors.As(err, &gerr) {
		t.Fatalf("Push = %v, want an error before git runs", err)
	}
}

func TestRemoteRefsListsRefsWithoutHEADOrPeeledTags(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	c := src.Commit("one")
	src.Git("tag", "--annotate", "--message=v1", "v1")
	tag := src.Git("rev-parse", "refs/tags/v1")

	got, err := r.RemoteRefs(t.Context(), fileURL(src.Dir), git.RemoteRefsOptions{})

	if want := map[string]string{"refs/heads/main": c, "refs/tags/v1": tag}; err != nil || !maps.Equal(got, want) {
		t.Errorf("RemoteRefs = %v, %v; want %v", got, err, want)
	}
}

func TestRemoteRefsOfAMissingRepoFails(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	missing := filepath.Join(t.TempDir(), "missing.git")

	_, err := r.RemoteRefs(t.Context(), fileURL(missing), git.RemoteRefsOptions{})

	if err == nil || !strings.Contains(err.Error(), "does not appear to be a git repository") {
		t.Errorf("RemoteRefs = %v, want git's missing-repository error", err)
	}
	if _, serr := os.Stat(missing); !errors.Is(serr, os.ErrNotExist) {
		t.Errorf("RemoteRefs without InitBare created %s", missing)
	}
}

// InitBare runs on the remote through the upload-pack command. On an existing repository it
// leaves the refs alone and points HEAD at the given branch.
func TestRemoteRefsInitBareCreatesTheRepoAndSetsHEAD(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	target := filepath.Join(t.TempDir(), "sub", "new.git")
	opts := git.RemoteRefsOptions{InitBare: true, HEAD: "refs/heads/trunk"}

	got, err := r.RemoteRefs(t.Context(), fileURL(target), opts)
	if err != nil || len(got) != 0 {
		t.Fatalf("RemoteRefs = %v, %v; want an empty new repo", got, err)
	}
	if head := headOf(t, r, target); head != "refs/heads/trunk" {
		t.Errorf("HEAD = %q, want refs/heads/trunk", head)
	}

	src := gittest.NewRepo(t, r)
	c := src.Commit("one")
	if err := r.Push(t.Context(), filepath.Join(src.Dir, ".git"), target, []string{"refs/heads/main:refs/heads/main"}, false); err != nil {
		t.Fatal(err)
	}
	opts.HEAD = "refs/heads/main"
	got, err = r.RemoteRefs(t.Context(), fileURL(target), opts)
	if want := map[string]string{"refs/heads/main": c}; err != nil || !maps.Equal(got, want) {
		t.Errorf("RemoteRefs on an existing repo = %v, %v; want %v", got, err, want)
	}
	if head := headOf(t, r, target); head != "refs/heads/main" {
		t.Errorf("HEAD = %q, want refs/heads/main", head)
	}
}

// The path reaches the remote shell only as an argument git quotes, and HEAD only in quotes
// gbu writes, so neither can run a command.
func TestRemoteRefsInitBareQuotesHostileValues(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir := t.TempDir()
	pwned := filepath.Join(dir, "pwned")
	// A shell that read the path would expand $(echo x) and `echo y` and end the word at the
	// quotes or the ;, and the repo would land somewhere else.
	target := filepath.Join(dir, "a'b\"$(echo x)`echo y`;c d~.git")

	_, err := r.RemoteRefs(t.Context(), fileURL(strings.ReplaceAll(target, " ", "%20")), git.RemoteRefsOptions{InitBare: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "HEAD")); err != nil {
		t.Errorf("no repo at the hostile path: %v", err)
	}

	// Quoted as it should be, each is one invalid ref name that symbolic-ref refuses. Read
	// by the shell, the first would point HEAD at x and go on to serve the repo.
	for _, head := range []string{
		`refs/heads/x' && touch ` + pwned + ` && exec git upload-pack "$2" #`,
		"refs/heads/$(touch " + pwned + ")",
	} {
		if _, err := r.RemoteRefs(t.Context(), fileURL(filepath.Join(dir, "h.git")), git.RemoteRefsOptions{InitBare: true, HEAD: head}); err == nil {
			t.Errorf("RemoteRefs with HEAD %q succeeded, want symbolic-ref to refuse it", head)
		}
	}
	if _, err := os.Stat(pwned); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a hostile value ran a command: %v", err)
	}
	if _, err := r.RemoteRefs(t.Context(), fileURL(target), git.RemoteRefsOptions{InitBare: true, HEAD: "refs/heads/a\x00b"}); err == nil {
		t.Error("RemoteRefs with a NUL in HEAD succeeded")
	}
}

func headOf(t *testing.T, r *git.Runner, gitDir string) string {
	t.Helper()
	out, err := r.Run(t.Context(), git.Cmd{GitDir: gitDir, Args: []string{"symbolic-ref", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
