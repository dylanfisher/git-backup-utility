package local_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// A cache that is lost and rebuilt has none of its old archive refs. The destination's copies
// are the only ones left, so an update must keep them.
func TestUpdateKeepsArchiveRefsTheCacheLacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	kept := f.refs(t, dest, "")[archivedFeature]
	newer := core.RefsArchive + "20260102T000000Z/refs/heads/trunk"
	f.update(t, git.RefUpdate{Ref: archivedFeature, Old: kept}, git.RefUpdate{Ref: newer, New: kept})

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, dest, core.RefsArchive)
	if want := map[string]string{archivedFeature: kept, newer: kept}; !maps.Equal(got, want) {
		t.Errorf("destination archive refs = %v, want %v", got, want)
	}
}

// An archive ref never changes once written. If the cache holds a different commit under the
// same name, even one that descends from the destination's, the update fails for this repo and
// changes nothing.
func TestUpdateRefusesToRewriteAnArchiveRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	before := f.refs(t, dest, "")
	cacheRefs := f.refs(t, f.cache, "")
	f.update(t, git.RefUpdate{Ref: archivedFeature, New: cacheRefs["refs/heads/trunk"], Old: cacheRefs[archivedFeature]})
	f.src.Commit("three")
	f.sync(t)

	err := d.Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), archivedFeature) {
		t.Fatalf("Update = %v, want an error naming %s", err, archivedFeature)
	}
	if got := f.refs(t, dest, ""); !maps.Equal(got, before) {
		t.Errorf("destination refs = %v, want them unchanged at %v", got, before)
	}
}
