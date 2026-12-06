package s3_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// restore restores f.repo from d into a new folder.
func (f *fixture) restore(t *testing.T, d *s3.Destination) (string, core.Restored, error) {
	t.Helper()
	to := filepath.Join(t.TempDir(), "restored")
	got, err := core.Restore(t.Context(), core.RestoreOptions{Git: f.r, From: d, Repo: f.repo, To: to})
	return to, got, err
}

// checkReadOnly fails the test if the fake saw any request but a read.
func checkReadOnly(t *testing.T, fake *fakeS3, since int) {
	t.Helper()
	for _, op := range fake.ops()[since:] {
		if !strings.HasPrefix(op, "GetObject ") && !strings.HasPrefix(op, "ListObjectsV2") && !strings.HasPrefix(op, "HeadObject ") {
			t.Errorf("restore sent %s", op)
		}
	}
}

// A round trip: the restored repo passes git fsck, holds the cache's refs and archive refs,
// staging left out, and has the default branch checked out. Restoring only reads the bucket.
func TestRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	// A second fetch adds a second pack, so the restore must bring both.
	f.src.Commit("three")
	f.fetch(t)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	n := len(fake.ops())

	to, got, err := f.restore(t, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.Branch != "refs/heads/main" {
		t.Errorf("checked out %q, want main", got.Branch)
	}
	if have, want := f.refs(t, filepath.Join(to, ".git")), f.wantRefs(t); !maps.Equal(have, want) {
		t.Errorf("restored refs = %v\nwant %v", have, want)
	}
	refs, err := d.Refs(t.Context(), f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := f.wantRefs(t); !maps.Equal(refs, want) {
		t.Errorf("Refs = %v\nwant %v", refs, want)
	}
	checkReadOnly(t, fake, n)
}

// The bucket's LFS objects come back into the restored repo.
func TestRestoreDownloadsLFSObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	oid := sha256Hex("lfs content")
	putLFSObject(t, f.cache, oid, "lfs content")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	to, got, err := f.restore(t, d)
	if err != nil {
		t.Fatal(err)
	}
	if got.LFS != nil {
		t.Fatal(got.LFS)
	}
	b, err := os.ReadFile(filepath.Join(to, ".git", filepath.FromSlash(lfsRel(oid))))
	if err != nil || string(b) != "lfs content" {
		t.Errorf("LFS object = %q, %v", b, err)
	}
}

// A prefix without HEAD holds no complete copy: fs.ErrNotExist, and the folder is removed.
func TestRestoreWithoutACopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	fake.setObject(repoPrefix+"packed-refs", []byte("# pack-refs with: sorted \n"))
	to, _, err := f.restore(t, d)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder is still there: %v", err)
	}
	if _, err := d.Refs(t.Context(), f.repo); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Refs err = %v, want fs.ErrNotExist", err)
	}
}

// A key gbu doesn't write, such as one that would climb out of the repo, fails the restore
// before anything is written outside it.
func TestRestoreRefusesAnUnexpectedKey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	fake.setObject(repoPrefix+"objects/../../../escape", []byte("x"))
	to, _, err := f.restore(t, d)
	if err == nil || !strings.Contains(err.Error(), "unexpected object") {
		t.Fatalf("err = %v, want an unexpected object", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(to), "escape")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the key was written: %v", err)
	}
}

// A bucket missing an object the refs need fails before any ref is written.
func TestRestoreFailsWhenAnObjectIsMissing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	for _, key := range fake.keys(repoPrefix + "objects/") {
		fake.mu.Lock()
		delete(fake.objects, key)
		fake.mu.Unlock()
	}
	if _, _, err := f.restore(t, d); err == nil || !strings.Contains(err.Error(), "nonexistent object") {
		t.Errorf("err = %v, want a ref to a missing object", err)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// A body larger than the listing said is read no further than one byte past it, so a store
// can't fill the disk, and fails the download.
func TestDownloadStopsAtTheListedSize(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	fake.setObject("big", bytes.Repeat([]byte("x"), 1<<20))
	path := filepath.Join(t.TempDir(), "big")
	if err := s3.Download(t.Context(), d, "big", path, 10); err == nil {
		t.Fatal("no error for a body larger than listed")
	}
	if info, err := os.Stat(path); err != nil || info.Size() > 11 {
		t.Errorf("wrote %v, %v; want at most 11 bytes", info, err)
	}
}

// HEAD and packed-refs are read up to a cap, so a huge object fails instead of filling memory.
func TestRestoreCapsTheRefsObjects(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	s3.SetVerifyLimits(d, 1<<20, 64)
	if _, _, err := f.restore(t, d); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Errorf("err = %v, want packed-refs refused as too large", err)
	}
}

// A ref name git wouldn't accept, such as one with a .. component, fails the restore.
func TestRestoreRefusesABadRefName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	main := f.refs(t, f.cache)["refs/heads/main"]
	fake.setObject(repoPrefix+"packed-refs", []byte("# pack-refs with: sorted \n"+main+" refs/heads/a/../b\n"))
	to, _, err := f.restore(t, d)
	if err == nil || !strings.Contains(err.Error(), "refs/heads/a/../b") {
		t.Fatalf("err = %v, want the bad ref refused", err)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the folder is still there: %v", err)
	}
}

// An LFS key whose folders don't match its object ID is refused like any key gbu doesn't write.
func TestRestoreRefusesAMisplacedLFSObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	oid := sha256Hex("x")
	fake.setObject(repoPrefix+"lfs/objects/00/00/"+oid, []byte("x"))
	if _, _, err := f.restore(t, d); err == nil || !strings.Contains(err.Error(), "unexpected object") {
		t.Errorf("err = %v, want an unexpected object", err)
	}
}

// An LFS object whose content doesn't hash to its name is reported as not restored, and not
// left in the restored repo, while the history is restored.
func TestRestoreRefusesADamagedLFSObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	oid := sha256Hex("good")
	fake.setObject(repoPrefix+lfsRel(oid), []byte("evil"))
	to, got, err := f.restore(t, d)
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(got.LFS, core.ErrLFSNotRestored) || !strings.Contains(got.LFS.Error(), oid) {
		t.Errorf("LFS = %v, want the damaged object reported", got.LFS)
	}
	if _, err := os.Lstat(filepath.Join(to, ".git", filepath.FromSlash(lfsRel(oid)))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the damaged object was kept: %v", err)
	}
}
