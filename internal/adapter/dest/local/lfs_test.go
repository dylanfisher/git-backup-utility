package local_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// An object the copy has counts as present only when it is a plain file of the cache's size;
// anything else, such as a truncated file or a folder in its place, fails the update.
func TestUpdateRefusesAMismatchedLFSObject(t *testing.T) {
	t.Parallel()
	for name, plant := range map[string]func(t *testing.T, dest string){
		"other size": func(t *testing.T, dest string) { putLFSObject(t, dest, oidA, "object") },
		"a folder": func(t *testing.T, dest string) {
			if err := os.MkdirAll(lfsObject(dest, oidA), 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			root := t.TempDir()
			d := local.New("disk", root, f.r, f.clk)
			putLFSObject(t, f.cache, oidA, "object a")
			plant(t, filepath.Join(root, "example.com", "me", "proj.git"))

			err := d.Update(t.Context(), f.repo, f.cache)

			if err == nil || !strings.Contains(err.Error(), "LFS") || !strings.Contains(err.Error(), oidA) {
				t.Errorf("Update() = %v, want an LFS error naming the object", err)
			}
		})
	}
}

// Temporary files an interrupted copy left in lfs/tmp are removed; others there are not.
func TestUpdateRemovesLeftoverLFSTempFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	putLFSObject(t, f.cache, oidA, "object a")
	tmp := filepath.Join(root, "example.com", "me", "proj.git", "lfs", "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"gbu-123", "git-lfs-own"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	var left []string
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if !slices.Equal(left, []string{"git-lfs-own"}) {
		t.Errorf("lfs/tmp holds %q, want only git-lfs-own", left)
	}
}

// A canceled copy stops, leaves nothing under the object's name and removes its temporary
// file.
func TestCopyFileHonorsCancel(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	if err := os.WriteFile(src, []byte(strings.Repeat("x", 1<<20)), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	tmp := filepath.Join(dir, "tmp")

	err := local.CopyFile(ctx, src, filepath.Join(dir, "dst"), tmp)

	if !errors.Is(err, context.Canceled) {
		t.Errorf("CopyFile() = %v, want context.Canceled", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dst")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dst: %v, want it absent", err)
	}
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("tmp = %v, %v; want it empty", left, err)
	}
}
