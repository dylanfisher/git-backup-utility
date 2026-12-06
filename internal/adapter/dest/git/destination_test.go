package git_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

const archivedFeature = core.RefsArchive + "20260101T000000Z/refs/heads/feature"

// fixture is a source repo, a cache repo filled from it the way the cache fills one, and a
// folder of targets reached by file:// URLs.
type fixture struct {
	r     *git.Runner
	clk   *clocktest.Clock
	src   *gittest.Repo
	cache string
	root  string
	repo  core.Repo
}

// newFixture builds a cache whose default branch is trunk, with a branch, a light tag, an
// annotated tag and one archive ref, and leaves its staging refs in place, as a destination
// must never copy them.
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
		src: src, cache: filepath.Join(t.TempDir(), "cache.git"), root: t.TempDir(),
		repo: core.Repo{Host: "example.com", Owner: "me", Name: "proj", DefaultBranch: "trunk"},
	}
	if err := r.Init(t.Context(), f.cache, git.InitOptions{RefFormat: "files", Config: []git.Setting{{Key: "gc.auto", Value: "0"}}}); err != nil {
		t.Fatal(err)
	}
	f.sync(t)
	f.update(t, git.RefUpdate{Ref: archivedFeature, New: one})
	return f
}

// sync makes the cache's live refs match the source through staging, archiving nothing, as a
// cache that was lost and rebuilt in between would not.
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

// wantRefs returns the refs a target should hold: every cache ref except staging.
func (f *fixture) wantRefs(t *testing.T) map[string]string {
	t.Helper()
	want := f.refs(t, f.cache, "")
	maps.DeleteFunc(want, func(ref, _ string) bool { return strings.HasPrefix(ref, core.RefsIncoming) })
	return want
}

// dest returns a destination pushing to <root>/{host}/{owner}/{name}.git, and that target's
// path for f.repo.
func (f *fixture) dest(t *testing.T, init bool) (*gitdest.Destination, string) {
	t.Helper()
	tmpl, err := git.ParseRemoteTemplate("file://" + f.root + "/{host}/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	return gitdest.New("nas", tmpl, init, core.Auth{}, nil, f.r, f.clk), filepath.Join(f.root, "example.com", "me", "proj.git")
}

// newTarget creates an empty bare repo at path, as a person would before the first run.
func (f *fixture) newTarget(t *testing.T, path string) {
	t.Helper()
	if err := f.r.Init(t.Context(), path, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestUpdatePushesEveryRefButStaging(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	if d.Name() != "nas" {
		t.Errorf("Name() = %q, want nas", d.Name())
	}
	if len(f.refs(t, f.cache, core.RefsIncoming)) == 0 {
		t.Fatal("the fixture's cache has no staging refs to leave behind")
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, target, "")
	if want := f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
	if _, ok := got[archivedFeature]; !ok {
		t.Errorf("target lacks the archive ref %s", archivedFeature)
	}
}

func TestUpdatePrunesADeletedBranchAndKeepsItsArchive(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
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

	got := f.refs(t, target, "")
	if want := f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
	for _, gone := range []string{"refs/heads/feature", "refs/tags/v1"} {
		if _, ok := got[gone]; ok {
			t.Errorf("target still has %s", gone)
		}
	}
}

func TestUpdateFailsClearlyForAMissingTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, false)

	err := d.Update(t.Context(), f.repo, f.cache)

	for _, want := range []string{"git destination nas", "file://" + target, "must already exist", `"init"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Update = %v, want an error containing %q", err, want)
		}
	}
	if _, serr := os.Stat(target); serr == nil {
		t.Errorf("Update without init created %s", target)
	}
}

func TestUpdateWithInitCreatesTheTargetAndPointsHEAD(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
	if got := head(t, f.r, target); got != "refs/heads/trunk" {
		t.Errorf("target HEAD = %q, want refs/heads/trunk", got)
	}
}

// The init over ssh goes through the user's ssh command, here a stand-in that runs the remote
// command locally. A name with quotes and spaces reaches the remote shell only as an argument
// git quotes.
func TestUpdateWithInitOverSSH(t *testing.T) {
	f := newFixture(t)
	useFakeSSH(t)
	tmpl, err := git.ParseRemoteTemplate("ssh://nas" + f.root + "/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Name = `it's "a" $(repo)`

	if err := gitdest.New("nas", tmpl, true, core.Auth{}, nil, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(f.root, "me", f.repo.Name+".git")
	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
}

// useFakeSSH makes git's ssh a stand-in that runs the remote command locally. It sets the
// environment, so its test can't run in parallel.
func useFakeSSH(t *testing.T) {
	t.Helper()
	fake := filepath.Join(t.TempDir(), "ssh")
	script := "#!/bin/sh\n# Runs the last argument, the remote command, here instead of on a host.\nfor last; do :; done\nexec sh -c \"$last\"\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", fake)
	t.Setenv("GIT_SSH_VARIANT", "simple")
}

func head(t *testing.T, r *git.Runner, gitDir string) string {
	t.Helper()
	out, err := r.Run(t.Context(), git.Cmd{GitDir: gitDir, Args: []string{"symbolic-ref", "HEAD"}})
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestUpdateRefusesTwoReposWithOneTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tmpl, err := git.ParseRemoteTemplate("file://" + f.root + "/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	d := gitdest.New("nas", tmpl, true, core.Auth{}, nil, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	other := f.repo
	other.Host = "gitlab.com"

	err = d.Update(t.Context(), other, f.cache)

	if err == nil || !strings.Contains(err.Error(), "{host}") {
		t.Errorf("Update of a second repo with the same target = %v, want an error suggesting {host}", err)
	}
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Errorf("a second Update of the first repo: %v", err)
	}
}

// A renamed repo: Rename touches neither target and names the old one, without userinfo, and
// the next Update pushes to the new target.
func TestRenamedRepoPushesToTheNewTargetAndReportsTheOld(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, oldTarget := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := f.refs(t, oldTarget, "")
	renamed := f.repo
	renamed.Name = "renamed"
	newTarget := filepath.Join(f.root, "example.com", "me", "renamed.git")

	left, err := d.Rename(t.Context(), f.repo, renamed)

	if err != nil || left != "file://"+oldTarget {
		t.Fatalf("Rename = %q, %v; want the old target file://%s", left, err, oldTarget)
	}
	if _, err := os.Stat(newTarget); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename made the new target: %v", err)
	}
	f.src.Commit("three")
	f.sync(t)
	if err := d.Update(t.Context(), renamed, f.cache); err != nil {
		t.Fatal(err)
	}
	if got, want := f.refs(t, newTarget, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("new target refs = %v, want %v", got, want)
	}
	if got := f.refs(t, oldTarget, ""); !maps.Equal(got, before) {
		t.Errorf("old target refs = %v, want them left at %v", got, before)
	}
}

func TestRenameWithTheSameTargetLeavesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tmpl, err := git.ParseRemoteTemplate("ssh://me:secret@nas/backups/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	d := gitdest.New("nas", tmpl, false, core.Auth{}, nil, f.r, f.clk)
	moved := f.repo
	moved.Host = "other.example" // the template has no {host}, so the target stays

	left, err := d.Rename(t.Context(), f.repo, moved)

	if left != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename = %q, %v; want no note and fs.ErrNotExist", left, err)
	}
}

// An old name the template can't take never had a target, so there is nothing to leave.
func TestRenameFromANameWithNoTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, _ := f.dest(t, false)
	from := f.repo
	from.Name = "-bad"

	left, err := d.Rename(t.Context(), from, f.repo)

	if left != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Rename = %q, %v; want no note and fs.ErrNotExist", left, err)
	}
}

// The old target's password never reaches the run summary.
func TestRenameLeavesNoUserinfoInTheNote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	tmpl, err := git.ParseRemoteTemplate("https://me:secret@git.example/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	d := gitdest.New("nas", tmpl, false, core.Auth{}, nil, f.r, f.clk)
	renamed := f.repo
	renamed.Name = "renamed"

	left, err := d.Rename(t.Context(), f.repo, renamed)

	if err != nil || left != "https://git.example/me/proj.git" {
		t.Errorf("Rename = %q, %v; want https://git.example/me/proj.git", left, err)
	}
}
