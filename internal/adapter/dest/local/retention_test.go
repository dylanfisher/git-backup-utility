package local_test

import (
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.ArchivePruner = (*local.Destination)(nil)

// RemoveArchives deletes the archive refs it is given and nothing else.
func TestRemoveArchives(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	before := f.refs(t, dest, "")

	err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{{Archive: archivedFeature, Object: before[archivedFeature]}})
	if err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(before)
	delete(want, archivedFeature)
	if got := f.refs(t, dest, ""); !maps.Equal(got, want) {
		t.Errorf("refs = %v\nwant %v", got, want)
	}
}

// An archive ref that no longer points at the object the run listed is not deleted, and
// neither is any other in the same call.
func TestRemoveArchivesChecksTheObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	before := f.refs(t, dest, "")
	other := core.RefsArchive + "20260102T000000Z/refs/heads/trunk"
	if err := f.r.UpdateRefs(t.Context(), dest, []git.RefUpdate{{Ref: other, New: before["refs/heads/trunk"]}}); err != nil {
		t.Fatal(err)
	}

	err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{
		{Archive: other, Object: before["refs/heads/trunk"]},
		{Archive: archivedFeature, Object: before["refs/heads/trunk"]},
	})

	if err == nil {
		t.Fatal("RemoveArchives with a stale object succeeded")
	}
	if got := f.refs(t, dest, core.RefsArchive); len(got) != 2 {
		t.Errorf("archive refs = %v, want both kept", got)
	}
}

// Through a real run: once the retention passes, the archive ref a deleted branch left is
// removed from the cache and the copy, along with an older one only the copy holds, while
// branches, tags and newer archive refs stay, and verify still passes.
func TestRunRemovesExpiredArchivesFromTheCopy(t *testing.T) {
	t.Parallel()
	rr := newRenameRun(t)
	f := rr.f
	t0 := f.clk.Now()
	run := func(retention time.Duration) core.Summary {
		t.Helper()
		s, err := core.Run(t.Context(), core.RunOptions{
			Git: f.r, CacheRoot: filepath.Join(rr.dir, "mirrors"),
			LockPath: filepath.Join(rr.dir, "state", "run.lock"), StatePath: filepath.Join(rr.dir, "state", "state.json"),
			Sources: []core.Source{coretest.NewSource("src", rr.before)}, Destinations: []core.Destination{rr.dest},
			Concurrency: 1, RepackInterval: 24 * time.Hour, ArchiveRetention: retention, Clock: f.clk,
			Log: slog.New(slog.DiscardHandler),
		})
		if err != nil {
			t.Fatal(err)
		}
		if s.Failed() {
			t.Fatalf("run failed: %+v", s.Repos)
		}
		return s
	}
	run(0)
	f.src.Git("branch", "-D", "feature")
	run(0)
	rel, err := rr.before.Path()
	if err != nil {
		t.Fatal(err)
	}
	dest, cache := filepath.Join(rr.root, rel), filepath.Join(rr.dir, "mirrors", rel)
	gone := core.RefsArchive + t0.Format("20060102T150405Z") + "/refs/heads/feature"
	if _, ok := f.refs(t, dest, "")[gone]; !ok {
		t.Fatalf("no %s at the copy: %v", gone, f.refs(t, dest, ""))
	}
	trunk := f.refs(t, dest, "")["refs/heads/trunk"]
	destOnly := core.RefsArchive + "20250101T000000Z/refs/heads/old"
	fresh := core.RefsArchive + "20270301T000000Z/refs/heads/trunk"
	if err := f.r.UpdateRefs(t.Context(), dest, []git.RefUpdate{{Ref: destOnly, New: trunk}, {Ref: fresh, New: trunk}}); err != nil {
		t.Fatal(err)
	}
	f.clk.Advance(91 * 24 * time.Hour)

	s := run(90 * 24 * time.Hour)

	if got := len(s.Repos[0].Destinations[0].ArchivesRemoved); got != 2 {
		t.Errorf("removed %d archive refs at the copy, want 2", got)
	}
	if got := f.refs(t, cache, core.RefsArchive); len(got) != 0 {
		t.Errorf("cache archive refs = %v, want none", got)
	}
	got := f.refs(t, dest, "")
	for ref := range got {
		if strings.HasPrefix(ref, core.RefsArchive) && ref != fresh {
			t.Errorf("the copy still holds %s", ref)
		}
	}
	if _, ok := got[fresh]; !ok {
		t.Errorf("the copy lost %s, newer than the cutoff", fresh)
	}
	for _, ref := range []string{"refs/heads/trunk", "refs/tags/v1", "refs/tags/v2"} {
		if _, ok := got[ref]; !ok {
			t.Errorf("the copy lost %s", ref)
		}
	}
	if err := rr.dest.Verify(t.Context(), rr.before, cache); err != nil {
		t.Errorf("verify after the removal: %v", err)
	}
}
