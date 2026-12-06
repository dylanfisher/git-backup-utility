package git_test

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

const pushToken = "gitea_pushtokenthatmustneverleak"

// httpsTarget serves an empty target repo for f.repo over https behind a server that wants
// user "backup" and pushToken, and returns the server and the destination's URL template.
func (f *fixture) httpsTarget(t *testing.T) (*gittest.Server, git.RemoteTemplate, string) {
	t.Helper()
	root := t.TempDir()
	target := filepath.Join(root, "me", "proj.git")
	f.newTarget(t, target)
	srv := gittest.NewTLSServer(t, root, "backup", pushToken)
	tmpl, err := git.ParseRemoteTemplate(srv.URL + "/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	return srv, tmpl, target
}

// An https target that needs a login gets the credential the destination names, for reading
// its refs and for every push, and the pushed refs land. Without one, the update fails and no
// error holds the token.
func TestUpdatePushesOverHTTPSWithTheCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	srv, tmpl, target := f.httpsTarget(t)
	r := srv.TrustingRunner(t)
	creds := core.NewCredentials(map[string]core.CredentialSource{"gitea": coretest.NewCredential(pushToken)})

	err := gitdest.New("nas", tmpl, false, core.Auth{}, nil, r, f.clk).Update(t.Context(), f.repo, f.cache)
	if err == nil {
		t.Fatal("Update without a credential succeeded, want the server's refusal")
	}
	if strings.Contains(err.Error(), pushToken) {
		t.Errorf("error holds the token: %v", err)
	}

	d := gitdest.New("nas", tmpl, false, core.Auth{Credential: "gitea", Username: "backup"}, creds, r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
	pushed := false
	for _, req := range srv.Requests() {
		pushed = pushed || req.Authorized && strings.Contains(req.URI, "git-receive-pack")
	}
	if !pushed {
		t.Errorf("no authorized push reached the server: %+v", srv.Requests())
	}
}

// A credential that can't be resolved fails the update with its name, before any request.
func TestUpdateFailsOnACredentialItCannotResolve(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	srv, tmpl, _ := f.httpsTarget(t)
	creds := core.NewCredentials(map[string]core.CredentialSource{})

	err := gitdest.New("nas", tmpl, false, core.Auth{Credential: "gitea", Username: "backup"}, creds, srv.TrustingRunner(t), f.clk).
		Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), `no credential is called "gitea"`) {
		t.Errorf("Update = %v, want an error naming the credential", err)
	}
	if reqs := srv.Requests(); len(reqs) > 0 {
		t.Errorf("the server got %d requests", len(reqs))
	}
}
