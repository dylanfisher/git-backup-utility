package github_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// A repo GitHub lists with has_wiki, whose wiki nobody has written, ends in a run as backed
// up, with its wiki skipped as absent, and the run doesn't fail. The git host is a static
// file server holding the repo for git's dumb HTTP protocol; the wiki's URL answers 404, as
// GitHub's does.
func TestRunSkipsAGitHubWikiWithNoRepository(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	up := gittest.NewRepo(t, r)
	up.Commit("one")
	root := t.TempDir()
	bare := filepath.Join(root, "me", "a.git")
	up.Git("clone", "--quiet", "--bare", up.Dir, bare)
	if _, err := r.Run(t.Context(), git.Cmd{GitDir: bare, Args: []string{"update-server-info"}}); err != nil {
		t.Fatal(err)
	}
	gitSrv := httptest.NewServer(http.FileServer(http.Dir(root)))
	t.Cleanup(gitSrv.Close)
	gitURL, err := url.Parse(gitSrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	s := newSetup(t)
	s.opts.GitHost = gitURL.Host
	s.fake.queue(ok([]any{
		with(apiRepo(1, "me", "a"), "has_wiki", true, "clone_url", gitSrv.URL+"/me/a.git"),
	}, nil))
	dst := coretest.NewDestination("dst")
	dir := t.TempDir()

	sum, err := core.Run(t.Context(), core.RunOptions{
		Git:          r,
		CacheRoot:    filepath.Join(dir, "mirrors"),
		LockPath:     filepath.Join(dir, "run.lock"),
		StatePath:    filepath.Join(dir, "state.json"),
		Sources:      []core.Source{github.New(s.opts)},
		Destinations: []core.Destination{dst},
		Concurrency:  2,
		Clock:        s.clock,
		Log:          slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}

	if sum.Failed() {
		t.Errorf("Failed() = true, want false: %+v", sum.Repos)
	}
	if len(sum.Repos) != 2 {
		t.Fatalf("%d repos, want the repo and its wiki: %+v", len(sum.Repos), sum.Repos)
	}
	if repo := sum.Repos[0]; repo.Status != core.StatusOK || repo.Repo.DefaultBranch != "main" {
		t.Errorf("repo: status %s, default branch %q, err %v; want ok on main", repo.Status, repo.Repo.DefaultBranch, repo.Err)
	}
	if wiki := sum.Repos[1]; wiki.Repo.Name != "a.wiki" || wiki.Status != core.StatusAbsent {
		t.Errorf("wiki %s: status %s, err %v; want absent", wiki.Repo.Name, wiki.Status, wiki.Err)
	}
	if calls := dst.Calls(); len(calls) != 1 || calls[0].Repo.Name != "a" {
		t.Errorf("destination calls = %+v, want only the repo", calls)
	}
}
