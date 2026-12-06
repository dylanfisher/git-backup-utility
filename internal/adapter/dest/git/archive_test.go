package git_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// A cache that is lost and rebuilt has none of its old archive refs. The target's copies are
// the only ones left, so an update must keep them.
func TestUpdateKeepsArchiveRefsTheCacheLacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	kept := f.refs(t, target, "")[archivedFeature]
	newer := core.RefsArchive + "20260102T000000Z/refs/heads/trunk"
	f.update(t, git.RefUpdate{Ref: archivedFeature, Old: kept}, git.RefUpdate{Ref: newer, New: kept})

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, target, core.RefsArchive)
	if want := map[string]string{archivedFeature: kept, newer: kept}; !maps.Equal(got, want) {
		t.Errorf("target archive refs = %v, want %v", got, want)
	}
}

// An archive ref never changes once written. If the cache holds a different commit under the
// same name, even one that descends from the target's, the update fails for this repo and
// changes nothing.
func TestUpdateRefusesToRewriteAnArchiveRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, target, "")
	cacheRefs := f.refs(t, f.cache, "")
	f.update(t, git.RefUpdate{Ref: archivedFeature, New: cacheRefs["refs/heads/trunk"], Old: cacheRefs[archivedFeature]})
	f.src.Commit("three")
	f.sync(t)

	err := d.Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), archivedFeature) {
		t.Fatalf("Update = %v, want an error naming %s", err, archivedFeature)
	}
	if got := f.refs(t, target, ""); !maps.Equal(got, before) {
		t.Errorf("target refs = %v, want them unchanged at %v", got, before)
	}
}

// A cache lost and rebuilt while upstream rewrote trunk, deleted a branch and moved a tag holds
// neither the old commits nor an archive of them. The target keeps each under an archive ref
// of its own, fetched back into the cache to be pushed, before its branches and tags change.
func TestUpdateArchivesWhatARebuiltCacheWouldDrop(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	f.src.Git("branch", "doomed")
	f.sync(t)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	old := f.refs(t, target, "")

	// The rebuilt cache: a new, empty repo filled from an upstream that rewrote history.
	f.src.Git("branch", "--delete", "--force", "doomed")
	f.src.Git("commit", "--quiet", "--amend", "--allow-empty", "--message=two, rewritten")
	f.src.Git("tag", "--force", "v1")
	f.cache = f.cache[:len(f.cache)-len(".git")] + "-rebuilt.git"
	if err := f.r.Init(t.Context(), f.cache, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	f.sync(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, target, "")
	const stamp = core.RefsArchive + "20261205T090000Z/"
	want := f.wantRefs(t)
	want[archivedFeature] = old[archivedFeature]
	want[stamp+"refs/heads/doomed"] = old["refs/heads/doomed"]
	want[stamp+"refs/heads/trunk"] = old["refs/heads/trunk"]
	want[stamp+"refs/tags/v1"] = old["refs/tags/v1"]
	if !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}

	// Nothing left to archive: the next update changes nothing.
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if again := f.refs(t, target, ""); !maps.Equal(again, got) {
		t.Errorf("a second update changed the target's refs to %v, want %v", again, got)
	}
}
