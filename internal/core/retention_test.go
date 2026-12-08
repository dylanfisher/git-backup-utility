package core_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// days90 is the archive retention these tests run with.
const days90 = 90 * 24 * time.Hour

const oid1 = "1111111111111111111111111111111111111111"

// Only archive refs whose name gbu writes and whose date is before the cutoff expire, whatever
// kind of ref they kept: a branch, a tag, notes, a pull request's head. Live refs, a ref dated
// exactly at the cutoff or later, and a name that doesn't parse are kept;
// the last is reported so the run can warn about it.
func TestExpiredArchives(t *testing.T) {
	t.Parallel()
	cutoff := time.Date(2026, 9, 6, 9, 0, 0, 0, time.UTC)
	refs := map[string]string{
		"refs/heads/main":                oid1,
		"refs/tags/v1":                   oid1,
		"refs/pull/1/head":               oid1,
		core.RefsIncoming + "heads/main": oid1,
		core.RefsArchive + "20260101T000000Z/refs/heads/old":      oid1,
		core.RefsArchive + "20260101T000000Z-001/refs/tags/v0":    oid1,
		core.RefsArchive + "20260101T000000Z-1000/refs/heads/a/b": oid1,
		core.RefsArchive + "20260906T085959Z/refs/heads/second":   oid1,
		core.RefsArchive + "20260906T090000Z/refs/heads/at":       oid1,
		core.RefsArchive + "20261201T000000Z/refs/heads/new":      oid1,
		core.RefsArchive + "20260101T000000Z-x/refs/heads/bad":    oid1,
		core.RefsArchive + "20260101T000000Z-01/refs/heads/bad":   oid1,
		core.RefsArchive + "20261340T000000Z/refs/heads/bad":      oid1,
		core.RefsArchive + "2026-01-01/refs/heads/bad":            oid1,
		core.RefsArchive + "20260101T000000Z/refs/pull/1/head":    oid1,
		core.RefsArchive + "20260101T000000Z/refs/notes/commits":  oid1,
		core.RefsArchive + "20260101T000000Z/refs/gbu/archive/x":  oid1,
		core.RefsArchive + "20260101T000000Z/heads/old":           oid1,
		core.RefsArchive + "20260101T000000Z/refs/heads/":         oid1,
		core.RefsArchive + "20260101T000000Z":                     oid1,
	}

	expired, unknown := core.ExpiredArchives(refs, cutoff)

	var got []string
	for _, a := range expired {
		got = append(got, a.Archive)
		if a.Object != oid1 || !strings.HasSuffix(a.Archive, "/"+a.Ref) {
			t.Errorf("expired %+v: want the ref it kept and its object", a)
		}
	}
	want := []string{
		core.RefsArchive + "20260101T000000Z/refs/heads/old",
		core.RefsArchive + "20260101T000000Z/refs/notes/commits",
		core.RefsArchive + "20260101T000000Z/refs/pull/1/head",
		core.RefsArchive + "20260101T000000Z-001/refs/tags/v0",
		core.RefsArchive + "20260101T000000Z-1000/refs/heads/a/b",
		core.RefsArchive + "20260906T085959Z/refs/heads/second",
	}
	if !slices.Equal(got, want) {
		t.Errorf("expired = %q,\nwant %q", got, want)
	}
	wantUnknown := []string{
		core.RefsArchive + "2026-01-01/refs/heads/bad",
		core.RefsArchive + "20260101T000000Z",
		core.RefsArchive + "20260101T000000Z-01/refs/heads/bad",
		core.RefsArchive + "20260101T000000Z-x/refs/heads/bad",
		core.RefsArchive + "20260101T000000Z/heads/old",
		core.RefsArchive + "20260101T000000Z/refs/gbu/archive/x",
		core.RefsArchive + "20260101T000000Z/refs/heads/",
		core.RefsArchive + "20261340T000000Z/refs/heads/bad",
	}
	if !slices.Equal(unknown, wantUnknown) {
		t.Errorf("unknown = %q,\nwant %q", unknown, wantUnknown)
	}
}

// pruningDest is a fake destination that holds refs and removes archive refs from them.
type pruningDest struct {
	*coretest.Destination

	mu      sync.Mutex
	refs    map[string]string // nil: no copy here
	removed [][]string
	fail    error
}

var _ core.ArchivePruner = (*pruningDest)(nil)

func newPruningDest(name string, refs map[string]string) *pruningDest {
	return &pruningDest{Destination: coretest.NewDestination(name), refs: refs}
}

func (d *pruningDest) Restore(context.Context, core.Repo, string) (string, error) {
	return "", errors.New("not used")
}

func (d *pruningDest) Refs(context.Context, core.Repo) (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refs == nil {
		return nil, fs.ErrNotExist
	}
	return maps.Clone(d.refs), nil
}

func (d *pruningDest) RemoveArchives(_ context.Context, _ core.Repo, _ string, archives []core.ArchivedRef) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return d.fail
	}
	var names []string
	for _, a := range archives {
		names = append(names, a.Archive)
		delete(d.refs, a.Archive)
	}
	d.removed = append(d.removed, names)
	return nil
}

func (d *pruningDest) removals() [][]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.removed)
}

// archiveGone makes the cache hold one archive ref dated t0, stamp0+refs/heads/gone, and
// returns it.
func (f *fixture) archiveGone() string {
	f.t.Helper()
	f.up.Commit("one")
	f.up.Git("branch", "gone")
	f.run()
	f.up.Git("branch", "-D", "gone")
	f.run()
	ref := stamp0 + "refs/heads/gone"
	if _, ok := f.refs(core.RefsArchive)[ref]; !ok {
		f.t.Fatalf("no %s in the cache: %v", ref, f.refs(""))
	}
	return ref
}

func archiveNames(as []core.ArchivedRef) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.Archive)
	}
	return out
}

// With no retention, archive refs are kept however old they are.
func TestRunKeepsArchivesForeverWithoutRetention(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ref := f.archiveGone()
	f.clock.Advance(10 * 365 * 24 * time.Hour)

	s := f.run()

	if _, ok := f.refs(core.RefsArchive)[ref]; !ok {
		t.Errorf("%s was removed with no retention set", ref)
	}
	if len(s.Repos[0].ArchivesRemoved) != 0 || !s.ArchiveCutoff.IsZero() {
		t.Errorf("removed = %v, cutoff = %v; want none and zero", s.Repos[0].ArchivesRemoved, s.ArchiveCutoff)
	}
}

// With a retention, a run removes from the cache and from each destination the archive refs
// dated before its start less the retention, and keeps newer ones, branches and tags.
func TestRunRemovesExpiredArchives(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ref := f.archiveGone()
	f.up.Git("tag", "v1")
	destOnly := core.RefsArchive + "20260101T000000Z/refs/heads/elsewhere"
	fresh := core.RefsArchive + "20270301T000000Z/refs/heads/fresh"
	dst := newPruningDest("dst", map[string]string{destOnly: oid1, fresh: oid1, ref: oid1, "refs/heads/main": oid1})
	opts := f.options()
	opts.ArchiveRetention = days90
	opts.Destinations = []core.Destination{dst}

	// One second short of 90 days: nothing has expired yet.
	f.clock.Set(t0.Add(days90))
	s := f.runWith(opts)
	if s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}
	if _, ok := f.refs(core.RefsArchive)[ref]; !ok {
		t.Fatalf("%s was removed at exactly the retention", ref)
	}
	if got := dst.removals(); len(got) != 1 || !slices.Equal(got[0], []string{destOnly}) {
		t.Fatalf("destination removals = %q, want only %s", got, destOnly)
	}

	f.clock.Set(t0.Add(days90 + time.Second))
	s = f.runWith(opts)

	if s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}
	if want := t0.Add(time.Second); !s.ArchiveCutoff.Equal(want) {
		t.Errorf("cutoff = %v, want %v", s.ArchiveCutoff, want)
	}
	if got := f.refs(core.RefsArchive); len(got) != 0 {
		t.Errorf("cache archive refs after the retention = %v, want none", got)
	}
	if got := f.refs("refs/tags/"); len(got) != 1 {
		t.Errorf("cache tags = %v, want v1 kept", got)
	}
	if got := archiveNames(s.Repos[0].ArchivesRemoved); !slices.Equal(got, []string{ref}) {
		t.Errorf("cache removed = %q, want %s", got, ref)
	}
	if got := archiveNames(s.Repos[0].Destinations[0].ArchivesRemoved); !slices.Equal(got, []string{ref}) {
		t.Errorf("destination removed = %q, want %s", got, ref)
	}
	if _, ok := dst.refs[fresh]; !ok {
		t.Errorf("the destination lost %s, which is newer than the cutoff", fresh)
	}
	if _, ok := dst.refs["refs/heads/main"]; !ok {
		t.Error("the destination lost a branch")
	}
}

// A dry run lists what each place would remove and removes nothing.
func TestRunDryRunListsExpiredArchives(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ref := f.archiveGone()
	destOnly := core.RefsArchive + "20260101T000000Z/refs/heads/elsewhere"
	dst := newPruningDest("dst", map[string]string{destOnly: oid1})
	none := newPruningDest("new", nil)
	opts := f.options()
	opts.ArchiveRetention = days90
	opts.Destinations = []core.Destination{dst, none}
	opts.DryRun = true
	f.clock.Advance(days90 + time.Hour)

	s := f.runWith(opts)

	if s.Failed() {
		t.Fatalf("dry run failed: %+v", s.Repos)
	}
	r := s.Repos[0]
	if r.Status != core.StatusPlanned {
		t.Errorf("status = %v, want planned", r.Status)
	}
	if got := archiveNames(r.ArchivesRemoved); !slices.Equal(got, []string{ref}) {
		t.Errorf("cache would remove %q, want %s", got, ref)
	}
	if got := archiveNames(r.Destinations[0].ArchivesRemoved); !slices.Equal(got, []string{destOnly}) {
		t.Errorf("destination would remove %q, want %s", got, destOnly)
	}
	if len(r.Destinations[1].ArchivesRemoved) != 0 || r.Destinations[1].Status != core.StatusPlanned {
		t.Errorf("destination with no copy = %+v, want planned with nothing to remove", r.Destinations[1])
	}
	if _, ok := f.refs(core.RefsArchive)[ref]; !ok {
		t.Errorf("the dry run removed %s from the cache", ref)
	}
	if len(dst.removals()) != 0 || len(dst.Calls()) != 0 {
		t.Errorf("the dry run wrote to the destination: removals %q, updates %d", dst.removals(), len(dst.Calls()))
	}
}

// A dry run of a repo the cache doesn't hold yet has nothing to remove there and doesn't
// create the cache repo.
func TestRunDryRunWithRetentionAndNoCache(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	opts := f.options()
	opts.ArchiveRetention = days90
	opts.DryRun = true

	s := f.runWith(opts)

	if s.Failed() || len(s.Repos[0].ArchivesRemoved) != 0 {
		t.Errorf("dry run = %+v, want planned with nothing to remove", s.Repos[0])
	}
	if _, err := os.Stat(f.cacheDir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the dry run made the cache repo: %v", err)
	}
}

// A removal from the cache that fails fails the repo, still updates its destinations, and
// removes nothing from them, so no destination lacks an archive ref the cache still holds.
func TestRunFailedCacheRemovalKeepsDestinations(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ref := f.archiveGone()
	destOnly := core.RefsArchive + "20260101T000000Z/refs/heads/elsewhere"
	dst := newPruningDest("dst", map[string]string{destOnly: oid1})
	opts := f.options()
	opts.ArchiveRetention = days90
	opts.Destinations = []core.Destination{dst}
	// A lock file on the ref fails git's delete of it, as another git holding it would.
	lock := filepath.Join(f.cacheDir(), filepath.FromSlash(ref)+".lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(days90 + time.Hour)

	s := f.runWith(opts)

	r := s.Repos[0]
	if r.Status != core.StatusFailed || r.Err == nil || !strings.Contains(r.Err.Error(), "archive") {
		t.Errorf("repo = %v, %v; want failed with the removal's error", r.Status, r.Err)
	}
	if d := r.Destinations[0]; d.Status != core.StatusOK || len(dst.Calls()) != 1 {
		t.Errorf("destination = %v after %d updates, want ok after 1", d.Status, len(dst.Calls()))
	}
	if len(dst.removals()) != 0 {
		t.Errorf("destination removals = %q, want none", dst.removals())
	}
	if _, ok := f.refs(core.RefsArchive)[ref]; !ok {
		t.Errorf("%s is gone from the cache", ref)
	}
}

// A removal at a destination that fails fails only that destination.
func TestRunFailedDestinationRemovalFailsThatDestination(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.archiveGone()
	bad := newPruningDest("bad", map[string]string{core.RefsArchive + "20260101T000000Z/refs/heads/x": oid1})
	bad.fail = errors.New("access denied")
	good := newPruningDest("good", map[string]string{})
	opts := f.options()
	opts.ArchiveRetention = days90
	opts.Destinations = []core.Destination{bad, good}
	f.clock.Advance(days90 + time.Hour)

	s := f.runWith(opts)

	r := s.Repos[0]
	if r.Status != core.StatusOK {
		t.Errorf("repo = %v, %v; want ok", r.Status, r.Err)
	}
	if d := r.Destinations[0]; d.Status != core.StatusFailed || !strings.Contains(d.Err.Error(), "access denied") {
		t.Errorf("bad = %v, %v; want failed with its error", d.Status, d.Err)
	}
	if d := r.Destinations[1]; d.Status != core.StatusOK {
		t.Errorf("good = %v, %v; want ok", d.Status, d.Err)
	}
}

func TestRunRefusesANegativeArchiveRetention(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	opts := f.options()
	opts.ArchiveRetention = -time.Hour
	if _, err := core.Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "archive retention") {
		t.Errorf("Run with a negative retention = %v, want an error naming it", err)
	}
}
