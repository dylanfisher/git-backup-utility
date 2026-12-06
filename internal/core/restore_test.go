package core_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// copyRestorer restores from one bare repo, as a local destination would, then calls after
// when set, and returns err.
type copyRestorer struct {
	git   *git.Runner
	dir   string
	head  string
	err   error
	after func(gitDir string)
}

func (c *copyRestorer) Name() string { return "copy" }

func (c *copyRestorer) Update(context.Context, core.Repo, string) error {
	return errors.New("not used")
}

func (c *copyRestorer) Restore(ctx context.Context, _ core.Repo, gitDir string) (string, error) {
	if err := c.git.Fetch(ctx, gitDir, c.dir, core.RestoreRefspecs, false); err != nil {
		return "", err
	}
	if c.after != nil {
		c.after(gitDir)
	}
	return c.head, c.err
}

func (c *copyRestorer) Refs(ctx context.Context, _ core.Repo) (map[string]string, error) {
	refs, err := c.git.ListRefs(ctx, c.dir, "refs/")
	return core.WithoutStaging(refs), err
}

// restoreFixture is a bare copy with a file on trunk, a branch feature, a tag, an archive ref
// and a staging ref, which a restore must leave out.
type restoreFixture struct {
	git  *git.Runner
	copy *copyRestorer
	old  string
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	t.Helper()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Git("symbolic-ref", "HEAD", "refs/heads/trunk")
	old := src.Commit("one")
	src.Git("branch", "feature")
	if err := os.WriteFile(filepath.Join(src.Dir, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src.Git("add", "README")
	src.Git("commit", "--quiet", "--message=two")
	src.Git("tag", "--annotate", "--message=v1", "v1")
	dir := filepath.Join(t.TempDir(), "copy.git")
	if err := r.Init(t.Context(), dir, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Fetch(t.Context(), dir, src.Dir, []string{"refs/heads/*:refs/heads/*", "refs/tags/*:refs/tags/*"}, false); err != nil {
		t.Fatal(err)
	}
	err := r.UpdateRefs(t.Context(), dir, []git.RefUpdate{
		{Ref: stamp0 + "refs/heads/gone", New: old},
		{Ref: core.RefsIncoming + "heads/trunk", New: old},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &restoreFixture{git: r, copy: &copyRestorer{git: r, dir: dir, head: "refs/heads/trunk"}, old: old}
}

func (f *restoreFixture) restore(t *testing.T, to, branch string) (core.Restored, error) {
	t.Helper()
	return core.Restore(t.Context(), core.RestoreOptions{
		Git: f.git, From: f.copy, Repo: core.Repo{Host: "h", Owner: "o", Name: "n"}, To: to, Branch: branch,
	})
}

func (f *restoreFixture) out(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := f.git.Run(t.Context(), git.Cmd{Dir: dir, Args: args})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// A restore holds the copy's refs, archive refs included and staging left out, and has the
// copy's HEAD checked out with a clean work tree.
func TestRestoreChecksOutTheCopysHEAD(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	to := filepath.Join(t.TempDir(), "restored")
	got, err := f.restore(t, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "refs/heads/trunk" || got.LFS != nil {
		t.Errorf("restored = %+v, want trunk checked out", got)
	}
	want, err := f.copy.Refs(t.Context(), core.Repo{})
	if err != nil {
		t.Fatal(err)
	}
	have, err := f.git.ListRefs(t.Context(), filepath.Join(to, ".git"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(have, want) {
		t.Errorf("refs = %v\nwant %v", have, want)
	}
	if head := f.out(t, to, "symbolic-ref", "HEAD"); head != "refs/heads/trunk" {
		t.Errorf("HEAD = %s", head)
	}
	if b, err := os.ReadFile(filepath.Join(to, "README")); err != nil || string(b) != "hello\n" {
		t.Errorf("README = %q, %v", b, err)
	}
	if st := f.out(t, to, "status", "--porcelain"); st != "" {
		t.Errorf("work tree not clean: %q", st)
	}
}

// The branch the caller names wins over the copy's HEAD, and an empty folder is used as it is.
func TestRestoreChecksOutTheNamedBranch(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	to := t.TempDir()
	got, err := f.restore(t, to, "refs/heads/feature")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "refs/heads/feature" {
		t.Errorf("branch = %q", got.Branch)
	}
	if head := f.out(t, to, "rev-parse", "HEAD"); head != f.old {
		t.Errorf("HEAD = %s, want feature at %s", head, f.old)
	}
	if _, err := os.Stat(filepath.Join(to, "README")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("README from trunk is in feature's work tree: %v", err)
	}
}

// With neither branch in the copy, nothing is checked out and the branches are named.
func TestRestoreWithoutTheBranchChecksOutNothing(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	f.copy.head = "refs/heads/missing"
	to := filepath.Join(t.TempDir(), "r")
	got, err := f.restore(t, to, "refs/heads/also-missing")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "" || !slices.Equal(got.Branches, []string{"refs/heads/feature", "refs/heads/trunk"}) {
		t.Errorf("restored = %+v", got)
	}
	if names := dirNames(t, to); !slices.Equal(names, []string{".git"}) {
		t.Errorf("folder holds %v, want only .git", names)
	}
}

// A folder that holds anything is refused and left as it was.
func TestRestoreRefusesAFolderThatIsNotEmpty(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	to := t.TempDir()
	if err := os.WriteFile(filepath.Join(to, ".keep"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := f.restore(t, to, "")
	if err == nil || !strings.Contains(err.Error(), "is not empty") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if names := dirNames(t, to); !slices.Equal(names, []string{".keep"}) {
		t.Errorf("folder holds %v", names)
	}
}

// A failed restore removes the folder it made, or empties the empty folder it was given.
func TestRestoreFailureRemovesWhatItWrote(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	f.copy.err = fmt.Errorf("copy gone: %w", fs.ErrNotExist)
	made := filepath.Join(t.TempDir(), "new")
	if _, err := f.restore(t, made, ""); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Lstat(made); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there: %v", made, err)
	}
	given := t.TempDir()
	if _, err := f.restore(t, given, ""); err == nil {
		t.Fatal("no error")
	}
	if names := dirNames(t, given); len(names) != 0 {
		t.Errorf("given folder holds %v", names)
	}
}

// When only the LFS objects failed, the repo is still restored and checked out, and the error
// is reported apart.
func TestRestoreGoesOnWhenOnlyLFSFailed(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	f.copy.err = fmt.Errorf("%w: git-lfs isn't installed", core.ErrLFSNotRestored)
	to := filepath.Join(t.TempDir(), "r")
	got, err := f.restore(t, to, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "refs/heads/trunk" || !errors.Is(got.LFS, core.ErrLFSNotRestored) {
		t.Errorf("restored = %+v", got)
	}
}

// A copy missing an object fails git fsck, and the repo stays for a person to look at.
func TestRestoreFailsARepoThatFailsFsck(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	f.copy.err = nil
	to := filepath.Join(t.TempDir(), "r")
	broken := &brokenRestorer{copyRestorer: f.copy}
	_, err := core.Restore(t.Context(), core.RestoreOptions{Git: f.git, From: broken, Repo: core.Repo{Host: "h", Owner: "o", Name: "n"}, To: to})
	if err == nil || !strings.Contains(err.Error(), "fails git fsck") {
		t.Fatalf("err = %v, want a failed fsck", err)
	}
	if _, err := os.Stat(filepath.Join(to, ".git")); err != nil {
		t.Errorf("the repo was removed: %v", err)
	}
}

// brokenRestorer restores, then points a ref at an object the repo lacks.
type brokenRestorer struct{ *copyRestorer }

func (b *brokenRestorer) Restore(ctx context.Context, repo core.Repo, gitDir string) (string, error) {
	head, err := b.copyRestorer.Restore(ctx, repo, gitDir)
	if err != nil {
		return "", err
	}
	ref := filepath.Join(gitDir, "refs", "heads", "dangling")
	return head, os.WriteFile(ref, []byte(strings.Repeat("ab", 20)+"\n"), 0o644)
}

func TestArchivedBefore(t *testing.T) {
	t.Parallel()
	refs := map[string]string{
		"refs/heads/main": "1",
		core.RefsArchive + "20261201T000000Z/refs/heads/a":     "2",
		core.RefsArchive + "20261201T000000Z-001/refs/tags/v1": "3",
		core.RefsArchive + "20261205T090000Z/refs/heads/b":     "4",
	}
	got, err := core.ArchivedBefore(refs, time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := []core.ArchivedRef{
		{Ref: "refs/heads/a", Archive: core.RefsArchive + "20261201T000000Z/refs/heads/a", Object: "2"},
		{Ref: "refs/tags/v1", Archive: core.RefsArchive + "20261201T000000Z-001/refs/tags/v1", Object: "3"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	refs[core.RefsArchive+"yesterday/refs/heads/c"] = "5"
	if _, err := core.ArchivedBefore(refs, time.Now()); err == nil {
		t.Error("no error for an archive ref without a timestamp")
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

// A failure in a folder that existed removes only the .git restore made, never what someone
// else put there meanwhile.
func TestRestoreFailureKeepsWhatOthersPut(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	to := t.TempDir()
	f.copy.after = func(string) {
		if err := os.WriteFile(filepath.Join(to, "theirs"), nil, 0o644); err != nil {
			t.Error(err)
		}
	}
	f.copy.err = errors.New("copy failed")
	if _, err := f.restore(t, to, ""); err == nil {
		t.Fatal("no error")
	}
	if names := dirNames(t, to); !slices.Equal(names, []string{"theirs"}) {
		t.Errorf("folder holds %v, want only theirs", names)
	}
}

// The folder above --to must exist; restore creates no tree of folders.
func TestRestoreNeedsTheParentFolder(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	parent := filepath.Join(t.TempDir(), "missing")
	if _, err := f.restore(t, filepath.Join(parent, "r"), ""); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Lstat(parent); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("restore created %s: %v", parent, err)
	}
}

// A cancel after the copy, during the check, removes the repo rather than calling it damaged.
func TestRestoreCanceledDuringTheCheckRemovesTheRepo(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.copy.after = func(string) { cancel() }
	to := filepath.Join(t.TempDir(), "r")
	_, err := core.Restore(ctx, core.RestoreOptions{Git: f.git, From: f.copy, Repo: core.Repo{Host: "h", Owner: "o", Name: "n"}, To: to})
	if err == nil || strings.Contains(err.Error(), "fails git fsck") {
		t.Fatalf("err = %v, want a cancel", err)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is still there: %v", to, err)
	}
}

// A checkout that fails says the work tree is partial and keeps the LFS error.
func TestRestoreReportsAPartialCheckout(t *testing.T) {
	t.Parallel()
	f := newRestoreFixture(t)
	to := filepath.Join(t.TempDir(), "r")
	f.copy.after = func(string) {
		// No new files can go in the work tree; .git keeps its own mode.
		if err := os.Chmod(to, 0o555); err != nil {
			t.Error(err)
		}
	}
	// t.TempDir's own cleanup can't remove a folder it can't write in.
	t.Cleanup(func() {
		if err := os.Chmod(to, 0o755); err != nil {
			t.Error(err)
		}
	})
	f.copy.err = fmt.Errorf("%w: test", core.ErrLFSNotRestored)
	got, err := f.restore(t, to, "")
	if err == nil || !strings.Contains(err.Error(), "work tree is partial") {
		t.Fatalf("err = %v, want a partial work tree", err)
	}
	if !errors.Is(got.LFS, core.ErrLFSNotRestored) || got.Branch != "refs/heads/trunk" {
		t.Errorf("restored = %+v", got)
	}
}
