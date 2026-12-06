package git_test

import (
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

func TestParseRemoteTemplateAccepts(t *testing.T) {
	t.Parallel()
	for in, scheme := range map[string]string{
		"ssh://nas/volume1/backups/{owner}/{name}.git":  "ssh",
		"SSH://git@nas:2222/{host}/{owner}/{name}.git":  "ssh",
		"nas:backups/{owner}/{name}.git":                "ssh",
		"git@nas:{owner}/{name}":                        "ssh",
		"https://gitea.example.com/{owner}-{name}.git":  "https",
		"http://gitea.lan/backup/{owner}/{name}.git":    "http",
		"file:///srv/backups/{host}/{owner}/{name}.git": "file",
	} {
		tmpl, err := git.ParseRemoteTemplate(in)
		if err != nil {
			t.Errorf("ParseRemoteTemplate(%q): %v", in, err)
			continue
		}
		if tmpl.Scheme() != scheme || tmpl.String() != in {
			t.Errorf("ParseRemoteTemplate(%q) = scheme %q, string %q; want %q, the input", in, tmpl.Scheme(), tmpl.String(), scheme)
		}
		if want := scheme == "ssh" || scheme == "file"; tmpl.CanInit() != want {
			t.Errorf("ParseRemoteTemplate(%q).CanInit() = %v, want %v", in, tmpl.CanInit(), want)
		}
	}
}

func TestParseRemoteTemplateRefuses(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":                                "empty",
		"-oProxyCommand=x:{owner}/{name}": "starts with -",
		"/srv/backups/{owner}/{name}.git": "local path",
		"git://host/{owner}/{name}.git":   "scheme",
		"ssh://nas/backups/{name}.git":    "{owner}",
		"ssh://nas/backups/{owner}.git":   "{name}",
		"ssh://{host}/{owner}/{name}.git": "path",
		"{host}:{owner}/{name}.git":       "path",
		"ssh://nas":                       "no path",
		":{owner}/{name}":                 "no host",
		"ssh://nas/{owner}/{repo}.git":    "{repo}",
		"ssh://nas/{owner}/{name}.git}":   "}",
		"ssh://nas/{owner}/{name.git":     "{name.git",
		"ssh://nas/{owner}/{name}\n.git":  "control character",
	} {
		_, err := git.ParseRemoteTemplate(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseRemoteTemplate(%q) = %v, want an error containing %q", in, err, want)
		}
	}
}

func TestRemoteTemplateExpand(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		tmpl, host, owner, name, want string
	}{
		{"ssh://nas/b/{host}/{owner}/{name}.git", "github.com", "me", "proj", "ssh://nas/b/github.com/me/proj.git"},
		// git percent-decodes a URL's path, so a value is encoded: a list source's nested group
		// stays one folder, and a space or ? stays in the name.
		{"ssh://nas/b/{owner}/{name}.git", "h", "g%2Fsub", "my repo?#", "ssh://nas/b/g%252Fsub/my%20repo%3F%23.git"},
		{"https://gitea/{owner}-{name}.git", "h", "me", "a b", "https://gitea/me-a%20b.git"},
		// git takes a scp-style path as written.
		{"nas:b/{owner}/{name}.git", "h", "g%2Fsub", "my repo", "nas:b/g%2Fsub/my repo.git"},
	} {
		tmpl, err := git.ParseRemoteTemplate(tt.tmpl)
		if err != nil {
			t.Fatal(err)
		}
		got, err := tmpl.Expand(tt.host, tt.owner, tt.name)
		if err != nil || got != tt.want {
			t.Errorf("%q.Expand(%q, %q, %q) = %q, %v; want %q", tt.tmpl, tt.host, tt.owner, tt.name, got, err, tt.want)
		}
	}
}

// Values come from a source, possibly a host's API. None may move the target to another folder
// level, another user's home or an option.
func TestRemoteTemplateExpandRefusesHostileValues(t *testing.T) {
	t.Parallel()
	for _, tmpl := range []string{"ssh://nas/b/{owner}/{name}.git", "nas:{owner}/{name}"} {
		parsed, err := git.ParseRemoteTemplate(tmpl)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"", ".", "..", "a/b", `a\b`, "-x", "--upload-pack=touch", "~root", "a\nb", "a\x00b", "a\x7fb"} {
			if got, err := parsed.Expand("h", "me", name); err == nil {
				t.Errorf("%q.Expand(name %q) = %q, want an error", tmpl, name, got)
			}
		}
	}
}
