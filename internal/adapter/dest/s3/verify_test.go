package s3_test

import (
	"strings"
	"testing"
)

// updatedTwice returns a fixture whose cache holds two packs, the second with one new commit
// on main, uploaded to fake, and the keys of the two packs, oldest first.
func updatedTwice(t *testing.T, fake *fakeS3) (*fixture, []string) {
	t.Helper()
	f := newFixture(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	first := packKeys(fake)
	f.src.Commit("three")
	f.fetch(t)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	all := packKeys(fake)
	if len(first) != 1 || len(all) != 2 {
		t.Fatalf("packs = %v then %v, want one then two", first, all)
	}
	if all[0] != first[0] {
		all[0], all[1] = all[1], all[0]
	}
	return f, all
}

// packKeys returns the keys of the packs in the bucket.
func packKeys(fake *fakeS3) []string {
	var out []string
	for _, k := range fake.keys(repoPrefix) {
		if strings.HasSuffix(k, ".pack") {
			out = append(out, k)
		}
	}
	return out
}

// Verify passes a fresh copy and makes only reads.
func TestVerifyPassesAFreshCopyAndWritesNothing(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, _ := updatedTwice(t, fake)
	before := len(fake.ops())
	if err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	for _, op := range fake.ops()[before:] {
		if !strings.HasPrefix(op, "ListObjectsV2") && !strings.HasPrefix(op, "GetObject") {
			t.Errorf("Verify made %s", op)
		}
	}
}

func TestVerifyReportsAMissingPack(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	fake.deleteObject(packs[1])
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	rel := strings.TrimPrefix(packs[1], repoPrefix)
	if err == nil || !strings.Contains(err.Error(), rel+" is missing") || !strings.Contains(err.Error(), "s3 destination bucket") {
		t.Fatalf("Verify = %v, want it to name the missing %s and the destination", err, rel)
	}
}

// A pack cut short no longer ends in the checksum its index names.
func TestVerifyReportsATruncatedPack(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	b, _ := fake.object(packs[0])
	fake.setObject(packs[0], b[:len(b)-1])
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(packs[0], repoPrefix)+" doesn't end in the checksum") {
		t.Fatalf("Verify = %v, want the truncated pack reported", err)
	}
}

func TestVerifyReportsADamagedIndex(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	idx := strings.TrimSuffix(packs[0], ".pack") + ".idx"
	b, _ := fake.object(idx)
	b = append([]byte(nil), b...)
	b[len(b)/2] ^= 0xff
	fake.setObject(idx, b)
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), strings.TrimPrefix(idx, repoPrefix)) {
		t.Fatalf("Verify = %v, want the damaged index reported", err)
	}
}

// With the old pack and its index gone, the objects behind main's tip are missing, though the
// tip itself is in the new pack: Verify follows the refs through the cache's history.
func TestVerifyReportsObjectsBehindATip(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	fake.deleteObject(packs[0])
	fake.deleteObject(strings.TrimSuffix(packs[0], ".pack") + ".idx")
	main := f.refs(t, f.cache)["refs/heads/main"]
	fake.setObject(repoPrefix+"packed-refs", []byte("# pack-refs with: sorted \n"+main+" refs/heads/main\n"))

	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	// Commits one and two, and the empty tree they share.
	if err == nil || !strings.Contains(err.Error(), "3 objects the refs need are missing") {
		t.Fatalf("Verify = %v, want the 3 objects behind main reported", err)
	}
	if !strings.Contains(err.Error(), "refs/tags/v1 is missing") {
		t.Errorf("Verify = %v, want the refs packed-refs lacks reported too", err)
	}
}

func TestVerifyReportsAMissingCopy(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f := newFixture(t)
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "no copy") {
		t.Fatalf("Verify = %v, want no copy", err)
	}
}
