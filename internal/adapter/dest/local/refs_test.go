package local_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// liveRefs returns the branches and tags of the repo at gitDir.
func (f *fixture) liveRefs(t *testing.T, gitDir string) map[string]string {
	t.Helper()
	live := f.refs(t, gitDir, "refs/heads/")
	maps.Copy(live, f.refs(t, gitDir, "refs/tags/"))
	return live
}

// archivesOf returns the archive refs at gitDir that keep ref at the object oid.
func (f *fixture) archivesOf(t *testing.T, gitDir, ref, oid string) []string {
	t.Helper()
	var found []string
	for name, obj := range f.refs(t, gitDir, core.RefsArchive) {
		_, orig, _ := strings.Cut(strings.TrimPrefix(name, core.RefsArchive), "/")
		if orig == ref && obj == oid {
			found = append(found, name)
		}
	}
	return found
}

// A branch that becomes a directory upstream, or the reverse, can't be deleted and created in
// one ref transaction; the update must still bring the copy in line with the cache.
func TestUpdateFollowsABranchRenamedAcrossADirectory(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ from, to string }{
		"branch to directory": {from: "nest", to: "nest/b"},
		"directory to branch": {from: "nest/b", to: "nest"},
		"tag to directory":    {from: "refs/tags/rel", to: "refs/tags/rel/1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			if strings.HasPrefix(tc.from, "refs/tags/") {
				f.src.Git("tag", strings.TrimPrefix(tc.from, "refs/tags/"))
			} else {
				f.src.Git("branch", tc.from)
			}
			f.sync(t)
			root := t.TempDir()
			d := local.New("disk", root, f.r, f.clk)
			if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.from, "refs/tags/") {
				f.src.Git("tag", "--delete", strings.TrimPrefix(tc.from, "refs/tags/"))
				f.src.Git("tag", strings.TrimPrefix(tc.to, "refs/tags/"))
			} else {
				f.src.Git("branch", "--move", tc.from, tc.to)
			}
			f.sync(t)

			if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
				t.Fatal(err)
			}

			dest := filepath.Join(root, f.mustPath(t))
			if got, want := f.liveRefs(t, dest), f.liveRefs(t, f.cache); !maps.Equal(got, want) {
				t.Errorf("destination branches and tags = %v, want %v", got, want)
			}
			if got := f.refs(t, dest, core.RefsIncoming); len(got) != 0 {
				t.Errorf("destination has staging refs %v", got)
			}
		})
	}
}

// When the cache is lost while upstream rewrites history, the rebuilt cache has no archive of
// the old commits, and the destination's copy is the only one left. The update must archive
// what it would otherwise drop.
func TestUpdateArchivesWhatARebuiltCacheNeverSaw(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		ref     string
		rewrite []string
	}{
		"force-pushed branch": {ref: "refs/heads/trunk", rewrite: []string{"reset", "--hard", "HEAD~1"}},
		"deleted branch":      {ref: "refs/heads/topic", rewrite: []string{"branch", "--delete", "--force", "topic"}},
		"moved tag":           {ref: "refs/tags/v1", rewrite: []string{"tag", "--force", "v1", "trunk"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.src.Git("switch", "--quiet", "--create", "topic")
			f.src.Commit("side")
			f.src.Git("switch", "--quiet", "trunk")
			f.sync(t)
			root := t.TempDir()
			d := local.New("disk", root, f.r, f.clk)
			if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(root, f.mustPath(t))
			old := f.refs(t, dest, "")[tc.ref]

			if err := os.RemoveAll(f.cache); err != nil {
				t.Fatal(err)
			}
			f.src.Git(tc.rewrite...)
			if tc.ref == "refs/heads/trunk" {
				f.src.Commit("rewritten")
			}
			if err := f.r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files"}); err != nil {
				t.Fatal(err)
			}
			f.sync(t)

			if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
				t.Fatal(err)
			}

			if got, want := f.liveRefs(t, dest), f.liveRefs(t, f.cache); !maps.Equal(got, want) {
				t.Errorf("destination branches and tags = %v, want %v", got, want)
			}
			want := core.RefsArchive + "20261205T090000Z/" + tc.ref
			if got := f.archivesOf(t, dest, tc.ref, old); len(got) != 1 || got[0] != want {
				t.Errorf("archive refs keeping %s at %s = %v, want [%s]", tc.ref, old, got, want)
			}
			if _, ok := f.refs(t, dest, "")[archivedFeature]; !ok {
				t.Errorf("destination lost the archive ref %s", archivedFeature)
			}
		})
	}
}

// The cache's own archive ref, fetched first, already keeps the old commit, so the destination
// adds none of its own.
func TestUpdateAddsNoArchiveTheCacheSupplied(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	old := f.refs(t, dest, "")["refs/heads/trunk"]
	f.src.Git("reset", "--hard", "HEAD~1")
	f.src.Commit("rewritten")
	f.sync(t)
	fromCache := core.RefsArchive + "20261205T085959Z/refs/heads/trunk"
	f.update(t, git.RefUpdate{Ref: fromCache, New: old, MustNotExist: true})

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got := f.archivesOf(t, dest, "refs/heads/trunk", old); len(got) != 1 || got[0] != fromCache {
		t.Errorf("archive refs keeping trunk at %s = %v, want only [%s]", old, got, fromCache)
	}
	if got, want := f.refs(t, dest, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("destination refs = %v, want %v", got, want)
	}
}
