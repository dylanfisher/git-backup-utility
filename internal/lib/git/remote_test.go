package git_test

import (
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// The rule is git's (git-clone(1), "GIT URLS"): scp-style needs a colon with no slash before
// the first one; a local path is what is neither that nor a URL.
func TestRemoteKind(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		remote   string
		url, scp bool
	}{
		{"https://example.com/o/r.git", true, false},
		{"ssh://git@host:2222/o/r.git", true, false},
		{"file:///srv/r.git", true, false},
		{"git+ssh://host/r", true, false},
		{"git@github.com:o/r.git", false, true},
		{"host:r", false, true},
		{"host:/srv/r", false, true},
		// git reads a leading colon as scp-style with an empty host, and runs ssh with ''.
		{":r", false, true},
		// Not a scheme git accepts, so git reads it as host "a_b" and path "//x".
		{"a_b://x", false, true},
		{"/srv/r.git", false, false},
		{"/srv/a:b", false, false},
		{"/a://b", false, false},
		{"./foo:bar", false, false},
		{"~/code/r", false, false},
		{"r", false, false},
	} {
		if got := git.IsURL(tt.remote); got != tt.url {
			t.Errorf("IsURL(%q) = %v, want %v", tt.remote, got, tt.url)
		}
		if got := git.IsSCP(tt.remote); got != tt.scp {
			t.Errorf("IsSCP(%q) = %v, want %v", tt.remote, got, tt.scp)
		}
	}
}

func TestSCPHost(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"git@github.com:o/r.git": "github.com",
		"host:r":                 "host",
		"a@b@host:r":             "host",
		":r":                     "",
		"me@:r":                  "",
		"https://host/r":         "",
		"/srv/a:b":               "",
	} {
		if got := git.SCPHost(in); got != want {
			t.Errorf("SCPHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithoutUserinfo(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://me:pa/ss@example.com/o/r.git": "https://example.com/o/r.git",
		"https://example.com/o/r.git":          "https://example.com/o/r.git",
		"git@example.com:o/r.git":              "example.com:o/r.git",
		"user@host:../x":                       "host:../x",
		"/srv/git/o/r.git":                     "/srv/git/o/r.git",
		"/srv/a@b/r.git":                       "/srv/a@b/r.git",
	} {
		if got := git.WithoutUserinfo(in); got != want {
			t.Errorf("WithoutUserinfo(%q) = %q, want %q", in, got, want)
		}
	}
}
