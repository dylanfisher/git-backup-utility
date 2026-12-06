package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// commitAttributes commits .gitattributes holding content on repo's current branch.
func commitAttributes(t *testing.T, repo *gittest.Repo, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo.Dir, ".gitattributes"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.Git("add", ".gitattributes")
	repo.Git("commit", "--quiet", "--message=attributes")
}

const lfsAttributes = "*.txt text\n*.psd filter=lfs diff=lfs merge=lfs -text\n"

func TestUsesLFS(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	for _, tc := range []struct {
		name  string
		setup func(repo *gittest.Repo)
		want  bool
	}{
		{"no refs", func(*gittest.Repo) {}, false},
		{"no attributes", func(repo *gittest.Repo) { repo.Commit("one") }, false},
		{"attributes without lfs", func(repo *gittest.Repo) { commitAttributes(t, repo, "*.txt text\n") }, false},
		{"lfs in a comment", func(repo *gittest.Repo) { commitAttributes(t, repo, "# *.psd filter=lfs\n") }, false},
		{"lfs on the default branch", func(repo *gittest.Repo) { commitAttributes(t, repo, lfsAttributes) }, true},
		{"lfs on another branch only", func(repo *gittest.Repo) {
			repo.Commit("one")
			repo.Git("switch", "--quiet", "--create", "assets")
			commitAttributes(t, repo, lfsAttributes)
			repo.Git("switch", "--quiet", "main")
		}, true},
		{"lfs on an annotated tag only", func(repo *gittest.Repo) {
			repo.Commit("one")
			repo.Git("switch", "--quiet", "--create", "assets")
			commitAttributes(t, repo, lfsAttributes)
			repo.Git("tag", "--annotate", "--message=v1", "v1")
			repo.Git("switch", "--quiet", "main")
			repo.Git("branch", "--delete", "--force", "assets")
		}, true},
		{"a tag of a blob", func(repo *gittest.Repo) {
			repo.Commit("one")
			if err := os.WriteFile(filepath.Join(repo.Dir, "f"), []byte("filter=lfs\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			repo.Git("tag", "blob", repo.Git("hash-object", "-w", "f"))
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := gittest.NewRepo(t, r)
			tc.setup(repo)
			got, err := r.UsesLFS(t.Context(), filepath.Join(repo.Dir, ".git"))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("UsesLFS() = %v, want %v", got, tc.want)
			}
		})
	}
}

// Without git-lfs, an LFS call fails with ErrNoLFS, so a caller can tell a missing install
// from a failed transfer.
func TestLFSWithoutGitLFS(t *testing.T) {
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	repo.Commit("one")
	gitDir := filepath.Join(repo.Dir, ".git")
	gittest.HideLFS(t)

	if err := r.LFSFetchAll(t.Context(), gitDir, "https://example.com/me/a.git"); !errors.Is(err, git.ErrNoLFS) {
		t.Errorf("LFSFetchAll() = %v, want ErrNoLFS", err)
	}
	if err := r.LFSPushAll(t.Context(), gitDir, "https://example.com/me/a.git"); !errors.Is(err, git.ErrNoLFS) {
		t.Errorf("LFSPushAll() = %v, want ErrNoLFS", err)
	}
}

// Fetch and push pass --all and the remote, and the credential WithCredential scopes to the
// remote's host reaches git-lfs, which asks git for it.
func TestLFSFetchAndPushAll(t *testing.T) {
	r := gittest.Runner(t)
	srv := gittest.NewServer(t, t.TempDir(), "user", "pass")
	repo := gittest.NewRepo(t, r)
	repo.Commit("one")
	gitDir := filepath.Join(repo.Dir, ".git")
	authed, err := r.WithCredential(git.Credential{URL: srv.URL, Username: "user", Password: "pass"})
	if err != nil {
		t.Fatal(err)
	}
	fake := gittest.NewFakeLFS(t)

	remote := srv.URL + "/me/a.git"
	if err := authed.LFSFetchAll(t.Context(), gitDir, remote); err != nil {
		t.Fatalf("LFSFetchAll() = %v", err)
	}
	if err := authed.LFSPushAll(t.Context(), gitDir, remote); err != nil {
		t.Fatalf("LFSPushAll() = %v", err)
	}
	if err := r.LFSPushAll(t.Context(), gitDir, remote); err != nil {
		t.Fatalf("LFSPushAll() without a credential = %v", err)
	}
	calls := fake.Calls()
	want := []string{
		"fetch --all -- " + remote, "credential user",
		"push --all -- " + remote, "credential user",
		"push --all -- " + remote, "credential no credential",
	}
	if !slices.Equal(calls, want) {
		t.Errorf("git-lfs calls = %q, want %q", calls, want)
	}
	if _, err := os.Stat(filepath.Join(gitDir, "lfs", "objects", "ab", "cd", gittest.FakeOID)); err != nil {
		t.Errorf("fetched object: %v", err)
	}
}

// A failed transfer is an error, and not ErrNoLFS.
func TestLFSFetchFailure(t *testing.T) {
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	repo.Commit("one")
	fake := gittest.NewFakeLFS(t)
	fake.Fail()

	err := r.LFSFetchAll(t.Context(), filepath.Join(repo.Dir, ".git"), "https://example.com/me/a.git")
	if err == nil || errors.Is(err, git.ErrNoLFS) {
		t.Errorf("LFSFetchAll() = %v, want a transfer error", err)
	}
}

func TestLFSRefusesOptionRemote(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	if err := r.LFSFetchAll(t.Context(), t.TempDir(), "--upload-pack=x"); err == nil {
		t.Error("LFSFetchAll() with a remote starting with - succeeded")
	}
}

// The LFS endpoint gbu pins for a remote is the one git-lfs derives from it when no config
// names one: <url>.git/info/lfs over http(s), and git:// read as https. An ssh, scp-style or
// file:// remote is its own endpoint, and a local path becomes a file:// URL.
func TestLFSEndpoint(t *testing.T) {
	t.Parallel()
	for remote, want := range map[string]string{
		"https://github.com/me/a.git":  "https://github.com/me/a.git/info/lfs",
		"https://github.com/me/a":      "https://github.com/me/a.git/info/lfs",
		"https://github.com/me/a.git/": "https://github.com/me/a.git/info/lfs",
		"http://127.0.0.1:8080/me/a":   "http://127.0.0.1:8080/me/a.git/info/lfs",
		"git://host/me/a.git":          "https://host/me/a.git/info/lfs",
		"ssh://git@host:2222/me/a.git": "ssh://git@host:2222/me/a.git",
		"git@github.com:me/a.git":      "git@github.com:me/a.git",
		"file:///srv/git/a.git":        "file:///srv/git/a.git",
		"/srv/git/my repo.git":         "file:///srv/git/my%20repo.git",
	} {
		if got := git.LFSEndpoint(remote); got != want {
			t.Errorf("LFSEndpoint(%q) = %q, want %q", remote, got, want)
		}
	}
}

// Each call pins the LFS endpoint to the remote's, under every key git-lfs reads it from,
// so a repo's .lfsconfig can't send objects or a credential elsewhere. A fetch also empties
// the include and exclude lists and turns off skipping download errors; a push allows an
// incomplete push.
func TestLFSPinsItsSettings(t *testing.T) {
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	repo.Commit("one")
	gitDir := filepath.Join(repo.Dir, ".git")
	fake := gittest.NewFakeLFS(t)
	remote := "https://example.com/me/a"
	endpoint := "https://example.com/me/a.git/info/lfs"

	if err := r.LFSFetchAll(t.Context(), gitDir, remote); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"lfs.url " + endpoint,
		"remote." + remote + ".lfsurl " + endpoint,
		"lfs.fetchinclude ",
		"lfs.fetchexclude ",
		"lfs.skipdownloaderrors false",
	}
	if got := fake.Config(); !sameSet(got, want) {
		t.Errorf("fetch config = %q, want %q", got, want)
	}

	if err := r.LFSPushAll(t.Context(), gitDir, remote); err != nil {
		t.Fatal(err)
	}
	want = []string{
		"lfs.url " + endpoint,
		"lfs.pushurl " + endpoint,
		"remote." + remote + ".lfsurl " + endpoint,
		"remote." + remote + ".lfspushurl " + endpoint,
		"lfs.allowincompletepush true",
	}
	if got := fake.Config(); !sameSet(got, want) {
		t.Errorf("push config = %q, want %q", got, want)
	}
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// UsesLFS treats a .gitattributes over 1 MiB as setting nothing, as git itself ignores huge
// attribute files, and doesn't read it.
func TestUsesLFSSkipsAHugeAttributesFile(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)
	commitAttributes(t, repo, strings.Repeat("# padding\n", 110_000)+lfsAttributes)

	got, err := r.UsesLFS(t.Context(), filepath.Join(repo.Dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Error("UsesLFS() = true for a .gitattributes over 1 MiB, want false")
	}
}
