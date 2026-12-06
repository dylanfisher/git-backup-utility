package core_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

const authToken = "ghp_coreauthtestvaluethatmustnotleak"

// authRepo serves f.up behind a server that wants user and authToken, and returns the repo as a
// source lists it with auth naming the credential "gh", and the server.
func (f *fixture) authRepo(auth core.Auth) (core.Repo, *gittest.Server) {
	f.t.Helper()
	root := f.t.TempDir()
	f.up.Git("clone", "--quiet", "--bare", f.up.Dir, filepath.Join(root, "o", "up.git"))
	srv := gittest.NewServer(f.t, root, "user", authToken)
	repo := f.repo()
	repo.CloneURL = srv.URL + "/o/up.git"
	repo.Auth = auth
	return repo, srv
}

// A repo whose Auth names a credential is fetched with that credential's value and the
// username it names, its default branch read from the server too.
func TestRunFetchesWithTheRepoCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	want := f.up.Commit("one")
	repo, _ := f.authRepo(core.Auth{Credential: "gh", Username: "user"})
	opts := f.options(coretest.NewSource("src", repo))
	opts.Credentials = core.NewCredentials(map[string]core.CredentialSource{"gh": coretest.NewCredential(authToken)})

	s := f.runWith(opts)

	if s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}
	if got := f.refs("refs/heads/")["refs/heads/main"]; got != want {
		t.Errorf("cache main = %q, want %s", got, want)
	}
	if got := s.Repos[0].Repo.DefaultBranch; got != "main" {
		t.Errorf("default branch = %q, want main", got)
	}
}

// A repo whose credential can't be had fails on its own, naming the credential, and the server
// gets no request. So does one with no resolver in the options, one whose clone URL isn't
// http(s), which has no host for git to scope the credential to, and one on plain http to
// another machine, which would carry the secret unencrypted.
func TestRunFailsARepoWhoseCredentialCannotBeUsed(t *testing.T) {
	t.Parallel()
	broken := coretest.NewCredential(authToken)
	broken.Fail(errors.New("boom"))
	creds := core.NewCredentials(map[string]core.CredentialSource{"gh": broken})
	good := core.NewCredentials(map[string]core.CredentialSource{"gh": coretest.NewCredential(authToken)})
	tests := []struct {
		name  string
		creds *core.Credentials
		// cloneURL replaces the server's URL: "local" for the upstream's path, "remote" for
		// plain http to an address off this machine.
		cloneURL string
		want     string
	}{
		{"credential fails", creds, "", `credential "gh": boom`},
		{"no such credential", creds, "", `no credential is called "nope"`},
		{"no resolver", nil, "", `credential "gh"`},
		{"local clone URL", good, "local", "isn't https"},
		{"plain http off this machine", good, "remote", "isn't https"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			f.up.Commit("one")
			auth := core.Auth{Credential: "gh", Username: "user"}
			if tt.name == "no such credential" {
				auth.Credential = "nope"
			}
			repo, srv := f.authRepo(auth)
			switch tt.cloneURL {
			case "local":
				repo.CloneURL = f.up.Dir
			case "remote":
				repo.CloneURL = "http://192.0.2.1/o/up.git" // TEST-NET-1: nothing answers
			}
			opts := f.options(coretest.NewSource("src", repo))
			opts.Credentials = tt.creds

			s := f.runWith(opts)

			if !s.Failed() || s.Repos[0].Status != core.StatusFailed {
				t.Fatalf("repo status %s, want failed", s.Repos[0].Status)
			}
			if err := fmt.Sprint(s.Repos[0].Err); !strings.Contains(err, tt.want) || strings.Contains(err, authToken) {
				t.Errorf("error = %s, want it to say %q and hold no token", err, tt.want)
			}
			if reqs := srv.Requests(); len(reqs) > 0 {
				t.Errorf("the server got %d requests", len(reqs))
			}
		})
	}
}
