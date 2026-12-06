package config

import (
	"errors"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

func mustTemplate(t *testing.T, s string) git.RemoteTemplate {
	t.Helper()
	tmpl, err := git.ParseRemoteTemplate(s)
	if err != nil {
		t.Fatal(err)
	}
	return tmpl
}

// gitDestSrc returns a valid file whose only destination is the git one given as JSON.
func gitDestSrc(dest string) string {
	return "{\n" +
		`  "sources": [{"kind": "list", "name": "s", "repos": ["/r"]}],` + "\n" +
		`  "destinations": [` + dest + `]` + "\n}"
}

func TestParseGitDestination(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		dest string
		url  string
		init bool
	}{
		{`{"kind": "git", "name": "g", "url": "https://gitea.lan/backup/{owner}-{name}.git"}`, "https://gitea.lan/backup/{owner}-{name}.git", false},
		{`{"kind": "git", "name": "g", "url": "ssh://nas/b/{host}/{owner}/{name}.git", "init": true}`, "ssh://nas/b/{host}/{owner}/{name}.git", true},
		{`{"kind": "git", "name": "g", "url": "nas:b/{owner}/{name}.git", "init": true}`, "nas:b/{owner}/{name}.git", true},
		{`{"kind": "git", "name": "g", "url": "file:///srv/{owner}/{name}.git", "init": false}`, "file:///srv/{owner}/{name}.git", false},
	} {
		cfg, err := parse("c.json", []byte(gitDestSrc(tt.dest)), testHome)
		if err != nil {
			t.Errorf("%s: parse: %v", tt.dest, err)
			continue
		}
		got, ok := cfg.Destinations[0].Settings.(GitDestination)
		if !ok || got.URL.String() != tt.url || got.Init != tt.init {
			t.Errorf("%s: settings = %+v, want url %q, init %v", tt.dest, cfg.Destinations[0].Settings, tt.url, tt.init)
		}
	}
}

// An https destination may name a credential for its pushes, with a username that defaults to
// the one GitHub's docs use for a token.
func TestParseGitDestinationCredential(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		dest, credential, username string
	}{
		{`{"kind": "git", "name": "g", "url": "https://gitea.lan/b/{owner}/{name}.git", "credential": "gitea"}`, "gitea", "x-access-token"},
		{`{"kind": "git", "name": "g", "url": "https://gitea.lan/b/{owner}/{name}.git", "credential": "gitea", "username": "backup"}`, "gitea", "backup"},
		{`{"kind": "git", "name": "g", "url": "https://gitea.lan/b/{owner}/{name}.git"}`, "", "x-access-token"},
	} {
		cfg, err := parse("c.json", []byte(gitDestSrc(tt.dest)), testHome)
		if err != nil {
			t.Errorf("%s: parse: %v", tt.dest, err)
			continue
		}
		got, ok := cfg.Destinations[0].Settings.(GitDestination)
		if !ok || got.Credential != tt.credential || got.Username != tt.username {
			t.Errorf("%s: settings = %+v, want credential %q, username %q", tt.dest, cfg.Destinations[0].Settings, tt.credential, tt.username)
		}
	}
}

func TestParseGitDestinationErrors(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ dest, want string }{
		{`{"kind": "git", "name": "g"}`, `missing required key "url"`},
		{`{"kind": "git", "name": "g", "url": "ssh://nas/{name}.git"}`, "needs {owner}"},
		{`{"kind": "git", "name": "g", "url": "ssh://{host}/{owner}/{name}.git"}`, "only in the path"},
		{`{"kind": "git", "name": "g", "url": "/srv/{owner}/{name}.git"}`, "file:// URL"},
		{`{"kind": "git", "name": "g", "url": "-oProxyCommand=x:{owner}/{name}"}`, "starts with -"},
		{`{"kind": "git", "name": "g", "url": "ssh://nas/{owner}/{name}", "init": "yes"}`, "init: want true or false, got a string"},
		{`{"kind": "git", "name": "g", "url": "https://h/{owner}/{name}", "init": true}`, `"init" needs an ssh:// or host:path url`},
		{`{"kind": "git", "name": "g", "url": "http://h/{owner}/{name}"}`, "the scheme must be one of ssh, https, file"},
		{`{"kind": "git", "name": "g", "url": "ssh://nas/{owner}/{name}", "credential": "c"}`, `"credential" needs an https:// url`},
		{`{"kind": "git", "name": "g", "url": "https://h/{owner}/{name}", "credential": ""}`, "credential"},
	} {
		_, err := parse("c.json", []byte(gitDestSrc(tt.dest)), testHome)
		var errs Errors
		if !errors.As(err, &errs) || len(errs) != 1 || !strings.Contains(errs[0].Error(), tt.want) {
			t.Errorf("%s: parse error = %v, want one problem containing %q", tt.dest, err, tt.want)
		}
	}
}
