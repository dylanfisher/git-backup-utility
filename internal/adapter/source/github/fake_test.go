package github_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/source/github"
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
)

// token is the fake GitHub token. Tests check that no error or log line ever holds it.
const token = "ghp_testtokenthatmustneverleak"

// t0 is the fake clock's time.
var t0 = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

// fakeGitHub is an httptest server that answers each request with the next queued response,
// and records the requests it got.
type fakeGitHub struct {
	t   *testing.T
	srv *httptest.Server

	mu        sync.Mutex
	responses []response
	requests  []*http.Request
}

// response is one queued answer. A body that is not a string is encoded as JSON.
type response struct {
	status int
	header map[string]string
	body   any
}

func newFake(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) queue(rs ...response) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses = append(f.responses, rs...)
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Clone(context.Background()))
	if len(f.responses) == 0 {
		f.mu.Unlock()
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusTeapot)
		return
	}
	resp := f.responses[0]
	f.responses = f.responses[1:]
	f.mu.Unlock()

	for k, v := range resp.header {
		w.Header().Set(k, strings.ReplaceAll(v, "{server}", f.srv.URL))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(resp.status)
	if s, ok := resp.body.(string); ok {
		if _, err := w.Write([]byte(s)); err != nil {
			f.t.Error(err)
		}
		return
	}
	if err := json.NewEncoder(w).Encode(resp.body); err != nil {
		f.t.Error(err)
	}
}

func (f *fakeGitHub) got() []*http.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*http.Request(nil), f.requests...)
}

// ok is a 200 response with body and the given headers.
func ok(body any, header map[string]string) response {
	return response{status: http.StatusOK, header: header, body: body}
}

// apiRepo is one repo as /user/repos returns it, with the fields GitHub sends that gbu doesn't
// read too, so decoding is checked against the real shape.
func apiRepo(id int64, owner, name string) map[string]any {
	full := owner + "/" + name
	return map[string]any{
		"id":        id,
		"node_id":   "R_kgDO" + name,
		"name":      name,
		"full_name": full,
		"private":   false,
		"owner": map[string]any{
			"login": owner, "id": 1000 + id, "type": "User", "site_admin": false,
			"html_url": "https://github.com/" + owner,
		},
		"html_url":       "https://github.com/" + full,
		"description":    nil,
		"fork":           false,
		"url":            "https://api.github.com/repos/" + full,
		"created_at":     "2020-01-02T03:04:05Z",
		"updated_at":     "2026-11-30T10:00:00Z",
		"pushed_at":      "2026-11-30T10:00:00Z",
		"git_url":        "git://github.com/" + full + ".git",
		"ssh_url":        "git@github.com:" + full + ".git",
		"clone_url":      "https://github.com/" + full + ".git",
		"size":           120,
		"language":       "Go",
		"has_issues":     true,
		"has_wiki":       false,
		"has_pages":      false,
		"archived":       false,
		"disabled":       false,
		"visibility":     "public",
		"default_branch": "main",
		"permissions":    map[string]any{"admin": true, "maintain": true, "push": true, "triage": true, "pull": true},
		"topics":         []string{},
	}
}

// with returns r with the given fields changed.
func with(r map[string]any, kv ...any) map[string]any {
	for i := 0; i < len(kv); i += 2 {
		r[kv[i].(string)] = kv[i+1]
	}
	return r
}

// logBuffer is a log sink a test can read after the code under test wrote to it.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// setup is a source's collaborators in a test.
type setup struct {
	fake  *fakeGitHub
	clock *clocktest.Clock
	log   *logBuffer
	opts  github.Options
}

// newSetup returns options for a source that lists from a fake GitHub with every filter
// open, and the fake clock and log it uses.
func newSetup(t *testing.T) *setup {
	t.Helper()
	s := &setup{fake: newFake(t), clock: clocktest.New(t0), log: &logBuffer{}}
	s.opts = github.Options{
		Name:         "gh",
		Credential:   "my-token",
		Token:        func(context.Context) (string, error) { return token, nil },
		APIURL:       s.fake.srv.URL,
		GitHost:      "github.com",
		Client:       s.fake.srv.Client(),
		Clock:        s.clock,
		Log:          slog.New(slog.NewTextHandler(s.log, nil)),
		Affiliations: []string{"owner"},
		Forks:        true,
		Archived:     true,
		Private:      true,
		Wikis:        true,
	}
	return s
}
