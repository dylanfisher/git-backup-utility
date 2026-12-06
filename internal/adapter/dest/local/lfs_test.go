package local_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
)

// lfsObject returns where an LFS object named oid lives under a bare repo at gitDir.
func lfsObject(gitDir, oid string) string {
	return filepath.Join(gitDir, "lfs", "objects", oid[0:2], oid[2:4], oid)
}

// putLFSObject writes content as the LFS object oid in the bare repo at gitDir, as git-lfs
// stores one.
func putLFSObject(t *testing.T, gitDir, oid, content string) {
	t.Helper()
	path := lfsObject(gitDir, oid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	oidA = strings.Repeat("a", 64)
	oidB = "b1" + strings.Repeat("b", 62)
)

// The cache's LFS objects are copied into the copy, and later updates add only the new ones:
// an object a copy has is never rewritten, and one the cache no longer has stays.
func TestUpdateCopiesLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	dest := filepath.Join(root, "example.com", "me", "proj.git")
	putLFSObject(t, f.cache, oidA, "object a")

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(lfsObject(dest, oidA)); err != nil || string(got) != "object a" {
		t.Fatalf("copied object = %q, %v; want %q", got, err, "object a")
	}

	// A copy's object stays as it is, and the cache dropping one doesn't remove it here.
	putLFSObject(t, dest, oidA, "kept")
	if err := os.Remove(lfsObject(f.cache, oidA)); err != nil {
		t.Fatal(err)
	}
	putLFSObject(t, f.cache, oidB, "object b")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	for oid, want := range map[string]string{oidA: "kept", oidB: "object b"} {
		if got, err := os.ReadFile(lfsObject(dest, oid)); err != nil || string(got) != want {
			t.Errorf("object %s = %q, %v; want %q", oid[:4], got, err, want)
		}
	}
	if left, err := os.ReadDir(filepath.Join(dest, "lfs", "tmp")); err != nil || len(left) != 0 {
		t.Errorf("temporary folder = %v, %v; want it empty", left, err)
	}
}

// A cache without LFS objects leaves the copy without an lfs folder.
func TestUpdateWithoutLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "example.com", "me", "proj.git", "lfs")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("lfs folder: %v, want it absent", err)
	}
}

// Anything in the cache's LFS store but folders and plain files fails the update, rather than
// being followed or left out without a word.
func TestUpdateRefusesASymlinkInTheLFSStore(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putLFSObject(t, f.cache, oidA, "object a")
	if err := os.Symlink("/etc/hosts", filepath.Join(filepath.Dir(lfsObject(f.cache, oidA)), "link")); err != nil {
		t.Fatal(err)
	}
	d := local.New("disk", t.TempDir(), f.r, f.clk)

	err := d.Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "LFS") {
		t.Errorf("Update() = %v, want an LFS error", err)
	}
}

// A rename moves the copy's LFS objects with it, so the copy at the new place has them.
func TestRenameMovesLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	putLFSObject(t, f.cache, oidA, "object a")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	to := f.repo
	to.Name = "renamed"

	if _, err := d.Rename(t.Context(), f.repo, to); err != nil {
		t.Fatal(err)
	}

	moved := filepath.Join(root, "example.com", "me", "renamed.git")
	if got, err := os.ReadFile(lfsObject(moved, oidA)); err != nil || string(got) != "object a" {
		t.Errorf("object at the new place = %q, %v; want %q", got, err, "object a")
	}
	if _, err := os.Stat(filepath.Join(root, "example.com", "me", "proj.git")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old copy: %v, want it gone", err)
	}
}
