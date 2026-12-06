package s3_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// objectKeys returns the keys under objects/ of the repo in the bucket, relative to its
// prefix, sorted.
func objectKeys(fake *fakeS3) []string {
	var out []string
	for _, rel := range relKeys(fake.keys(repoPrefix), repoPrefix) {
		if strings.HasPrefix(rel, "objects/") {
			out = append(out, rel)
		}
	}
	slices.Sort(out)
	return out
}

// cacheObjects returns the files the bucket must hold under objects/ for the cache as it is:
// its packs, their indexes and its loose objects, relative to the repo, sorted.
func cacheObjects(t *testing.T, f *fixture) []string {
	t.Helper()
	var out []string
	for _, pattern := range []string{"pack/pack-*.pack", "pack/pack-*.idx", "??/*"} {
		files, err := filepath.Glob(filepath.Join(f.cache, "objects", filepath.FromSlash(pattern)))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			rel, err := filepath.Rel(f.cache, file)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, filepath.ToSlash(rel))
		}
	}
	slices.Sort(out)
	return out
}

// writeLoose writes content into the cache as a loose blob and returns its key relative to
// the repo, objects/xx/….
func (f *fixture) writeLoose(t *testing.T, content string) string {
	t.Helper()
	out, err := f.r.Run(t.Context(), git.Cmd{GitDir: f.cache, Args: []string{"hash-object", "-w", "--stdin"}, Stdin: strings.NewReader(content + "\n")})
	if err != nil {
		t.Fatal(err)
	}
	oid := strings.TrimSpace(string(out))
	return "objects/" + oid[:2] + "/" + oid[2:]
}

// grow commits upstream, fetches the commit into the cache as a pack of one object, and,
// with d given, updates d.
func (f *fixture) grow(t *testing.T, d *s3.Destination) {
	t.Helper()
	f.src.Commit("grow")
	f.fetch(t)
	if d == nil {
		return
	}
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
}

// repack repacks the cache. After two grows, it combines their two packs of one object each,
// and leaves the larger first pack alone.
func (f *fixture) repack(t *testing.T) {
	t.Helper()
	if err := f.r.Repack(t.Context(), f.cache); err != nil {
		t.Fatal(err)
	}
}

// checkBucket fails t unless the repo in the bucket is whole: gbu verify's check passes, and
// the repo passes git fsck once downloaded, packs read in full, with the cache's refs.
func checkBucket(t *testing.T, f *fixture, fake *fakeS3, d *s3.Destination) {
	t.Helper()
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Errorf("Verify: %v", err)
	}
	refs := f.refs(t, f.download(t, fake, repoPrefix))
	if want := f.wantRefs(t); !maps.Equal(refs, want) {
		t.Errorf("refs = %v\nwant %v", refs, want)
	}
}

// Over repeated fetches and repacks, the bucket holds exactly the cache's packs after each
// update, so its object count stays bounded, and the repo in it stays whole.
func TestUpdateAfterRepackDeletesReplacedPacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	for round := range 4 {
		f.src.Commit("round")
		f.fetch(t)
		if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
			t.Fatal(err)
		}
		f.repack(t)
		if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
			t.Fatal(err)
		}
		if got, want := objectKeys(fake), cacheObjects(t, f); !slices.Equal(got, want) {
			t.Errorf("round %d: the bucket holds %v\nwant the cache's %v", round, got, want)
		}
		checkBucket(t, f, fake, d)
	}
}

// Deletes come after every write of the update, refs and HEAD included, and a pack goes
// before its index.
func TestUpdateDeletesAfterRefsPackBeforeIndex(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.grow(t, d)
	f.grow(t, nil)
	f.repack(t)
	before := len(fake.ops())

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	ops := fake.ops()[before:]
	lastPut, firstDelete := -1, -1
	deleted := map[string]int{}
	for i, op := range ops {
		switch {
		case strings.HasPrefix(op, "PutObject "):
			lastPut = i
		case strings.HasPrefix(op, "DeleteObject "):
			if firstDelete < 0 {
				firstDelete = i
			}
			deleted[strings.TrimPrefix(op, "DeleteObject "+repoPrefix)] = i
		}
	}
	if firstDelete < 0 || !slices.Contains(putsSince(fake, before), "packed-refs") {
		t.Fatalf("ops = %v, want packed-refs written and old packs deleted", ops)
	}
	if firstDelete < lastPut {
		t.Errorf("ops = %v, want every delete after the last put", ops)
	}
	for rel, at := range deleted {
		if pack, ok := strings.CutSuffix(rel, ".idx"); ok {
			if p, ok := deleted[pack+".pack"]; !ok || p > at {
				t.Errorf("ops = %v, want %s.pack deleted before its index", ops, pack)
			}
		}
	}
}

// An update stopped while deleting leaves a whole repo, and the next update finishes the
// cleanup, an index left without its pack included.
func TestUpdateInterruptedWhileDeleting(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.grow(t, d)
	f.grow(t, d)
	f.repack(t)
	fake.setFail(func(op, key string) bool { return op == "DeleteObject" && strings.HasSuffix(key, ".idx") })

	if err := d.Update(t.Context(), f.repo, f.cache); err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("update stopped while deleting = %v, want the store's AccessDenied", err)
	}
	// git reads the repo whole; Verify reports the index left without its pack until the next
	// update deletes it.
	if got, want := f.refs(t, f.download(t, fake, repoPrefix)), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err == nil || !strings.Contains(err.Error(), "its index is there") {
		t.Errorf("Verify of the stopped delete = %v, want it to name the index left without its pack", err)
	}

	fake.setFail(nil)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if got, want := objectKeys(fake), cacheObjects(t, f); !slices.Equal(got, want) {
		t.Errorf("the bucket holds %v\nwant the cache's %v", got, want)
	}
	checkBucket(t, f, fake, d)
}

// A damaged index of a pack the cache replaced fails every update, naming the index, and
// its pack stays: nothing can tell what it holds.
func TestUpdateFailsOnADamagedIndexOfAReplacedPack(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.grow(t, d)
	f.grow(t, d)
	f.repack(t)
	var damaged string
	for _, rel := range objectKeys(fake) {
		if strings.HasSuffix(rel, ".idx") && !slices.Contains(cacheObjects(t, f), rel) {
			damaged = rel
		}
	}
	if damaged == "" {
		t.Fatal("the repack replaced no pack the bucket holds")
	}
	b, _ := fake.object(repoPrefix + damaged)
	fake.setObject(repoPrefix+damaged, b[:len(b)/2])

	for range 2 {
		err := d.Update(t.Context(), f.repo, f.cache)
		if err == nil || !strings.Contains(err.Error(), damaged) {
			t.Errorf("update = %v, want an error naming %s", err, damaged)
		}
	}
	if _, ok := fake.object(repoPrefix + strings.TrimSuffix(damaged, ".idx") + ".pack"); !ok {
		t.Error("the pack of the damaged index was deleted")
	}
}

// Prune deletes only names gbu writes itself (record 0022): files a newer gbu or a person put
// under objects/, such as a pack not named by its checksum or a .rev, stay.
func TestUpdateLeavesFilesItDoesntWrite(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	foreign := []string{
		"objects/pack/pack-extra.idx",
		"objects/pack/pack-extra2.pack",
		"objects/pack/pack-" + strings.Repeat("a", 40) + ".rev",
		"objects/info/packs",
	}
	for _, rel := range foreign {
		fake.setObject(repoPrefix+rel, []byte("not gbu's"))
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	for _, rel := range foreign {
		if _, ok := fake.object(repoPrefix + rel); !ok {
			t.Errorf("the update deleted %s, which gbu never writes", rel)
		}
	}
}

// A loose object the bucket holds is deleted once the cache has packed it.
func TestUpdateDeletesLooseObjectsTheCachePacked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	loose := f.writeLoose(t, "loose")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if _, ok := fake.object(repoPrefix + loose); !ok {
		t.Fatalf("the update didn't upload the loose object %s", loose)
	}
	f.repack(t)
	if _, err := os.Stat(filepath.Join(f.cache, filepath.FromSlash(loose))); err == nil {
		t.Fatal("the repack left the loose object")
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := objectKeys(fake), cacheObjects(t, f); !slices.Equal(got, want) {
		t.Errorf("the bucket holds %v\nwant the cache's %v", got, want)
	}
	checkBucket(t, f, fake, d)
}

// A loose object only the bucket holds, as after the cache was lost and rebuilt, stays, while
// one the cache has since packed goes.
func TestUpdateKeepsLooseObjectsTheCacheLacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	only := f.writeLoose(t, "only in the bucket")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.rebuild(t)
	packed := f.writeLoose(t, "packed later")
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.repack(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if _, ok := fake.object(repoPrefix + only); !ok {
		t.Errorf("the update deleted %s, a loose object the cache lacks", only)
	}
	if _, ok := fake.object(repoPrefix + packed); ok {
		t.Errorf("the update kept %s, which the cache has packed", packed)
	}
	f.download(t, fake, repoPrefix)
}

// A pack holding objects the cache lacks stays, as after the cache was lost and rebuilt:
// the bucket's archive refs still reach them. Its index is read on each update to tell.
func TestUpdateKeepsPacksWithObjectsTheCacheLacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	oldPacks := cachePacks(t, f)
	oldArchives := f.refs(t, f.cache)

	// Upstream rewrites main and drops every other ref, so the rebuilt cache holds none of
	// the old objects.
	f.src.Git("checkout", "--quiet", "--orphan", "fresh")
	f.src.Commit("rewritten")
	f.src.Git("branch", "--force", "main", "fresh")
	f.src.Git("checkout", "--quiet", "main")
	f.src.Git("branch", "--delete", "--force", "fresh", "feature")
	f.src.Git("tag", "--delete", "v1", "v2")
	f.rebuild(t)
	f.src.Commit("more")
	f.fetch(t)
	f.repack(t)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	keys := objectKeys(fake)
	for _, p := range oldPacks {
		if !slices.Contains(keys, p) || !slices.Contains(keys, strings.TrimSuffix(p, ".pack")+".idx") {
			t.Errorf("the bucket lost the old pack %s or its index: %v", p, keys)
		}
	}
	dir := f.download(t, fake, repoPrefix)
	got := f.refs(t, dir)
	for ref, oid := range oldArchives {
		if strings.HasPrefix(ref, "refs/gbu/archive/") && got[ref] != oid {
			t.Errorf("archive ref %s = %q, want %s kept", ref, got[ref], oid)
		}
	}
}
