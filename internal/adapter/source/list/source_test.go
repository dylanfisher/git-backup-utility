package list_test

import (
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/list"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestListNamesEachEntry(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		entry, host, owner, name string
	}{
		{"https://github.com/me/a.git", "github.com", "me", "a"},
		{"https://github.com/me/a", "github.com", "me", "a"},
		{"https://github.com/me/a/", "github.com", "me", "a"},
		{"https://github.com/me/a.git/", "github.com", "me", "a"},
		{"https://GitHub.COM/Me/A.git", "github.com", "Me", "A"},
		{"https://user:secret@github.com/me/a.git", "github.com", "me", "a"},
		{"https://host/me/a.git?ref=x#frag", "host", "me", "a"},
		{"ssh://git@host:2222/me/a.git", "host:2222", "me", "a"},
		{"ssh://host/~me/a.git", "host", "~me", "a"},
		{"https://[::1]:8443/me/a.git", "[::1]:8443", "me", "a"},
		{"git@github.com:me/a.git", "github.com", "me", "a"},
		{"git@Host:/srv/git/a.git", "host", "srv%2Fgit", "a"},
		{`host:a\b/c`, "host", "a%5Cb", "c"},
		{"https://gitlab.com/g/sub/proj.git", "gitlab.com", "g%2Fsub", "proj"},
		{"https://host/a.git", "host", "_", "a"},
		{"https://host//me//a.git", "host", "me", "a"},
		{"https://host/me/my%20repo.git", "host", "me", "my repo"},
		{"https://host/me/a%2Fb.git", "host", "me", "a%2Fb"},
		{"https://host/100%25/a", "host", "100%25", "a"},
		{"https://host/me/a%00b", "host", "me", "a%00b"},
		{"https://host/a/b%0Ac", "host", "a", "b%0Ac"},
		{"https://host/a/b%09c%7F", "host", "a", "b%09c%7F"},
		{"https://host/me/a%20", "host", "me", "a%20"},
		{"https://host/me/%20a", "host", "me", "%20a"},
		{"https://host/me/%20", "host", "me", "%20"},
		{"https://host/me%20/a", "host", "me%20", "a"},
		{"https://host/me./a.", "host", "me%2E", "a%2E"},
		{"https://host/me./a%0A", "host", "me%2E", "a%0A"},
		{"https://host/g./sub/a", "host", "g%2E%2Fsub", "a"},
		{"git@host:my./a%0A", "host", "my%2E", "a%250A"},
		{"https://host/my%20org/my%20repo", "host", "my org", "my repo"},
		{"https://host/me/a.git.git", "host", "me", "a.git"},
		{"file:///srv/git/a.git", "local", "srv%2Fgit", "a"},
		{"/Users/me/code/notes", "local", "Users%2Fme%2Fcode", "notes"},
		{"/Users/me/code/notes/.git", "local", "Users%2Fme%2Fcode", "notes"},
		{"/notes", "local", "_", "notes"},
	} {
		t.Run(tt.entry, func(t *testing.T) {
			t.Parallel()
			got, err := list.New("src", []string{tt.entry}).List(t.Context())
			if err != nil {
				t.Fatalf("List() error: %v", err)
			}
			want := core.Repo{Host: tt.host, Owner: tt.owner, Name: tt.name, CloneURL: tt.entry}
			if len(got) != 1 || got[0] != want {
				t.Fatalf("List() = %+v, want [%+v]", got, want)
			}
			if _, err := got[0].Path(); err != nil {
				t.Errorf("Path() error: %v", err)
			}
		})
	}
}

func TestListRefusesEntriesItCannotName(t *testing.T) {
	t.Parallel()
	for _, entry := range []string{
		"https://host/../../etc",
		"https://host/me/../a",
		"https://host/%2e%2e/a",
		"https://host/me/%2e%2e",
		"https://host/me/%2E",
		"https://host/me/...git",
		"https://host/.git",
		"https://host/",
		"https://host",
		"https://user:secret@/me/a.git",
		"https://ho_st%41/me/a",
		"git@host:../x",
		"git@host:me/./a",
		"git@:me/a",
		":me/a",
		"git@ho st:me/a",
		"/",
		"relative/path",
	} {
		t.Run(entry, func(t *testing.T) {
			t.Parallel()
			got, err := list.New("src", []string{entry}).List(t.Context())
			if err == nil {
				t.Fatalf("List() = %+v, want an error", got)
			}
			if len(got) != 0 {
				t.Errorf("List() repos = %+v, want none", got)
			}
		})
	}
}

// The repos returned beside an error are still backed up (record 0004), so one bad entry
// mustn't take the good ones down with it.
func TestListReturnsTheGoodEntriesBesideAnError(t *testing.T) {
	t.Parallel()
	got, err := list.New("src", []string{"/srv/a", "https://example.invalid/", "git@host:me/b"}).List(t.Context())
	if err == nil {
		t.Fatalf("List() = %+v, want an error", got)
	}
	if len(got) != 2 || got[0].CloneURL != "/srv/a" || got[1].CloneURL != "git@host:me/b" {
		t.Errorf("List() repos = %+v, want /srv/a and git@host:me/b", got)
	}
}

func TestListErrorsNameTheEntryWithoutUserinfo(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ entry, shown string }{
		{"https://user:secret@host/../x", "https://host/../x"},
		{"https://user:secret@host/me/%2e%2e", "https://host/me/%2e%2e"},
		{"https://user:se/cret@host/me/..", "https://host/me/.."},
		{"user@host:../x", "host:../x"},
	} {
		got, err := list.New("src", []string{tt.entry}).List(t.Context())
		if err == nil {
			t.Fatalf("List(%q) = %+v, want an error", tt.entry, got)
		}
		msg := err.Error()
		if !strings.Contains(msg, tt.shown) {
			t.Errorf("List(%q) error %q doesn't name the entry as %q", tt.entry, msg, tt.shown)
		}
		if strings.Contains(msg, "secret") || strings.Contains(msg, "user") || strings.Contains(msg, "cret") {
			t.Errorf("List(%q) error %q shows the userinfo", tt.entry, msg)
		}
	}
}

func TestListRefusesTwoEntriesWithOnePath(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ pair, shown [2]string }{
		{[2]string{"https://github.com/me/a.git", "git@github.com:me/a"}, [2]string{"https://github.com/me/a.git", "github.com:me/a"}},
		{[2]string{"https://github.com/me/a", "https://github.com/Me/A"}, [2]string{"https://github.com/me/a", "https://github.com/Me/A"}},
		{[2]string{"file:///srv/a.git", "/srv/a"}, [2]string{"file:///srv/a.git", "/srv/a"}},
		{[2]string{"https://user:secret@host/me/a", "https://host/me/a.git"}, [2]string{"https://host/me/a", "https://host/me/a.git"}},
	} {
		pair := tt.pair
		got, err := list.New("src", []string{"https://other/x/y", pair[0], pair[1]}).List(t.Context())
		if err == nil {
			t.Fatalf("List(%q) = %+v, want an error", pair, got)
		}
		msg := err.Error()
		for _, shown := range tt.shown {
			if !strings.Contains(msg, `"`+shown+`"`) {
				t.Errorf("List(%q) error %q doesn't name %q", pair, msg, shown)
			}
		}
		if strings.Contains(msg, "secret") {
			t.Errorf("List(%q) error %q shows the userinfo", pair, msg)
		}
		// As a run treats two listings of one cache folder, the first is kept.
		if len(got) != 2 || got[0].CloneURL != "https://other/x/y" || got[1].CloneURL != pair[0] {
			t.Errorf("List() repos = %+v, want https://other/x/y and %q", got, pair[0])
		}
	}
}

func TestListKeepsOrderAndIsStable(t *testing.T) {
	t.Parallel()
	entries := []string{"/srv/b", "https://host/me/a", "git@host:me/c"}
	s := list.New("mine", entries)
	if s.Name() != "mine" {
		t.Errorf("Name() = %q, want %q", s.Name(), "mine")
	}
	first, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range entries {
		if first[i].CloneURL != e || first[i] != second[i] {
			t.Errorf("repo %d = %+v then %+v, want CloneURL %q both times", i, first[i], second[i], e)
		}
		if first[i].ID != "" || first[i].DefaultBranch != "" {
			t.Errorf("repo %d = %+v, want no ID and no default branch", i, first[i])
		}
	}
}
