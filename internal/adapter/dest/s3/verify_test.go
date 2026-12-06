package s3_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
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

// An empty pack makes S3 refuse the ranged read with 416. That is a problem naming the pack,
// and the rest of the repo is still checked.
func TestVerifyReportsAnEmptyPack(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	fake.setObject(packs[0], nil)
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "can't read "+strings.TrimPrefix(packs[0], repoPrefix)) ||
		!strings.Contains(err.Error(), "objects the refs need are missing") {
		t.Fatalf("Verify = %v, want the empty pack named and the objects it held missing", err)
	}
}

// An index the store won't serve is a problem naming it, and the rest of the repo is still
// checked.
func TestVerifyReportsAnUnreadableIndex(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, packs := updatedTwice(t, fake)
	idx := strings.TrimSuffix(packs[0], ".pack") + ".idx"
	fake.setFail(func(op, key string) bool { return op == "GetObject" && key == idx })
	err := newDest(t, f, fake).Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "can't read "+strings.TrimPrefix(idx, repoPrefix)) ||
		!strings.Contains(err.Error(), "objects the refs need are missing") {
		t.Fatalf("Verify = %v, want the index named and the objects it held missing", err)
	}
}

// An index or packed-refs larger than the limit isn't downloaded, and is a problem.
func TestVerifyRefusesOversizedObjects(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f, _ := updatedTwice(t, fake)
	d := newDest(t, f, fake)
	s3.SetVerifyLimits(d, 10, 1<<20)
	before := len(fake.ops())
	err := d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), ".idx is") || !strings.Contains(err.Error(), "over the 10-byte limit") {
		t.Fatalf("Verify = %v, want the indexes refused", err)
	}
	for _, op := range fake.ops()[before:] {
		if strings.HasPrefix(op, "GetObject") && strings.HasSuffix(op, ".idx") {
			t.Errorf("Verify downloaded an index over the limit: %s", op)
		}
	}
	s3.SetVerifyLimits(d, 1<<20, 10)
	err = d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "packed-refs is") || !strings.Contains(err.Error(), "over the 10-byte limit") {
		t.Fatalf("Verify = %v, want packed-refs refused", err)
	}
}

// A repo with no refs and no objects has nothing to miss.
func TestVerifyPassesAnEmptyRepo(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	r := gittest.Runner(t)
	f := &fixture{r: r, cache: filepath.Join(t.TempDir(), "cache.git"), repo: newFixture(t).repo}
	if err := r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files"}); err != nil {
		t.Fatal(err)
	}
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
}

// Loose objects count as present, and a missing one is reported.
func TestVerifyChecksLooseObjects(t *testing.T) {
	t.Parallel()
	fake := newFakeS3(t)
	f := newFixture(t)
	// A cache that keeps a small fetch as loose objects, unlike gbu's.
	if err := os.RemoveAll(f.cache); err != nil {
		t.Fatal(err)
	}
	if err := f.r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files"}); err != nil {
		t.Fatal(err)
	}
	f.fetch(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if len(packKeys(fake)) != 0 {
		t.Fatalf("the bucket has packs %v; want loose objects only", packKeys(fake))
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	main := f.refs(t, f.cache)["refs/heads/main"]
	fake.deleteObject(repoPrefix + "objects/" + main[:2] + "/" + main[2:])
	err := d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "1 object the refs need is missing") || !strings.Contains(err.Error(), main) {
		t.Fatalf("Verify = %v, want main's commit missing", err)
	}
}

// parseIndex reads a SHA-256 repo's index as well as a SHA-1 one's.
func TestParseIndexSHA256(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Git("init", "--quiet", "--object-format=sha256", "sha")
	dir := filepath.Join(src.Dir, "sha")
	run := func(args ...string) {
		t.Helper()
		if _, err := r.Run(t.Context(), git.Cmd{Dir: dir, Args: args, Env: []string{
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}}); err != nil {
			t.Fatal(err)
		}
	}
	run("commit", "--quiet", "--allow-empty", "--message=one")
	run("repack", "-a", "-d", "-q")
	idxs, err := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "*.idx"))
	if err != nil || len(idxs) != 1 {
		t.Fatalf("indexes = %v, %v; want one", idxs, err)
	}
	b, err := os.ReadFile(idxs[0])
	if err != nil {
		t.Fatal(err)
	}
	pack, err := os.ReadFile(strings.TrimSuffix(idxs[0], ".idx") + ".pack")
	if err != nil {
		t.Fatal(err)
	}
	n, sum, err := s3.ParseIndex(b)
	// The commit and the empty tree.
	if err != nil || n != 2 || !bytes.Equal(sum, pack[len(pack)-32:]) {
		t.Errorf("ParseIndex = %d, %x, %v; want 2 objects and the pack's last 32 bytes", n, sum, err)
	}
}
