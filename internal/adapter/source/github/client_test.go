package github_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
)

// listAsync runs List in a goroutine, so a test can move the fake clock while it waits.
func listAsync(ctx context.Context, s *setup) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := github.New(s.opts).List(ctx)
		done <- err
	}()
	return done
}

func TestListWaitsOutAPrimaryRateLimit(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	reset := t0.Add(90 * time.Second)
	s.fake.queue(
		response{status: 403, body: `{"message": "API rate limit exceeded"}`, header: map[string]string{
			"X-RateLimit-Remaining": "0",
			"X-RateLimit-Reset":     strconv.FormatInt(reset.Unix(), 10),
		}},
		ok([]any{apiRepo(1, "me", "a")}, nil),
	)

	done := listAsync(t.Context(), s)
	s.clock.BlockUntil(1)
	s.clock.Advance(89 * time.Second)
	select {
	case err := <-done:
		t.Fatalf("List returned %v before the rate limit reset", err)
	default:
	}
	s.clock.Advance(time.Second)

	if err := <-done; err != nil {
		t.Fatalf("List: %v", err)
	}
	if n := len(s.fake.got()); n != 2 {
		t.Errorf("%d requests, want 2: the limited one and its retry", n)
	}
	if !strings.Contains(s.log.String(), "rate limit") {
		t.Errorf("log doesn't mention the wait:\n%s", s.log.String())
	}
}

func TestListWaitsOutASecondaryRateLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		header map[string]string
		wait   time.Duration
	}{
		{"retry-after", map[string]string{"Retry-After": "30"}, 30 * time.Second},
		{"no header", nil, time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSetup(t)
			s.fake.queue(
				response{status: 429, header: tc.header, body: `{"message": "You have exceeded a secondary rate limit."}`},
				ok([]any{}, nil),
			)

			done := listAsync(t.Context(), s)
			s.clock.BlockUntil(1)
			s.clock.Advance(tc.wait - time.Second)
			select {
			case err := <-done:
				t.Fatalf("List returned %v before %v passed", err, tc.wait)
			default:
			}
			s.clock.Advance(time.Second)
			if err := <-done; err != nil {
				t.Fatalf("List: %v", err)
			}
		})
	}
}

// A limit that persists fails the listing after a few waits instead of retrying forever.
func TestListGivesUpOnARateLimitThatPersists(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	limited := response{status: 429, header: map[string]string{"Retry-After": "1"}, body: `{"message": "slow down"}`}
	for range 4 {
		s.fake.queue(limited)
	}

	done := listAsync(t.Context(), s)
	for range 3 {
		s.clock.BlockUntil(1)
		s.clock.Advance(time.Second)
	}

	err := <-done
	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("List error = %v, want a rate limit error", err)
	}
}

// A rate limit that resets more than an hour away fails at once: a scheduled run would hold
// the lock that long.
func TestListFailsOnARateLimitTooFarAway(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(response{status: 403, body: `{"message": "API rate limit exceeded"}`, header: map[string]string{
		"X-RateLimit-Remaining": "0",
		"X-RateLimit-Reset":     strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10),
	}})

	_, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Errorf("List error = %v, want a rate limit error", err)
	}
}

// A 403 that isn't a rate limit, such as an organization's SSO enforcement, fails at once.
func TestListFailsOnAForbiddenThatIsNotARateLimit(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(response{status: 403, body: `{"message": "Resource protected by organization SAML enforcement."}`})

	_, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), "SAML") {
		t.Errorf("List error = %v, want GitHub's message", err)
	}
}

func TestListReportsARejectedToken(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.fake.queue(response{status: 401, body: `{"message": "Bad credentials", "status": "401"}`})

	_, err := github.New(s.opts).List(t.Context())

	if err == nil {
		t.Fatal("List error = nil, want the rejected token")
	}
	for _, want := range []string{"token rejected or expired", `"my-token"`, "gh"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("List error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("List error holds the token: %q", err)
	}
}

func TestListReportsATokenThatCannotBeRead(t *testing.T) {
	t.Parallel()
	s := newSetup(t)
	s.opts.Token = func(context.Context) (string, error) { return "", errors.New("variable GH_TOKEN is not set") }

	_, err := github.New(s.opts).List(t.Context())

	if err == nil || !strings.Contains(err.Error(), `"my-token"`) || !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Errorf("List error = %v, want one naming the credential and the cause", err)
	}
	if n := len(s.fake.got()); n != 0 {
		t.Errorf("%d requests, want none without a token", n)
	}
}

func TestListWarnsAboutTheToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		header map[string]string
		want   []string // in the log; nil means no warning
	}{
		{
			"classic token that can write",
			map[string]string{"X-OAuth-Scopes": "repo, read:org, workflow"},
			[]string{"level=WARN", "can write", "repo, workflow", "credential=my-token"},
		},
		{"classic token that only reads", map[string]string{"X-OAuth-Scopes": "read:org, read:user, user:email"}, nil},
		{"classic token with no scopes", map[string]string{"X-OAuth-Scopes": ""}, nil},
		{"fine-grained token", nil, nil},
		{
			"expires within 14 days",
			map[string]string{"GitHub-Authentication-Token-Expiration": "2026-12-15 09:00:00 UTC"},
			[]string{"level=WARN", "expires", "2026-12-15", "credential=my-token"},
		},
		{
			"expiry with an offset",
			map[string]string{"GitHub-Authentication-Token-Expiration": "2026-12-18 01:00:00 -0800"},
			[]string{"level=WARN", "expires"},
		},
		{"expires later", map[string]string{"GitHub-Authentication-Token-Expiration": "2026-12-20 09:00:01 UTC"}, nil},
		{
			"expiry gbu can't read",
			map[string]string{"GitHub-Authentication-Token-Expiration": "soon"},
			[]string{"level=WARN", "soon"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newSetup(t)
			// Two pages, so a warning given once per listing shows up once.
			h := map[string]string{"Link": `<{server}/user/repos?page=2>; rel="next"`}
			for k, v := range tc.header {
				h[k] = v
			}
			s.fake.queue(ok([]any{}, h), ok([]any{}, tc.header))

			if _, err := github.New(s.opts).List(t.Context()); err != nil {
				t.Fatalf("List: %v", err)
			}
			log := s.log.String()
			if tc.want == nil {
				if log != "" {
					t.Errorf("log = %q, want nothing", log)
				}
				return
			}
			for _, w := range tc.want {
				if !strings.Contains(log, w) {
					t.Errorf("log = %q, want it to contain %q", log, w)
				}
			}
			if n := strings.Count(log, "\n"); n != 1 {
				t.Errorf("log has %d lines, want one warning per listing:\n%s", n, log)
			}
			if strings.Contains(log, token) {
				t.Errorf("log holds the token: %q", log)
			}
		})
	}
}
