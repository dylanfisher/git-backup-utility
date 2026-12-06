package github_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// A Link header whose next page was already fetched would loop forever; the listing fails
// instead, with the repos it listed.
func TestListFailsOnARepeatedPage(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(
		ok([]any{apiRepo(1, "me", "a")}, map[string]string{"Link": `<{server}/user/repos?page=2>; rel="next"`}),
		ok([]any{apiRepo(2, "me", "b")}, map[string]string{"Link": `<{server}/user/repos?page=2>; rel="next"`}),
	)

	repos, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "already fetched") {
		t.Errorf("List error = %v, want one about a page already fetched", err)
	}
	if len(repos) != 2 {
		t.Errorf("List = %+v, want the two pages' repos", repos)
	}
	if n := len(s.fake.got()); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

// A Retry-After too large for a time.Duration must not wrap around into a short wait:
// 18446744074 seconds in nanoseconds is 2^64 plus about 0.29 seconds.
func TestListFailsOnAHugeRetryAfter(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(response{status: 429, header: map[string]string{"Retry-After": "18446744074"}, body: `{"message": "slow down"}`})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := listAsync(ctx, s)
	slept := make(chan struct{})
	go func() { s.clock.BlockUntil(1); close(slept) }()
	var err error
	select {
	case err = <-done:
	case <-slept:
		cancel()
		t.Fatalf("List waited on the clock, want a refusal of the wait; then: %v", <-done)
	}

	if err == nil || !strings.Contains(err.Error(), "more than 1h0m0s") {
		t.Errorf("List error = %v, want a rate limit longer than the hour gbu waits", err)
	}
	if n := len(s.fake.got()); n != 1 {
		t.Errorf("%d requests, want 1: no retry", n)
	}
}

// The token rides on every request, so the client follows a redirect only on the same scheme
// and host, as GitHub's API uses for a renamed repo.
func TestHTTPClientRedirects(t *testing.T) {
	t.Parallel()
	final := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(final.Close)
	var sameHost *httptest.Server
	sameHost = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, sameHost.URL+"/here", http.StatusMovedPermanently)
		}
	}))
	t.Cleanup(sameHost.Close)
	otherHost := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL+"/x", http.StatusFound)
	}))
	t.Cleanup(otherHost.Close)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/plain", http.StatusFound)
	}))
	t.Cleanup(tlsSrv.Close)

	c := github.NewHTTPClient(time.Minute)
	c.Transport = tlsSrv.Client().Transport // trusts the TLS server's certificate

	for _, tc := range []struct {
		url, wantErr string
	}{
		{sameHost.URL + "/moved", ""},
		{otherHost.URL, "another host"},
		{tlsSrv.URL, "https to http"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err == nil {
			if cerr := resp.Body.Close(); cerr != nil {
				t.Error(cerr)
			}
		}
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("GET %s: %v, want the same-host redirect followed", tc.url, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("GET %s: error = %v, want one containing %q", tc.url, err, tc.wantErr)
		}
	}
}

// A clone URL on a host other than the one the source is for would get the token when the run
// fetches it, so it is refused; so is one with a query or fragment, which the wiki URL can't
// extend.
func TestListRefusesCloneURLsItCannotTrust(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(ok([]any{
		with(apiRepo(1, "me", "a"), "clone_url", "https://evil.example/me/a.git"),
		with(apiRepo(2, "me", "b"), "clone_url", "https://github.com/me/b.git?x=.git", "has_wiki", true),
		with(apiRepo(3, "me", "c"), "clone_url", "https://github.com/me/c.git#.git"),
		with(apiRepo(4, "me", "d"), "clone_url", "https://GitHub.com/me/d.git", "has_wiki", true),
	}, nil))

	repos, err := github.New(s.opts).List(t.Context())

	for _, want := range []string{"me/a", "me/b", "me/c"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("List error = %v, want it to name %s", err, want)
		}
	}
	if len(repos) != 2 || repos[1].CloneURL != "https://GitHub.com/me/d.wiki.git" {
		t.Errorf("List = %+v, want only me/d and its wiki", repos)
	}
}

// Every listed repo names the source's credential, so the run's git sends the token to the
// clone URL's host, which the listing has checked is the git host. A plain http clone URL
// from an https API would send the token unencrypted, so it is refused; from an http API, as
// in tests, it is no worse than the API requests themselves.
func TestListedReposCarryTheCredentialOverHTTPSOnly(t *testing.T) {
	t.Parallel()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`[` +
			`{"id": 1, "name": "a", "owner": {"login": "me"}, "clone_url": "http://github.com/me/a.git"},` +
			`{"id": 2, "name": "b", "owner": {"login": "me"}, "clone_url": "https://github.com/me/b.git"}]`))
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(api.Close)
	s := newSetup(t)
	s.opts.APIURL, s.opts.Client = api.URL, api.Client()

	repos, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "me/a") {
		t.Errorf("List error = %v, want one naming me/a", err)
	}
	want := core.Auth{Credential: "my-token", Username: "x-access-token"}
	if len(repos) != 1 || repos[0].Name != "b" || repos[0].Auth != want {
		t.Errorf("List = %+v, want only me/b, with auth %+v", repos, want)
	}

	s = newSetup(t)
	s.fake.queue(ok([]any{with(apiRepo(1, "me", "a"), "clone_url", "http://github.com/me/a.git")}, nil))
	repos, err = github.New(s.opts).List(t.Context())
	if err != nil || len(repos) != 1 || repos[0].Auth != want {
		t.Errorf("from an http API: List = %+v, %v; want me/a with auth %+v", repos, err, want)
	}
}
