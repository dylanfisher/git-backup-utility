package s3_test

import (
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// An update stores the cache's packs, one packed-refs object and HEAD, and the downloaded
// prefix is a repo with the cache's refs, staging refs left out.
func TestUpdateRoundTrip(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	if err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	for _, rel := range relKeys(fake.keys(""), repoPrefix) {
		if rel != "HEAD" && rel != "packed-refs" && !isPackFile(rel) {
			t.Errorf("unexpected object %s", rel)
		}
	}
	dir := f.download(t, fake, repoPrefix)
	if got, want := f.refs(t, dir), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
	if head, _ := fake.object(repoPrefix + "HEAD"); string(head) != "ref: refs/heads/main\n" {
		t.Errorf("HEAD = %q", head)
	}
}

// Packs go up first, each index after its pack, then packed-refs, then HEAD.
func TestUpdateWritesRefsLast(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	if err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	var puts []string
	for _, op := range fake.ops() {
		if key, ok := strings.CutPrefix(op, "PutObject "+repoPrefix); ok {
			puts = append(puts, key)
		}
	}
	n := len(puts)
	if n < 4 || puts[n-2] != "packed-refs" || puts[n-1] != "HEAD" {
		t.Fatalf("puts = %v, want packs, then packed-refs, then HEAD", puts)
	}
	for i, key := range puts[:n-2] {
		if idx, ok := strings.CutSuffix(key, ".idx"); ok && !slices.Contains(puts[:i], idx+".pack") {
			t.Errorf("%s went up before its pack: %v", key, puts)
		}
	}
}

// A second update uploads only the new pack and the refs, and an update with nothing new
// writes nothing.
func TestUpdateUploadsOnlyWhatIsNew(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := len(fake.ops())
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	for _, op := range fake.ops()[before:] {
		if !strings.HasPrefix(op, "ListObjectsV2") && !strings.HasPrefix(op, "GetObject") {
			t.Errorf("an update with nothing new made %s", op)
		}
	}

	f.src.Commit("three")
	f.fetch(t)
	before = len(fake.ops())
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	var puts []string
	for _, op := range fake.ops()[before:] {
		if key, ok := strings.CutPrefix(op, "PutObject "+repoPrefix); ok {
			puts = append(puts, key)
		}
	}
	if len(puts) != 3 || !isPackFile(puts[0]) || !isPackFile(puts[1]) || puts[2] != "packed-refs" {
		t.Errorf("puts = %v, want one pack, its index and packed-refs", puts)
	}
	if got, want := f.refs(t, f.download(t, fake, repoPrefix)), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
}

// An update stopped after the packs and before packed-refs leaves the previous snapshot whole,
// and the next update completes it.
func TestUpdateInterruptedBeforeRefsKeepsSnapshot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	old := f.wantRefs(t)
	f.src.Commit("three")
	f.src.Git("branch", "--force", "feature")
	f.fetch(t)
	for _, stop := range []string{".pack", ".idx", "packed-refs"} {
		fake.setFail(func(op, key string) bool { return op == "PutObject" && strings.HasSuffix(key, stop) })
		if err := d.Update(t.Context(), f.repo, f.cache); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
			t.Fatalf("update stopped at %s = %v, want the store's AccessDenied", stop, err)
		}
		if got := f.refs(t, f.download(t, fake, repoPrefix)); !maps.Equal(got, old) {
			t.Errorf("after an update stopped at %s refs = %v\nwant the old %v", stop, got, old)
		}
	}

	fake.setFail(nil)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if got, want := f.refs(t, f.download(t, fake, repoPrefix)), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
}

// A pack larger than the part size goes up in parts, and a failed part aborts the upload, so
// no partial object is left under the pack's name.
func TestUpdateUploadsLargePacksInParts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	big := make([]byte, 64<<10)
	rng := rand.NewChaCha8([32]byte{1})
	if _, err := rng.Read(big); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.src.Dir, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	f.src.Git("add", "big.bin")
	f.src.Git("commit", "--quiet", "--message=big")
	f.fetch(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	s3.SetPartSize(d, 16<<10)

	parts := 0
	fake.setFail(func(op, _ string) bool {
		if op != "UploadPart" {
			return false
		}
		parts++
		return parts == 2
	})
	if err := d.Update(t.Context(), f.repo, f.cache); err == nil {
		t.Fatal("update with a failing part succeeded")
	}
	if !slices.ContainsFunc(fake.ops(), func(op string) bool { return strings.HasPrefix(op, "AbortMultipartUpload") }) {
		t.Errorf("the failed upload wasn't aborted: %v", fake.ops())
	}
	for _, rel := range relKeys(fake.keys(""), repoPrefix) {
		if strings.HasSuffix(rel, ".pack") {
			if b, _ := fake.object(repoPrefix + rel); len(b) > 16<<10 {
				t.Errorf("a large pack %s is stored after its upload failed", rel)
			}
		}
	}

	fake.setFail(nil)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fake.ops(), func(op string) bool { return strings.HasPrefix(op, "CompleteMultipartUpload") }) {
		t.Errorf("no multipart upload completed: %v", fake.ops())
	}
	if got, want := f.refs(t, f.download(t, fake, repoPrefix)), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
}

// A cache that was lost and rebuilt keeps the bucket's archive refs, and a branch it moved
// without keeping the old commit gets an archive ref, whose commit is in the bucket's old pack.
func TestUpdateFromRebuiltCacheKeepsHistory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	if err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	oldArchives := f.refs(t, f.cache)
	maps.DeleteFunc(oldArchives, func(ref, _ string) bool { return !strings.HasPrefix(ref, core.RefsArchive) })
	oldMain := f.src.Git("rev-parse", "main")

	f.src.Git("checkout", "--quiet", "--orphan", "fresh")
	f.src.Commit("rewritten")
	f.src.Git("branch", "--force", "main", "fresh")
	f.src.Git("checkout", "--quiet", "main")
	f.src.Git("branch", "--delete", "--force", "fresh")
	f.rebuild(t)
	if err := newDest(t, f, fake).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, f.download(t, fake, repoPrefix))
	for ref, oid := range oldArchives {
		if got[ref] != oid {
			t.Errorf("archive ref %s = %q, want %s kept", ref, got[ref], oid)
		}
	}
	var kept bool
	for ref, oid := range got {
		kept = kept || strings.HasPrefix(ref, core.RefsArchive) && strings.HasSuffix(ref, "/refs/heads/main") && oid == oldMain
	}
	if !kept {
		t.Errorf("no archive ref keeps the old main %s: %v", oldMain, got)
	}
}

// An archive ref the bucket holds at another commit than the cache fails the update and
// leaves the bucket's refs as they were.
func TestUpdateRefusesToRewriteArchiveRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before, _ := fake.object(repoPrefix + "packed-refs")
	f.setRef(t, core.RefsArchive+"20260101T000000Z/refs/heads/old", f.src.Git("rev-parse", "main"))
	err := d.Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "never rewrites an archive ref") {
		t.Fatalf("update = %v, want the archive ref refused", err)
	}
	if after, _ := fake.object(repoPrefix + "packed-refs"); string(after) != string(before) {
		t.Errorf("packed-refs changed:\n%s\nwant\n%s", after, before)
	}
}

// A credential that can't be read fails the update with its name, before any request.
func TestUpdateNamesAMissingCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake, func(o *s3.Options) { o.SecretAccessKey = "nope" })
	err := d.Update(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), `no credential is called "nope"`) {
		t.Errorf("update = %v, want the credential named", err)
	}
	if n := len(fake.ops()); n != 0 {
		t.Errorf("%d requests made without a credential", n)
	}
}
