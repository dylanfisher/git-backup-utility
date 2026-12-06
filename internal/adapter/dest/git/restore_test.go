package git_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// pushedTarget pushes f's cache to a new target and returns the destination and the target.
func (f *fixture) pushedTarget(t *testing.T) (*gitdest.Destination, string) {
	t.Helper()
	d, target := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	return d, target
}

// restore restores f.repo from d into a new folder and returns it.
func (f *fixture) restore(t *testing.T, d *gitdest.Destination) (string, core.Restored) {
	t.Helper()
	to := filepath.Join(t.TempDir(), "restored")
	got, err := core.Restore(t.Context(), core.RestoreOptions{Git: f.r, From: d, Repo: f.repo, To: to})
	if err != nil {
		t.Fatal(err)
	}
	return to, got
}

// A round trip: the restored repo passes git fsck, holds the cache's refs and archive refs,
// staging left out, and has the target's HEAD, the default branch, checked out. Restoring
// changes nothing at the target.
func TestRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushedTarget(t)
	before := f.refs(t, target, "")

	to, got := f.restore(t, d)
	if got.Branch != "refs/heads/trunk" {
		t.Errorf("checked out %q, want trunk", got.Branch)
	}
	if have, want := f.refs(t, filepath.Join(to, ".git"), ""), f.wantRefs(t); !maps.Equal(have, want) {
		t.Errorf("restored refs = %v\nwant %v", have, want)
	}
	if after := f.refs(t, target, ""); !maps.Equal(after, before) {
		t.Errorf("the target's refs changed: %v\nwas %v", after, before)
	}
	refs, err := d.Refs(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := f.wantRefs(t); !maps.Equal(refs, want) {
		t.Errorf("Refs = %v\nwant %v", refs, want)
	}
}

// A missing target is fs.ErrNotExist, and restoring never creates it, even with init.
func TestRestoreWithoutATarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	if _, err := d.Restore(t.Context(), f.repo, filepath.Join(t.TempDir(), "r.git")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Stat(target); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("restore created the target: %v", err)
	}
}

// commitLFSAttributes commits a .gitattributes that sends every file through LFS, and brings it
// into the cache.
func (f *fixture) commitLFSAttributes(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.src.Dir, ".gitattributes"), []byte("*.bin filter=lfs diff=lfs merge=lfs -text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.src.Git("add", ".gitattributes")
	f.src.Git("commit", "--quiet", "--message=lfs")
	f.sync(t)
}

// A repo that uses LFS has its objects fetched from the target's LFS server.
func TestRestoreFetchesLFSObjects(t *testing.T) {
	f := newFixture(t)
	f.commitLFSAttributes(t)
	d, target := f.pushedTarget(t)
	fake := gittest.NewFakeLFS(t)

	to, got := f.restore(t, d)
	if got.LFS != nil {
		t.Fatal(got.LFS)
	}
	if want := []string{"fetch --all -- file://" + target}; !slices.Equal(fake.Calls(), want) {
		t.Errorf("git-lfs calls = %q, want %q", fake.Calls(), want)
	}
	obj := filepath.Join(git.LFSObjects(filepath.Join(to, ".git")), "ab", "cd", gittest.FakeOID)
	if _, err := os.Stat(obj); err != nil {
		t.Error(err)
	}
}

// Without git-lfs, the history is restored and the missing LFS objects are reported.
func TestRestoreWithoutGitLFS(t *testing.T) {
	f := newFixture(t)
	f.commitLFSAttributes(t)
	d, _ := f.pushedTarget(t)
	gittest.HideLFS(t)

	_, got := f.restore(t, d)
	if got.Branch != "refs/heads/trunk" || !errors.Is(got.LFS, core.ErrLFSNotRestored) {
		t.Errorf("restored = %+v, want trunk checked out and the LFS objects reported", got)
	}
}
