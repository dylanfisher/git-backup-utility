// Package github is the source of kind "github": the repos a GitHub token can see, listed
// from the REST API's /user/repos, with each repo's wiki as a repo of its own (record 0011).
package github

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
)

var _ core.Source = (*Source)(nil)

// APIURL is the GitHub REST API's root on github.com.
const APIURL = "https://api.github.com"

// GitHost is the host github.com's API gives clone URLs on.
const GitHost = "github.com"

// tokenUser is the username git sends with the token. GitHub ignores it for a token, but git
// needs one, and this is the name GitHub's docs use.
const tokenUser = "x-access-token"

// Options configures a Source. Every field is required unless its comment says otherwise.
type Options struct {
	// Name is the source's name from the config.
	Name string
	// Credential is the name of the credential the token comes from. Errors and warnings name
	// it, never the token.
	Credential string
	// Token returns the GitHub token. List calls it once per listing.
	Token func(context.Context) (string, error)
	// APIURL is the API's root, such as APIURL. Every request goes to its scheme and host.
	APIURL string
	// GitHost is the host every repo's clone URL must be on, such as GitHost: a clone URL
	// comes from an API response, and the token goes to its host when the repo is fetched.
	GitHost string
	// Client makes the requests.
	Client *http.Client
	// Clock times the waits for a rate limit to reset, and the token's expiry warning.
	Clock clock.Clock
	// Log receives the warnings about the token, and a line per rate-limit wait.
	Log *slog.Logger
	// Affiliations are /user/repos's affiliation values. Never empty.
	Affiliations []string
	// Owners, Include and Exclude filter the listed repos as config.GitHubSource describes.
	// Optional.
	Owners  []string
	Include []string
	Exclude []string
	// Forks, Archived and Private keep repos with that flag. Wikis lists each kept repo's
	// wiki too. Pulls backs up each repo's pull request heads; a wiki has none.
	Forks    bool
	Archived bool
	Private  bool
	Wikis    bool
	Pulls    bool
}

// Source lists the repos a GitHub token can see.
type Source struct {
	opts Options
}

// New returns a source that lists repos as opts describe.
func New(opts Options) *Source { return &Source{opts: opts} }

// Name returns the source's name from the config.
func (s *Source) Name() string { return s.opts.Name }

// apiRepo is the part of a /user/repos entry gbu reads.
type apiRepo struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	CloneURL string `json:"clone_url"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	DefaultBranch string `json:"default_branch"`
	Fork          bool   `json:"fork"`
	Archived      bool   `json:"archived"`
	Private       bool   `json:"private"`
	HasWiki       bool   `json:"has_wiki"`
}

// List returns every repo /user/repos lists for the configured affiliations that passes the
// filters, in GitHub's order, each followed by its wiki when wikis are kept and GitHub reports
// one. A wiki is optional (core.Repo.Optional): GitHub reports has_wiki for a wiki nobody has
// written, which has no repository to clone. A repo gbu can't use, or a page that fails,
// is an error; the repos listed before it, and the other repos of its page, are still
// returned beside it.
func (s *Source) List(ctx context.Context) ([]core.Repo, error) {
	token, err := s.opts.Token(ctx)
	if err != nil {
		return nil, fmt.Errorf("github source %s: credential %q: %w", s.opts.Name, s.opts.Credential, err)
	}
	c, err := s.newClient(token)
	if err != nil {
		return nil, err
	}
	q := url.Values{"affiliation": {strings.Join(s.opts.Affiliations, ",")}, "per_page": {"100"}}
	next := c.api.JoinPath("user", "repos")
	if !strings.HasPrefix(next.Path, "/") {
		next.Path = "/" + next.Path // an API root with no path
	}
	next.RawQuery = q.Encode()

	var repos []core.Repo
	var errs []error
	// fetched holds every page's URL, so a Link header that points back at one fails instead
	// of looping forever.
	fetched := map[string]bool{}
	for next != nil {
		if fetched[next.String()] {
			errs = append(errs, c.errorf(next, "the Link header's next page was already fetched"))
			break
		}
		fetched[next.String()] = true
		var page []apiRepo
		page, next, err = c.getPage(ctx, next)
		if err != nil {
			errs = append(errs, err)
		}
		for _, r := range page {
			keep, err := s.keep(r)
			if err != nil {
				return repos, errors.Join(append(errs, err)...)
			}
			if !keep {
				continue
			}
			got, err := s.repos(r, c.api.Scheme)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			repos = append(repos, got...)
		}
	}
	return repos, errors.Join(errs...)
}

// keep reports whether r passes the filters. The error is a glob path.Match can't read, which
// config already refuses.
func (s *Source) keep(r apiRepo) (bool, error) {
	o := s.opts
	switch {
	case r.Fork && !o.Forks, r.Archived && !o.Archived, r.Private && !o.Private:
		return false, nil
	case len(o.Owners) > 0 && !containsFold(o.Owners, r.Owner.Login):
		return false, nil
	}
	full := strings.ToLower(r.Owner.Login + "/" + r.Name)
	if len(o.Include) > 0 {
		in, err := s.matchAny(o.Include, full)
		if err != nil || !in {
			return false, err
		}
	}
	out, err := s.matchAny(o.Exclude, full)
	return !out && err == nil, err
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// matchAny reports whether the lowercased owner/name full matches any of the patterns,
// compared in lower case.
func (s *Source) matchAny(patterns []string, full string) (bool, error) {
	for _, p := range patterns {
		ok, err := path.Match(strings.ToLower(p), full)
		if err != nil {
			return false, fmt.Errorf("github source %s: glob %q: %w", s.opts.Name, p, err)
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// repos returns r as a core.Repo, followed by its wiki when one is kept. The host comes from
// the clone URL, so the cache folder is <host>/<owner>/<name>.git as record 0004 names it.
// The ID is GitHub's repo ID, which survives a rename, with the host in front so two hosts'
// IDs can't meet. Every repo names the source's credential in Auth, so the token goes to the
// clone URL's host when the repo is fetched, and an API response must not choose where: a
// clone URL on a host other than GitHost is refused, and so is one on plain http unless the
// API itself is, apiScheme being the API URL's scheme, as only a test's is.
func (s *Source) repos(r apiRepo, apiScheme string) ([]core.Repo, error) {
	u, err := url.Parse(r.CloneURL)
	plainOK := u != nil && u.Scheme == schemeHTTP && apiScheme == schemeHTTP
	if err != nil || u.Scheme != schemeHTTPS && !plainOK || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !strings.HasSuffix(u.Path, ".git") {
		return nil, fmt.Errorf("github source %s: repo %s/%s: clone URL %q isn't an https URL ending in .git",
			s.opts.Name, r.Owner.Login, r.Name, r.CloneURL)
	}
	host := strings.ToLower(u.Host)
	if host != strings.ToLower(s.opts.GitHost) {
		return nil, fmt.Errorf("github source %s: repo %s/%s: clone URL %q isn't on %s",
			s.opts.Name, r.Owner.Login, r.Name, r.CloneURL, s.opts.GitHost)
	}
	repo := core.Repo{
		ID:            host + "/" + strconv.FormatInt(r.ID, 10),
		Host:          host,
		Owner:         r.Owner.Login,
		Name:          r.Name,
		CloneURL:      r.CloneURL,
		DefaultBranch: r.DefaultBranch,
		Fork:          r.Fork,
		Archived:      r.Archived,
		Private:       r.Private,
		Pulls:         s.opts.Pulls,
		Auth:          core.Auth{Credential: s.opts.Credential, Username: tokenUser},
	}
	out := []core.Repo{repo}
	if s.opts.Wikis && r.HasWiki {
		// The wiki's default branch is left for the run to read from the remote: the API
		// doesn't report it, and reading it also tells whether the wiki exists.
		wiki := *u
		wiki.Path = strings.TrimSuffix(u.Path, ".git") + ".wiki.git"
		wiki.RawPath = ""
		out = append(out, core.Repo{
			ID:       repo.ID + "/wiki",
			Host:     host,
			Owner:    repo.Owner,
			Name:     repo.Name + ".wiki",
			CloneURL: wiki.String(),
			Fork:     r.Fork,
			Archived: r.Archived,
			Private:  r.Private,
			Optional: true,
			Auth:     repo.Auth,
		})
	}
	return out, nil
}
