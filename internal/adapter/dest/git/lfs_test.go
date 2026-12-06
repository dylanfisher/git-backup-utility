package git_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// putLFSObject stores an LFS object in the cache, as git-lfs's fetch does.
func (f *fixture) putLFSObject(t *testing.T) {
	t.Helper()
	dir := filepath.Join(git.LFSObjects(f.cache), "ab", "cd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, gittest.FakeOID), []byte("lfs content"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A cache with LFS objects has them pushed to the target with git lfs push --all, on every
// update, refs unchanged or not; one without gets no git-lfs call.
func TestUpdatePushesLFSObjects(t *testing.T) {
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	fake := gittest.NewFakeLFS(t)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("git-lfs calls without LFS objects = %q, want none", calls)
	}

	f.putLFSObject(t)
	for range 2 {
		if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
			t.Fatal(err)
		}
	}

	push := "push --all -- file://" + target
	if want := []string{push, push}; !slices.Equal(fake.Calls(), want) {
		t.Errorf("git-lfs calls = %q, want %q", fake.Calls(), want)
	}
}

// The LFS push sends the destination's credential to the target's host.
func TestUpdatePushesLFSObjectsWithTheCredential(t *testing.T) {
	f := newFixture(t)
	srv, tmpl, _ := f.httpsTarget(t)
	creds := core.NewCredentials(map[string]core.CredentialSource{"gitea": coretest.NewCredential(pushToken)})
	d := gitdest.New("nas", tmpl, false, core.Auth{Credential: "gitea", Username: "backup"}, creds, srv.TrustingRunner(t), f.clk)
	f.putLFSObject(t)
	fake := gittest.NewFakeLFS(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if want := []string{"push --all -- " + srv.URL + "/me/proj.git", "credential backup"}; !slices.Equal(fake.Calls(), want) {
		t.Errorf("git-lfs calls = %q, want %q", fake.Calls(), want)
	}
}

// A failed LFS push fails the update, after the refs have landed.
func TestUpdateLFSPushFailure(t *testing.T) {
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	f.putLFSObject(t)
	gittest.NewFakeLFS(t).Fail()

	err := d.Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), "LFS") || !strings.Contains(err.Error(), "transfer failed") {
		t.Errorf("Update() = %v, want an LFS error with git-lfs's message", err)
	}
	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
}

// Without git-lfs the update pushes the refs and succeeds: the run has already warned that
// the repo's LFS objects aren't backed up.
func TestUpdateWithoutGitLFS(t *testing.T) {
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	f.putLFSObject(t)
	gittest.HideLFS(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatalf("Update() = %v", err)
	}
	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
}

// The real git-lfs pushes the cache's LFS objects to a file:// target.
func TestUpdatePushesRealLFSObjects(t *testing.T) {
	gittest.RequireLFS(t)
	f := newFixture(t)
	f.src.Git("lfs", "install", "--local")
	if err := os.WriteFile(filepath.Join(f.src.Dir, ".gitattributes"), []byte("*.bin filter=lfs diff=lfs merge=lfs -text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.src.Dir, "a.bin"), []byte("large file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.src.Git("add", ".gitattributes", "a.bin")
	f.src.Git("commit", "--quiet", "--message=add a.bin")
	oid := strings.Fields(f.src.Git("lfs", "ls-files", "--long"))[0]
	f.sync(t)
	if err := f.r.LFSFetchAll(t.Context(), f.cache, "file://"+f.src.Dir); err != nil {
		t.Fatal(err)
	}
	d, target := f.dest(t, false)
	f.newTarget(t, target)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(git.LFSObjects(target), oid[0:2], oid[2:4], oid)); err != nil {
		t.Errorf("LFS object at the target: %v", err)
	}
}
