package local_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

const archivedFeature = core.RefsArchive + "20260101T000000Z/refs/heads/feature"

// fixture is a source repo and a cache repo filled from it the way the cache fills one: a fetch
// into refs/gbu/incoming/, then live and archive refs written by a ref transaction.
type fixture struct {
	r     *git.Runner
	clk   *clocktest.Clock
	src   *gittest.Repo
	cache string
	repo  core.Repo
}

// newFixture builds a cache whose default branch is trunk, not git's built-in default, with
// a branch, a light tag, an annotated tag and one archive ref.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	src.Git("symbolic-ref", "HEAD", "refs/heads/trunk")
	one := src.Commit("one")
	src.Git("branch", "feature")
	src.Git("tag", "v1")
	src.Commit("two")
	src.Git("tag", "--annotate", "--message=v2", "v2")
	f := &fixture{
		r: r, clk: clocktest.New(time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)),
		src: src, cache: filepath.Join(t.TempDir(), "cache.git"),
		repo: core.Repo{Host: "example.com", Owner: "me", Name: "proj", DefaultBranch: "trunk"},
	}
	err := r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files", Config: []git.Setting{{Key: "gc.auto", Value: "0"}}})
	if err != nil {
		t.Fatal(err)
	}
	f.sync(t)
	f.update(t, git.RefUpdate{Ref: archivedFeature, New: one})
	if err := r.SetHEAD(t.Context(), f.cache, "refs/heads/trunk"); err != nil {
		t.Fatal(err)
	}
	return f
}

// sync empties the cache's staging refs, fetches the source into them and copies them to the
// live refs, deleting live refs the source no longer has first, so a branch may become a
// directory or the reverse. It archives nothing, as a cache that was lost and rebuilt in
// between would not, and leaves the staging refs in place, as a destination must never copy
// them.
func (f *fixture) sync(t *testing.T) {
	t.Helper()
	var stale []git.RefUpdate
	for ref := range f.refs(t, f.cache, core.RefsIncoming) {
		stale = append(stale, git.RefUpdate{Ref: ref})
	}
	f.update(t, stale...)
	specs := []string{"+refs/heads/*:" + core.RefsIncoming + "heads/*", "+refs/tags/*:" + core.RefsIncoming + "tags/*"}
	if err := f.r.Fetch(t.Context(), f.cache, f.src.Dir, specs, true); err != nil {
		t.Fatal(err)
	}
	incoming := f.refs(t, f.cache, core.RefsIncoming)
	var deletes, updates []git.RefUpdate
	for ref, oid := range incoming {
		updates = append(updates, git.RefUpdate{Ref: "refs/" + strings.TrimPrefix(ref, core.RefsIncoming), New: oid})
	}
	for _, prefix := range []string{"refs/heads/", "refs/tags/"} {
		for ref := range f.refs(t, f.cache, prefix) {
			if _, ok := incoming[core.RefsIncoming+strings.TrimPrefix(ref, "refs/")]; !ok {
				deletes = append(deletes, git.RefUpdate{Ref: ref})
			}
		}
	}
	f.update(t, deletes...)
	f.update(t, updates...)
}

func (f *fixture) update(t *testing.T, updates ...git.RefUpdate) {
	t.Helper()
	if err := f.r.UpdateRefs(t.Context(), f.cache, updates); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) refs(t *testing.T, gitDir, prefix string) map[string]string {
	t.Helper()
	refs, err := f.r.ListRefs(t.Context(), gitDir, prefix)
	if err != nil {
		t.Fatal(err)
	}
	return refs
}

// wantRefs returns the refs a destination should hold: every cache ref except staging.
func (f *fixture) wantRefs(t *testing.T) map[string]string {
	t.Helper()
	want := f.refs(t, f.cache, "")
	maps.DeleteFunc(want, func(ref, _ string) bool { return strings.HasPrefix(ref, core.RefsIncoming) })
	return want
}

func (f *fixture) head(t *testing.T, gitDir string) string {
	t.Helper()
	out, err := f.r.Run(t.Context(), git.Cmd{GitDir: gitDir, Args: []string{"symbolic-ref", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestUpdateMakesAClonableCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if d.Name() != "disk" {
		t.Errorf("Name() = %q, want disk", d.Name())
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(root, "example.com", "me", "proj.git")
	if got, want := f.refs(t, dest, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("destination refs = %v, want %v", got, want)
	}
	if got := f.refs(t, dest, core.RefsIncoming); len(got) != 0 {
		t.Errorf("destination has staging refs %v", got)
	}
	if _, ok := f.refs(t, dest, "")[archivedFeature]; !ok {
		t.Errorf("destination lacks the archive ref %s", archivedFeature)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, err := f.r.Run(t.Context(), git.Cmd{Args: []string{"clone", "--quiet", "--", dest, clone}}); err != nil {
		t.Fatal(err)
	}
	out, err := f.r.Run(t.Context(), git.Cmd{Dir: clone, Args: []string{"rev-parse", "--abbrev-ref", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "trunk" {
		t.Errorf("the clone checked out %q, want trunk", got)
	}
}

func TestUpdatePrunesADeletedBranchAndKeepsItsArchive(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	v1 := f.refs(t, f.cache, "refs/tags/")["refs/tags/v1"]
	f.src.Git("branch", "--delete", "--force", "feature")
	f.src.Git("tag", "--delete", "v1")
	f.src.Commit("three")
	f.sync(t)
	// The cache archives the deleted tag, as a real one does. The deleted branch's commit is
	// already kept by archivedFeature.
	f.update(t, git.RefUpdate{Ref: core.RefsArchive + "20261205T085959Z/refs/tags/v1", New: v1})

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, filepath.Join(root, f.mustPath(t)), "")
	if want := f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("destination refs = %v, want %v", got, want)
	}
	for _, gone := range []string{"refs/heads/feature", "refs/tags/v1"} {
		if _, ok := got[gone]; ok {
			t.Errorf("destination still has %s", gone)
		}
	}
	if _, ok := got[archivedFeature]; !ok {
		t.Errorf("destination lost the archive ref %s", archivedFeature)
	}
}

func (f *fixture) mustPath(t *testing.T) string {
	t.Helper()
	p, err := f.repo.Path()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUpdateLeavesHEADAloneWithoutADefaultBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	f.repo.DefaultBranch = ""

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got := f.head(t, filepath.Join(root, f.mustPath(t))); got != "refs/heads/trunk" {
		t.Errorf("HEAD = %q, want it left at refs/heads/trunk", got)
	}
}

func TestUpdateWritesSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	if err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	for key, want := range map[string]string{"core.bare": "true", "gc.auto": "0", "maintenance.auto": "false", "fetch.unpackLimit": "1"} {
		out, err := f.r.Run(t.Context(), git.Cmd{GitDir: dest, Args: []string{"config", "--get", key}})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
}

// A default branch the cache doesn't have still becomes HEAD. HEAD names a missing branch
// until it arrives, and a clone succeeds with nothing checked out.
func TestUpdatePointsHEADAtADefaultBranchNotYetInTheCache(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	f.repo.DefaultBranch = "missing"

	if err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(root, f.mustPath(t))
	if got := f.head(t, dest); got != "refs/heads/missing" {
		t.Errorf("HEAD = %q, want refs/heads/missing", got)
	}
	clone := filepath.Join(t.TempDir(), "clone")
	if _, err := f.r.Run(t.Context(), git.Cmd{Args: []string{"clone", "--quiet", "--", dest, clone}}); err != nil {
		t.Fatalf("clone of a copy whose HEAD names a missing branch: %v", err)
	}
}
