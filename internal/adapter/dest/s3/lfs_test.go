package s3_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	oidA = strings.Repeat("a", 64)
	oidB = "b1" + strings.Repeat("b", 62)
)

// lfsRel returns an LFS object's path relative to a repo, as git-lfs stores it, which is also
// its key relative to the repo's prefix.
func lfsRel(oid string) string { return "lfs/objects/" + oid[0:2] + "/" + oid[2:4] + "/" + oid }

// putLFSObject writes content as the LFS object oid in the bare repo at gitDir.
func putLFSObject(t *testing.T, gitDir, oid, content string) {
	t.Helper()
	path := filepath.Join(gitDir, filepath.FromSlash(lfsRel(oid)))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The cache's LFS objects go up after the refs, under the repo's prefix. Later updates add
// only the new ones; one the cache no longer has stays in the bucket.
func TestUpdateUploadsLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putLFSObject(t, f.cache, oidA, "object a")
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if got, _ := fake.object(repoPrefix + lfsRel(oidA)); string(got) != "object a" {
		t.Fatalf("uploaded object = %q, want %q", got, "object a")
	}
	puts := putsSince(fake, 0)
	if head, obj := slices.Index(puts, "HEAD"), slices.Index(puts, lfsRel(oidA)); head < 0 || obj < head {
		t.Errorf("puts = %v, want the LFS object after HEAD", puts)
	}

	if err := os.Remove(filepath.Join(f.cache, filepath.FromSlash(lfsRel(oidA)))); err != nil {
		t.Fatal(err)
	}
	putLFSObject(t, f.cache, oidB, "object b")
	n := len(fake.ops())
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if puts := putsSince(fake, n); !slices.Equal(puts, []string{lfsRel(oidB)}) {
		t.Errorf("second update put %v, want only the new object", puts)
	}
	if _, ok := fake.object(repoPrefix + lfsRel(oidA)); !ok {
		t.Error("an object the cache dropped was removed from the bucket")
	}
}

// An object in the bucket of another size than the cache's fails the update with its key,
// and gbu doesn't rewrite it; the refs, written first, are current.
func TestUpdateRefusesADamagedLFSObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putLFSObject(t, f.cache, oidA, "object a")
	fake := newFakeS3(t)
	fake.setObject(repoPrefix+lfsRel(oidA), []byte("short"))
	err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), lfsRel(oidA)) {
		t.Fatalf("update = %v, want an error naming the object", err)
	}
	if got, _ := fake.object(repoPrefix + lfsRel(oidA)); string(got) != "short" {
		t.Errorf("the object was rewritten to %q", got)
	}
	if _, ok := fake.object(repoPrefix + "HEAD"); !ok {
		t.Error("the refs weren't written before the LFS objects")
	}
}

// Anything in the cache's LFS store but folders and plain files fails the update.
func TestUpdateRefusesASymlinkInTheLFSStore(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putLFSObject(t, f.cache, oidA, "object a")
	link := filepath.Join(f.cache, filepath.FromSlash(lfsRel(oidB)))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.cache, filepath.FromSlash(lfsRel(oidA))), link); err != nil {
		t.Fatal(err)
	}
	fake := newFakeS3(t)
	err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "neither a folder nor a file") {
		t.Errorf("update = %v, want the symlink refused", err)
	}
	if _, ok := fake.object(repoPrefix + lfsRel(oidB)); ok {
		t.Error("the symlink's target was uploaded")
	}
}
