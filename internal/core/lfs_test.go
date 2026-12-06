package core_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// useLFS commits a .gitattributes that stores *.bin with Git LFS to the upstream's main.
func (f *fixture) useLFS() {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.up.Dir, ".gitattributes"), []byte("*.bin filter=lfs diff=lfs merge=lfs -text\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.up.Git("add", ".gitattributes")
	f.up.Git("commit", "--quiet", "--message=track bin files with lfs")
}

// Without git-lfs, a repo that uses LFS is backed up without its LFS objects, and the run says
// so in one WARN line for the repo; it doesn't fail.
func TestRunWarnsOnceWhenGitLFSIsMissing(t *testing.T) {
	f := newFixture(t)
	f.useLFS()
	other := gittest.NewRepo(t, f.git)
	other.Commit("one")
	plain := core.Repo{Host: "example.com", Owner: "o", Name: "plain", CloneURL: other.Dir}
	gittest.HideLFS(t)
	var log bytes.Buffer
	opts := f.options(coretest.NewSource("src", f.repo(), plain))
	opts.Log = slog.New(slog.NewTextHandler(&log, nil))

	s := f.runWith(opts)

	if s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}
	var warns []string
	for line := range strings.Lines(log.String()) {
		if strings.Contains(line, "level=WARN") {
			warns = append(warns, line)
		}
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "repo=example.com/o/up.git") || !strings.Contains(warns[0], "git-lfs") {
		t.Errorf("WARN lines = %q, want one naming example.com/o/up.git and git-lfs", warns)
	}
	if got := len(f.dst.Calls()); got != 2 {
		t.Errorf("destination got %d updates, want 2", got)
	}
}

// With git-lfs, a repo that uses LFS has every LFS object fetched into its cache repo from its
// clone URL, before destinations are updated. A repo that doesn't use LFS gets no git-lfs call.
func TestRunFetchesLFSObjects(t *testing.T) {
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	fake := gittest.NewFakeLFS(t)
	f.run()
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("git-lfs calls for a repo without LFS = %q, want none", calls)
	}

	f.useLFS()
	s := f.run()

	if want := []string{"fetch --all -- " + f.up.Dir}; !slices.Equal(fake.Calls(), want) {
		t.Errorf("git-lfs calls = %q, want %q", fake.Calls(), want)
	}
	if _, err := os.Stat(filepath.Join(f.cacheDir(), "lfs", "objects", "ab", "cd", gittest.FakeOID)); err != nil {
		t.Errorf("LFS object in the cache: %v", err)
	}
	if s.Repos[0].Destinations[0].Status != core.StatusOK {
		t.Errorf("destination status = %s, want ok", s.Repos[0].Destinations[0].Status)
	}
}

// git-lfs asks git for the repo's credential, scoped to the clone URL's host.
func TestRunFetchesLFSObjectsWithTheRepoCredential(t *testing.T) {
	f := newFixture(t)
	f.up.Commit("one")
	f.useLFS()
	repo, _ := f.authRepo(core.Auth{Credential: "gh", Username: "user"})
	opts := f.options(coretest.NewSource("src", repo))
	opts.Credentials = core.NewCredentials(map[string]core.CredentialSource{"gh": coretest.NewCredential(authToken)})
	fake := gittest.NewFakeLFS(t)

	if s := f.runWith(opts); s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}

	if want := []string{"fetch --all -- " + repo.CloneURL, "credential user"}; !slices.Equal(fake.Calls(), want) {
		t.Errorf("git-lfs calls = %q, want %q", fake.Calls(), want)
	}
}

// A failed LFS fetch fails the repo, so the run exits non-zero, but the refs it already
// applied still go to destinations: the git history is the larger part of the backup, and an
// LFS server that has lost objects would otherwise hold it back on every run.
func TestRunLFSFetchFailureFailsTheRepoButUpdatesDestinations(t *testing.T) {
	f := newFixture(t)
	f.up.Commit("one")
	f.useLFS()
	fake := gittest.NewFakeLFS(t)
	fake.Fail()

	s := f.runWith(f.options())

	r := s.Repos[0]
	if !s.Failed() || r.Status != core.StatusFailed {
		t.Fatalf("repo status = %s, want failed", r.Status)
	}
	if err := fmt.Sprint(r.Err); !strings.Contains(err, "LFS") || !strings.Contains(err, "transfer failed") {
		t.Errorf("error = %s, want it to name LFS and git-lfs's message", err)
	}
	if r.Destinations[0].Status != core.StatusOK || len(f.dst.Calls()) != 1 {
		t.Errorf("destination status = %s after %d updates, want ok after 1", r.Destinations[0].Status, len(f.dst.Calls()))
	}
	if got := f.refs("refs/heads/")["refs/heads/main"]; got == "" {
		t.Error("cache main is missing after the LFS failure")
	}
}

// The real git-lfs fetches an upstream's LFS objects into the cache, over a file:// URL.
func TestRunFetchesRealLFSObjects(t *testing.T) {
	gittest.RequireLFS(t)
	f := newFixture(t)
	f.up.Git("lfs", "install", "--local")
	f.useLFS()
	if err := os.WriteFile(filepath.Join(f.up.Dir, "a.bin"), []byte("large file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.up.Git("add", "a.bin")
	f.up.Git("commit", "--quiet", "--message=add a.bin")
	oid := strings.Fields(f.up.Git("lfs", "ls-files", "--long"))[0]
	repo := f.repo()
	repo.CloneURL = "file://" + f.up.Dir

	if s := f.runWith(f.options(coretest.NewSource("src", repo))); s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}

	if _, err := os.Stat(filepath.Join(f.cacheDir(), "lfs", "objects", oid[0:2], oid[2:4], oid)); err != nil {
		t.Errorf("LFS object in the cache: %v", err)
	}
}
