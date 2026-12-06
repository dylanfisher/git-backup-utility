package s3_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
)

// putsSince returns the keys, relative to repoPrefix, of the objects put since op n.
func putsSince(fake *fakeS3, n int) []string {
	var puts []string
	for _, op := range fake.ops()[n:] {
		if key, ok := strings.CutPrefix(op, "PutObject "+repoPrefix); ok {
			puts = append(puts, key)
		}
	}
	return puts
}

// checkPackThenIndex fails t unless puts holds every pack of the cache followed later by its
// index.
func checkPackThenIndex(t *testing.T, puts, packs []string) {
	t.Helper()
	for _, pack := range packs {
		at := -1
		for i, k := range puts {
			if k == pack {
				at = i
			}
		}
		idx := strings.TrimSuffix(pack, ".pack") + ".idx"
		found := false
		for _, k := range puts[at+1:] {
			found = found || k == idx
		}
		if at < 0 || !found {
			t.Errorf("puts = %v, want %s and then its index", puts, pack)
		}
	}
}

// cachePacks returns the cache's packs, relative to the repo.
func cachePacks(t *testing.T, f *fixture) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(f.cache, "objects", "pack", "pack-*.pack"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no packs in the cache: %v", err)
	}
	for i, file := range files {
		files[i] = "objects/pack/" + filepath.Base(file)
	}
	return files
}

// A pack in the bucket whose size differs from the cache's is uploaded again, and its index
// after it, so the bucket never holds a new pack with an old index.
func TestUpdateReplacesAPackThatDiffers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	packs := cachePacks(t, f)
	b, _ := fake.object(repoPrefix + packs[0])
	fake.setObject(repoPrefix+packs[0], b[:len(b)-1])
	n := len(fake.ops())
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	checkPackThenIndex(t, putsSince(fake, n), packs[:1])
	f.download(t, fake, repoPrefix)
}

// A pack whose name isn't its own checksum, as an old git may name one, can't be told from a
// different pack of the same size, so each update uploads it and its index again.
func TestUpdateReuploadsPacksNotNamedByContent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	old := filepath.Join(f.cache, filepath.FromSlash(strings.TrimSuffix(cachePacks(t, f)[0], ".pack")))
	renamed := filepath.Join(f.cache, "objects", "pack", "pack-"+strings.Repeat("ab", 20))
	for _, ext := range []string{".pack", ".idx"} {
		if err := os.Rename(old+ext, renamed+ext); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(old + ".rev"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	n := len(fake.ops())
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	checkPackThenIndex(t, putsSince(fake, n), []string{"objects/pack/pack-" + strings.Repeat("ab", 20) + ".pack"})
	if got, want := f.refs(t, f.download(t, fake, repoPrefix)), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
}

// An index whose pack is missing fails the update: the cache is damaged or in the middle of
// a write, and a backup without the pack would be missing objects.
func TestUpdateFailsOnAnIndexWithoutItsPack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pack := filepath.Join(f.cache, filepath.FromSlash(cachePacks(t, f)[0]))
	if err := os.Remove(pack); err != nil {
		t.Fatal(err)
	}
	fake := newFakeS3(t)
	err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), filepath.Base(pack)) {
		t.Errorf("update = %v, want an error naming %s", err, filepath.Base(pack))
	}
	if _, ok := fake.object(repoPrefix + "packed-refs"); ok {
		t.Error("packed-refs written for a cache missing a pack")
	}
}

// A packed-refs object in the bucket that gbu can't read exactly fails the update, and
// nothing is written.
func TestUpdateRefusesAMalformedPackedRefs(t *testing.T) {
	t.Parallel()
	const oid = "1111111111111111111111111111111111111111"
	for _, tt := range []struct{ name, body string }{
		{"short oid", "1234 refs/heads/main\n"},
		{"uppercase oid", strings.ToUpper(oid[:39]) + "A refs/heads/main\n"},
		{"no ref", oid + "\n"},
		{"not under refs", oid + " heads/main\n"},
		{"duplicate ref", oid + " refs/heads/main\n" + oid + " refs/heads/main\n"},
		{"bad peeled line", oid + " refs/tags/v1\n^xyz\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			fake := newFakeS3(t)
			fake.setObject(repoPrefix+"packed-refs", []byte("# pack-refs with: sorted \n"+tt.body))
			err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache)
			if err == nil || !strings.Contains(err.Error(), "packed-refs") {
				t.Errorf("update = %v, want packed-refs refused", err)
			}
			checkNoWrites(t, fake)
		})
	}
}

// A part is at least 64 MiB, and large enough that a file needs no more than the 10,000 parts
// S3 allows, rounded up to a whole MiB.
func TestPartSize(t *testing.T) {
	t.Parallel()
	d := s3.New(s3.Options{})
	for _, tt := range []struct{ size, want int64 }{
		{1, 64 << 20},
		{625 << 30, 64 << 20},
		{625<<30 + 1, 65 << 20},
		{1 << 40, 105 << 20},
		{5 << 40, 525 << 20},
	} {
		got := s3.PartSize(d, tt.size)
		if got != tt.want || (tt.size+got-1)/got > 10000 {
			t.Errorf("part size for %d bytes = %d, want %d", tt.size, got, tt.want)
		}
	}
}
