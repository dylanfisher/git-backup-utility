package local_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// restore restores f.repo from d into a new folder and returns it.
func (f *fixture) restore(t *testing.T, d *local.Destination) (string, core.Restored) {
	t.Helper()
	to := filepath.Join(t.TempDir(), "restored")
	got, err := core.Restore(t.Context(), core.RestoreOptions{Git: f.r, From: d, Repo: f.repo, To: to})
	if err != nil {
		t.Fatal(err)
	}
	return to, got
}

// A round trip: the restored repo passes git fsck, holds the cache's refs and archive refs,
// staging left out, and has the default branch checked out. Restoring reads the copy only.
func TestRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "example.com", "me", "proj.git")
	// A staging ref left by an update that stopped partway must not come back.
	if err := f.r.UpdateRefs(t.Context(), dest, []git.RefUpdate{{Ref: core.RefsIncoming + "heads/x", New: f.refs(t, dest, "refs/heads/trunk")["refs/heads/trunk"]}}); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, dest, "")

	to, got := f.restore(t, d)
	if got.Branch != "refs/heads/trunk" {
		t.Errorf("checked out %q, want trunk", got.Branch)
	}
	if have, want := f.refs(t, filepath.Join(to, ".git"), ""), f.wantRefs(t); !maps.Equal(have, want) {
		t.Errorf("restored refs = %v\nwant %v", have, want)
	}
	if head := f.head(t, filepath.Join(to, ".git")); head != "refs/heads/trunk" {
		t.Errorf("HEAD = %s", head)
	}
	if after := f.refs(t, dest, ""); !maps.Equal(after, before) {
		t.Errorf("the copy's refs changed: %v\nwas %v", after, before)
	}
	refs, err := d.Refs(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := f.wantRefs(t); !maps.Equal(refs, want) {
		t.Errorf("Refs = %v\nwant %v", refs, want)
	}
}

// The copy's LFS objects come back into the restored repo.
func TestRestoreCopiesLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	putLFSObject(t, f.cache, oidA, "object a")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	to, got := f.restore(t, d)
	if got.LFS != nil {
		t.Fatal(got.LFS)
	}
	if b, err := os.ReadFile(lfsObject(filepath.Join(to, ".git"), oidA)); err != nil || string(b) != "object a" {
		t.Errorf("object = %q, %v", b, err)
	}
}

// A repo with no copy is fs.ErrNotExist, from Restore and from Refs.
func TestRestoreWithoutACopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := local.New("disk", t.TempDir(), f.r, f.clk)
	gitDir := filepath.Join(t.TempDir(), "r.git")
	if _, err := d.Restore(t.Context(), f.repo, gitDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Restore err = %v, want fs.ErrNotExist", err)
	}
	if _, err := d.Refs(t.Context(), f.repo); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Refs err = %v, want fs.ErrNotExist", err)
	}
}
