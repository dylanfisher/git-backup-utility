package s3_test

import (
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/s3"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
)

var _ core.ArchivePruner = (*s3.Destination)(nil)

const oldArchive = core.RefsArchive + "20260101T000000Z/refs/heads/old"

// RemoveArchives rewrites packed-refs without the archive refs it is given, and deletes no
// object: the objects stay in the bucket.
func TestRemoveArchivesFromTheBucket(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, f.download(t, fake, repoPrefix))
	keys := fake.keys(repoPrefix)

	err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{{Archive: oldArchive, Object: before[oldArchive]}})
	if err != nil {
		t.Fatal(err)
	}
	want := maps.Clone(before)
	delete(want, oldArchive)
	if got := f.refs(t, f.download(t, fake, repoPrefix)); !maps.Equal(got, want) {
		t.Errorf("bucket refs = %v\nwant %v", got, want)
	}
	if got := fake.keys(repoPrefix); !slices.Equal(got, keys) {
		t.Errorf("bucket keys = %v\nwant %v", got, keys)
	}
}

// An archive ref the bucket holds at another object than the run listed, or a name outside
// refs/gbu/archive/, fails the removal and leaves packed-refs as it was.
func TestRemoveArchivesRefusesAMismatch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before, _ := fake.object(repoPrefix + "packed-refs")
	main := f.src.Git("rev-parse", "main")

	for _, a := range []core.ArchivedRef{
		{Archive: oldArchive, Object: main},
		{Archive: "refs/heads/main", Object: main},
		{Archive: core.RefsArchive + "20260101T000000Z/refs/heads/absent", Object: main},
	} {
		if err := d.RemoveArchives(t.Context(), f.repo, f.cache, []core.ArchivedRef{a}); err == nil {
			t.Errorf("RemoveArchives(%s at %s) succeeded", a.Archive, a.Object)
		}
	}
	if after, _ := fake.object(repoPrefix + "packed-refs"); string(after) != string(before) {
		t.Errorf("packed-refs changed:\n%s\nwant\n%s", after, before)
	}
}

// Through a real run whose cache never held the bucket's old archive ref, as after a lost
// cache: the update keeps it, and once the retention passes the run removes it, with the
// newer archive ref of a deleted branch kept.
func TestRunRemovesExpiredArchivesFromTheBucket(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	clk := clocktest.New(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC))
	repo := f.repo
	repo.CloneURL = f.src.Dir
	run := func(retention time.Duration) core.Summary {
		t.Helper()
		s, err := core.Run(t.Context(), core.RunOptions{
			Git: f.r, CacheRoot: filepath.Join(dir, "mirrors"),
			LockPath: filepath.Join(dir, "run.lock"), StatePath: filepath.Join(dir, "state.json"),
			Sources: []core.Source{coretest.NewSource("src", repo)}, Destinations: []core.Destination{d},
			Concurrency: 1, RepackInterval: 24 * time.Hour, ArchiveRetention: retention, Clock: clk,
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
	if _, ok := f.refs(t, f.download(t, fake, repoPrefix))[oldArchive]; !ok {
		t.Fatalf("the update dropped %s", oldArchive)
	}
	clk.Advance(30 * 24 * time.Hour)
	f.src.Git("branch", "--delete", "--force", "feature")
	run(0)

	s := run(90 * 24 * time.Hour)

	if got := s.Repos[0].Destinations[0].ArchivesRemoved; len(got) != 1 || got[0].Archive != oldArchive {
		t.Errorf("removed %+v, want only %s", got, oldArchive)
	}
	var archives []string
	for ref := range f.refs(t, f.download(t, fake, repoPrefix)) {
		if strings.HasPrefix(ref, core.RefsArchive) {
			archives = append(archives, ref)
		}
	}
	if want := []string{core.RefsArchive + "20270104T090000Z/refs/heads/feature"}; !slices.Equal(archives, want) {
		t.Errorf("bucket archive refs = %v, want %v", archives, want)
	}
}
