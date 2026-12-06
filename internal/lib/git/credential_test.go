package git_test

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// secret is the password the test server wants. No file, argument list, URL or error may
// hold it.
const secret = "ghp_credentialtestvaluethatmustnotleak"

// authServer serves one repository, me/a.git with one commit on main, to clients that send
// user and secret. It returns the server, the repository's URL and the commit.
func authServer(t *testing.T, r *git.Runner) (*gittest.Server, string, string) {
	t.Helper()
	up := gittest.NewRepo(t, r)
	want := up.Commit("one")
	root := t.TempDir()
	up.Git("clone", "--quiet", "--bare", up.Dir, filepath.Join(root, "me", "a.git"))
	srv := gittest.NewServer(t, root, "user", secret)
	return srv, srv.URL + "/me/a.git", want
}

// tracingGit writes a stand-in for git that records its arguments in args and runs the real
// git with GIT_TRACE, which logs every command git starts (git-remote-http, the credential
// helper) with its arguments, to trace.
func tracingGit(t *testing.T) (path, args, trace string) {
	t.Helper()
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path, args, trace = filepath.Join(dir, "git"), filepath.Join(dir, "args"), filepath.Join(dir, "trace")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + args + "'\nGIT_TRACE='" + trace + "' exec '" + binary + "' \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, args, trace
}

// helperConfig is git config naming a credential helper that writes marker when git calls it.
func helperConfig(marker string) string {
	return "[credential]\n\thelper = \"!f() { touch '" + marker + "'; }; f\"\n"
}

// A fetch through WithCredential authenticates to a server that requires it, and the password
// is in no argument list (gbu's or any command git starts), no URL the server saw, no file in
// the repository and no error. A helper in a stand-in global config, or in the repository's
// own config, is never called. Not parallel: it sets HOME.
func TestWithCredentialFetchesWithoutLeaking(t *testing.T) {
	path, argsLog, trace := tracingGit(t)
	r, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	srv, remote, want := authServer(t, r)
	home := t.TempDir()
	globalMarker := filepath.Join(t.TempDir(), "global-helper-called")
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(helperConfig(globalMarker)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	// The stand-in has to work on a plain git, or this test proves nothing.
	plain := exec.CommandContext(t.Context(), "git", "config", "--global", "--get", "credential.helper")
	plain.Dir = t.TempDir()
	if out, err := plain.Output(); err != nil || !strings.Contains(string(out), globalMarker) {
		t.Fatalf("plain git doesn't see the stand-in global helper: %q, %v", out, err)
	}
	cache := newBare(t, r)
	repoMarker := filepath.Join(t.TempDir(), "repo-helper-called")
	if err := os.WriteFile(filepath.Join(cache, "config"), []byte(helperConfig(repoMarker)), 0o600); err != nil {
		t.Fatal(err)
	}

	authed, err := r.WithCredential(git.Credential{URL: srv.URL, Username: "user", Password: secret})
	if err != nil {
		t.Fatal(err)
	}
	branch, err := authed.DefaultBranch(t.Context(), remote)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if err := authed.Fetch(t.Context(), cache, remote, []string{"+refs/heads/*:refs/staged/*"}, false); err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if branch != "refs/heads/main" {
		t.Errorf("DefaultBranch = %q, want refs/heads/main", branch)
	}
	if got := listRefs(t, r, cache, "")["refs/staged/main"]; got != want {
		t.Errorf("refs/staged/main = %q, want %s", got, want)
	}
	authorized := false
	for _, req := range srv.Requests() {
		authorized = authorized || req.Authorized
		if strings.Contains(req.URI, secret) {
			t.Errorf("request URI %q holds the password", req.URI)
		}
	}
	if !authorized {
		t.Errorf("no request carried the credential: %+v", srv.Requests())
	}
	for _, marker := range []string{globalMarker, repoMarker} {
		if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the helper that writes %s was called", marker)
		}
	}
	traced, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(traced), "remote-http") {
		t.Fatalf("the trace doesn't show the commands git started, so it proves nothing:\n%s", traced)
	}
	for name, file := range map[string]string{"argument log": argsLog, "trace": trace} {
		if b, err := os.ReadFile(file); err != nil || strings.Contains(string(b), secret) {
			t.Errorf("the %s holds the password (read error %v)", name, err)
		}
	}
	assertNoFileHolds(t, cache, secret)
}

// assertNoFileHolds fails the test if any file under dir contains s.
func assertNoFileHolds(t *testing.T, dir, s string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), s) {
			t.Errorf("%s holds the password", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Without a credential the server refuses the fetch, which shows the test server checks. A
// credential for another URL isn't sent to the server, and neither is one for a server that
// redirects there. No error holds the password.
func TestCredentialGoesOnlyToItsURL(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	srv, remote, _ := authServer(t, r)
	other := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	if other == srv.URL {
		t.Fatalf("server URL %q isn't on 127.0.0.1", srv.URL)
	}
	// A redirect to the same server under its other name, which is another host to git.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, other+req.RequestURI, http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	withCred := func(url string) *git.Runner {
		authed, err := r.WithCredential(git.Credential{URL: url, Username: "user", Password: secret})
		if err != nil {
			t.Fatal(err)
		}
		return authed
	}

	tests := []struct {
		name   string
		runner *git.Runner
		remote string
	}{
		{"no credential", r, remote},
		{"another URL's credential", withCred(other), remote},
		{"a redirecting server's credential", withCred(redirect.URL), redirect.URL + "/me/a.git"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cache := newBare(t, r)
			err := tt.runner.Fetch(t.Context(), cache, tt.remote, []string{"+refs/heads/*:refs/staged/*"}, false)
			if err == nil {
				t.Fatal("Fetch succeeded, want the server's refusal")
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error holds the password: %v", err)
			}
		})
	}
	reqs := srv.Requests()
	if len(reqs) < len(tests) {
		t.Errorf("the server got %d requests, want one per fetch at least: %+v", len(reqs), reqs)
	}
	for _, req := range reqs {
		if req.Authorized {
			t.Errorf("request %s carried the credential", req.URI)
		}
	}
}

func TestWithCredentialRefusesWhatGitCannotScope(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	for _, c := range []git.Credential{
		{URL: "", Username: "u", Password: secret},
		{URL: "github.com", Username: "u", Password: secret},
		{URL: "ssh://github.com", Username: "u", Password: secret},
		{URL: "https://github.com/me", Username: "u", Password: secret},
		{URL: "https://u@github.com", Username: "u", Password: secret},
		{URL: "https://github.com?x", Username: "u", Password: secret},
		// git splits -c at the first "=", so a host holding one would name another key and value.
		{URL: "https://github.com.helper=!x", Username: "u", Password: secret},
		// "*" is a wildcard in git's URL matching.
		{URL: "https://*.com", Username: "u", Password: secret},
		{URL: "https://git$IFS.com", Username: "u", Password: secret},
		{URL: "https://git!hub.com", Username: "u", Password: secret},
		{URL: "https://git%41hub.com", Username: "u", Password: secret},
		{URL: "https://git hub.com", Username: "u", Password: secret},
		{URL: "https://git\x01hub.com", Username: "u", Password: secret},
		{URL: "https://github.com:12a", Username: "u", Password: secret},
		// Plain http would send the password unencrypted, except to this machine.
		{URL: "http://github.com", Username: "u", Password: secret},
		{URL: "http://192.168.1.2:8080", Username: "u", Password: secret},
		{URL: "https://github.com", Username: "", Password: secret},
		{URL: "https://github.com", Username: "u", Password: ""},
		{URL: "https://github.com", Username: "u", Password: secret + "\nhost=evil.example"},
		{URL: "https://github.com", Username: "u\x00", Password: secret},
	} {
		if _, err := r.WithCredential(c); err == nil {
			t.Errorf("WithCredential(%q, %q) = nil error, want a refusal", c.URL, c.Username)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("error holds the password: %v", err)
		}
	}
}

// A URL holding userinfo is refused with an error that leaves the userinfo out, since it can
// hold a password.
func TestWithCredentialErrorOmitsUserinfo(t *testing.T) {
	t.Parallel()
	_, err := gittest.Runner(t).WithCredential(git.Credential{URL: "https://me:" + secret + "@github.com", Username: "u", Password: "p"})
	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("WithCredential = %v, want a refusal without the userinfo", err)
	}
}

// https goes anywhere a valid host names; plain http only to this machine, where the
// password doesn't cross a network, as the test servers do.
func TestWithCredentialAcceptsHTTPSAndLoopbackHTTP(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	for _, u := range []string{
		"https://github.com", "https://git.example.com:8443", "https://[2001:db8::1]:443",
		"http://127.0.0.1:1234", "http://[::1]:1234", "http://localhost:1234",
	} {
		if _, err := r.WithCredential(git.Credential{URL: u, Username: "u", Password: "p"}); err != nil {
			t.Errorf("WithCredential(%q) = %v, want it accepted", u, err)
		}
	}
}

func TestCredentialPrintsWithoutPassword(t *testing.T) {
	t.Parallel()
	c := git.Credential{URL: "https://github.com", Username: "x-access-token", Password: secret}
	r, err := gittest.Runner(t).WithCredential(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{fmt.Sprintf("%v %+v %#v", c, c, c), fmt.Sprintf("%v %+v %#v", r, r, r)} {
		if strings.Contains(s, secret) {
			t.Errorf("printed %q", s)
		}
	}
}
