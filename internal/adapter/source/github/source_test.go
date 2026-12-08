package github_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

func TestListFollowsPagesAndReportsEachRepo(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.opts.Affiliations = []string{"owner", "organization_member"}
	s.fake.queue(
		ok([]any{
			with(apiRepo(1, "me", "a"), "has_wiki", true, "default_branch", "trunk"),
			with(apiRepo(2, "My-Org", "B"), "private", true, "fork", true, "archived", true),
		}, map[string]string{
			"Link": `<{server}/user/repos?affiliation=owner%2Corganization_member&per_page=100&page=2>; rel="next", ` +
				`<{server}/user/repos?affiliation=owner%2Corganization_member&per_page=100&page=2>; rel="last"`,
		}),
		ok([]any{apiRepo(3, "me", "c")}, map[string]string{
			"Link": `<{server}/user/repos?affiliation=owner%2Corganization_member&per_page=100&page=1>; rel="prev", ` +
				`<{server}/user/repos?affiliation=owner%2Corganization_member&per_page=100&page=1>; rel="first"`,
		}),
	)

	repos, err := github.New(s.opts).List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	// Every repo names the source's credential, for the run's git to send to github.com.
	auth := core.Auth{Credential: "my-token", Username: "x-access-token"}
	want := []core.Repo{
		{
			ID: "github.com/1", Host: "github.com", Owner: "me", Name: "a",
			CloneURL: "https://github.com/me/a.git", DefaultBranch: "trunk", Auth: auth,
		},
		{
			ID: "github.com/1/wiki", Host: "github.com", Owner: "me", Name: "a.wiki",
			CloneURL: "https://github.com/me/a.wiki.git", Optional: true, Auth: auth,
		},
		{
			ID: "github.com/2", Host: "github.com", Owner: "My-Org", Name: "B",
			CloneURL: "https://github.com/My-Org/B.git", DefaultBranch: "main",
			Fork: true, Archived: true, Private: true, Auth: auth,
		},
		{
			ID: "github.com/3", Host: "github.com", Owner: "me", Name: "c",
			CloneURL: "https://github.com/me/c.git", DefaultBranch: "main", Auth: auth,
		},
	}
	if !reflect.DeepEqual(repos, want) {
		t.Errorf("List =\n%+v\nwant\n%+v", repos, want)
	}

	reqs := s.fake.got()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	first := reqs[0]
	if first.URL.Path != "/user/repos" ||
		first.URL.Query().Get("affiliation") != "owner,organization_member" ||
		first.URL.Query().Get("per_page") != "100" {
		t.Errorf("first request = %s, want /user/repos with the affiliations and per_page=100", first.URL)
	}
	if reqs[1].URL.Query().Get("page") != "2" {
		t.Errorf("second request = %s, want the Link header's next page", reqs[1].URL)
	}
	for _, r := range reqs {
		for h, want := range map[string]string{
			"Authorization":        "Bearer " + token,
			"Accept":               "application/vnd.github+json",
			"X-Github-Api-Version": "2022-11-28",
		} {
			if got := r.Header.Get(h); got != want {
				t.Errorf("%s header = %q, want %q", h, got, want)
			}
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent header; GitHub refuses requests without one")
		}
	}
}

func TestListFilters(t *testing.T) {
	t.Parallel()
	all := func() []any {
		return []any{
			with(apiRepo(1, "me", "dotfiles"), "has_wiki", true),
			with(apiRepo(2, "me", "Fork"), "fork", true),
			with(apiRepo(3, "me", "old"), "archived", true),
			with(apiRepo(4, "me", "secret"), "private", true),
			apiRepo(5, "Org", "tools-a"),
			apiRepo(6, "org", "scratch"),
		}
	}
	tests := []struct {
		name string
		set  func(*github.Options)
		want []string
	}{
		{"everything", func(*github.Options) {}, []string{
			"me/dotfiles", "me/dotfiles.wiki", "me/Fork", "me/old", "me/secret", "Org/tools-a", "org/scratch",
		}},
		{"owners ignore case", func(o *github.Options) { o.Owners = []string{"ORG"} }, []string{
			"Org/tools-a", "org/scratch",
		}},
		{"include ignores case", func(o *github.Options) { o.Include = []string{"org/tools-*", "*/FORK"} }, []string{
			"me/Fork", "Org/tools-a",
		}},
		{"exclude after include", func(o *github.Options) {
			o.Include = []string{"me/*"}
			o.Exclude = []string{"*/old", "me/secret"}
		}, []string{"me/dotfiles", "me/dotfiles.wiki", "me/Fork"}},
		{"no forks", func(o *github.Options) { o.Forks = false }, []string{
			"me/dotfiles", "me/dotfiles.wiki", "me/old", "me/secret", "Org/tools-a", "org/scratch",
		}},
		{"no archived", func(o *github.Options) { o.Archived = false }, []string{
			"me/dotfiles", "me/dotfiles.wiki", "me/Fork", "me/secret", "Org/tools-a", "org/scratch",
		}},
		{"no private", func(o *github.Options) { o.Private = false }, []string{
			"me/dotfiles", "me/dotfiles.wiki", "me/Fork", "me/old", "Org/tools-a", "org/scratch",
		}},
		{"no wikis", func(o *github.Options) { o.Wikis = false }, []string{
			"me/dotfiles", "me/Fork", "me/old", "me/secret", "Org/tools-a", "org/scratch",
		}},
		{"a wiki goes with its repo", func(o *github.Options) { o.Exclude = []string{"*/dotfiles"} }, []string{
			"me/Fork", "me/old", "me/secret", "Org/tools-a", "org/scratch",
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSetup(t)
			tc.set(&s.opts)
			s.fake.queue(ok(all(), nil))

			repos, err := github.New(s.opts).List(t.Context())
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			var got []string
			for _, r := range repos {
				got = append(got, r.Owner+"/"+r.Name)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("List = %v, want %v", got, tc.want)
			}
		})
	}
}

// A repo whose clone URL gbu can't use fails the listing, and the other repos are still
// returned beside the error.
func TestListReportsABadRepoAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(ok([]any{
		with(apiRepo(1, "me", "a"), "clone_url", "ssh://github.com/me/a.git"),
		apiRepo(2, "me", "b"),
	}, nil))

	repos, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "me/a") {
		t.Errorf("List error = %v, want one naming me/a", err)
	}
	if len(repos) != 1 || repos[0].Name != "b" {
		t.Errorf("List = %+v, want only me/b", repos)
	}
}

// A page that fails after another succeeded returns the repos listed so far with the error,
// so the run backs them up but marks nothing as gone.
func TestListReturnsReposListedBeforeAFailedPage(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(
		ok([]any{apiRepo(1, "me", "a")}, map[string]string{"Link": `<{server}/user/repos?page=2>; rel="next"`}),
		response{status: 502, body: `{"message": "Server Error"}`},
	)

	repos, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("List error = %v, want one naming HTTP 502", err)
	}
	if len(repos) != 1 || repos[0].Name != "a" {
		t.Errorf("List = %+v, want me/a from the first page", repos)
	}
}

// A next link to another host would send the token there, so it is refused before any
// request is made to it.
func TestListRefusesANextLinkToAnotherHost(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	other := newFake(t)
	s.fake.queue(ok([]any{apiRepo(1, "me", "a")}, map[string]string{
		"Link": `<` + other.srv.URL + `/user/repos?page=2>; rel="next"`,
	}))

	repos, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "another host") {
		t.Errorf("List error = %v, want a refusal of the other host", err)
	}
	if len(repos) != 1 {
		t.Errorf("List = %+v, want the first page's repo", repos)
	}
	if n := len(other.got()); n != 0 {
		t.Errorf("the other host got %d requests, want none", n)
	}
}

// With pulls on, each repo asks for its pull request heads. A wiki has no pull requests.
func TestListMarksReposForPulls(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.opts.Pulls = true
	s.fake.queue(ok([]any{with(apiRepo(1, "me", "a"), "has_wiki", true)}, nil))

	repos, err := github.New(s.opts).List(t.Context())
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	if len(repos) != 2 || !repos[0].Pulls || repos[1].Pulls {
		t.Errorf("List = %+v, want the repo with Pulls and its wiki without", repos)
	}
}
