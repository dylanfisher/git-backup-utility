package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// e2eToken is the GitHub token in the end-to-end test. No output or file may hold it.
const e2eToken = "ghp_endtoendtokenthatmustneverleak"

// A github source whose credential comes from an environment variable lists its repos from
// the API with the token, and the run fetches them with it from a git host that requires it,
// then backs them up to a local destination. The token is in no output and no file gbu wrote.
func TestRunBacksUpAGitHubSourceWithItsToken(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	up := h.newSource()
	root := t.TempDir()
	up.Git("clone", "--quiet", "--bare", up.Dir, filepath.Join(root, "me", "a.git"))
	gitSrv := gittest.NewServer(t, root, "x-access-token", e2eToken)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+e2eToken || r.URL.Path != "/user/repos" {
			http.Error(w, `{"message": "Bad credentials"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		err := json.NewEncoder(w).Encode([]any{map[string]any{
			"id": 1, "name": "a", "owner": map[string]any{"login": "me"},
			"clone_url": gitSrv.URL + "/me/a.git", "default_branch": "trunk",
		}})
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(api.Close)
	gitURL, err := url.Parse(gitSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.github = githubHosts{api: api.URL, git: gitURL.Host}
	getenv := h.env.Getenv
	h.env.Getenv = func(k string) string {
		if k == "GBU_TEST_GITHUB_TOKEN" {
			return e2eToken
		}
		return getenv(k)
	}
	h.writeFile(h.config, []byte(`{
  "credentials": [{"kind": "env", "name": "gh-token", "variable": "GBU_TEST_GITHUB_TOKEN"}],
  "sources": [{"kind": "github", "name": "gh", "credential": "gh-token", "affiliations": ["owner"], "wikis": false}],
  "destinations": [{"kind": "local", "name": "disk", "path": "`+h.dest+`"}],
}`))

	res := h.gbu("run")

	if res.code != cli.ExitOK {
		t.Fatalf("run: exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	h.assertClonesTrunk(filepath.Join(h.dest, gitURL.Host, "me", "a.git"))
	authorized := false
	for _, req := range gitSrv.Requests() {
		authorized = authorized || req.Authorized
	}
	if !authorized {
		t.Errorf("the git host got no request with the token: %+v", gitSrv.Requests())
	}
	if strings.Contains(res.stdout+res.stderr, e2eToken) {
		t.Errorf("the output holds the token:\n%s\n%s", res.stdout, res.stderr)
	}
	for _, dir := range []string{h.data, h.state, h.dest} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err == nil && strings.Contains(string(b), e2eToken) {
				t.Errorf("%s holds the token", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
