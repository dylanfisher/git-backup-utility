package git_test

import (
	"errors"
	"maps"
	"testing"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.ArchivePruner = (*gitdest.Destination)(nil)

// RemoveArchives deletes the archive refs it is given at the target, in batches, and nothing
// else.
func TestRemoveArchivesAtTheTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	gitdest.SetBatch(d, 1)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, target, "")
	other := core.RefsArchive + "20260102T000000Z/refs/heads/trunk"
	if err := f.r.UpdateRefs(t.Context(), target, []git.RefUpdate{{Ref: other, New: before["refs/heads/trunk"]}}); err != nil {
		t.Fatal(err)
	}

	err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{
		{Archive: archivedFeature, Object: before[archivedFeature]},
		{Archive: other, Object: before["refs/heads/trunk"]},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(before)
	delete(want, archivedFeature)
	if got := f.refs(t, target, ""); !maps.Equal(got, want) {
		t.Errorf("target refs = %v\nwant %v", got, want)
	}
}

// RemoveArchives refuses a name outside refs/gbu/archive/, so no bug elsewhere can make it
// delete a branch.
func TestRemoveArchivesRefusesABranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, target, "")

	err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{{Archive: "refs/heads/trunk", Object: before["refs/heads/trunk"]}})

	if err == nil {
		t.Fatal("RemoveArchives of a branch succeeded")
	}
	if got := f.refs(t, target, ""); !maps.Equal(got, before) {
		t.Errorf("target refs = %v\nwant %v", got, before)
	}
}

// A target that doesn't exist yet reads as not found, so a dry run lists nothing to remove
// there instead of failing.
func TestRefsOfAMissingTargetIsNotFound(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, _ := f.dest(t, false)

	_, err := d.Refs(t.Context(), f.repo)

	if !errors.Is(err, git.ErrNotFound) {
		t.Errorf("Refs of a missing target = %v, want git.ErrNotFound", err)
	}
}
