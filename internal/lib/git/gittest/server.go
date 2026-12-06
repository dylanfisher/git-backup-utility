package gittest

import (
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// Server serves the bare repositories under a root over git's smart HTTP protocol, through
// git http-backend, to clients that send its username and password with Basic auth. Others
// get a 401 that asks for them, as GitHub answers a private repo.
type Server struct {
	// URL is the server's root, such as "http://127.0.0.1:1234". A repository at
	// <root>/me/a.git is at URL+"/me/a.git".
	URL string

	username, password string
	// caFile holds a TLS server's certificate, for TrustingRunner.
	caFile string

	mu       sync.Mutex
	requests []Request
}

// Request is one request the server got.
type Request struct {
	// URI is the request's target as sent: path and query.
	URI string
	// Authorized reports whether it carried the server's username and password.
	Authorized bool
}

// NewServer starts a Server on plain http for the repositories under root, closed when the
// test ends.
func NewServer(t testing.TB, root, username, password string) *Server {
	t.Helper()
	return newServer(t, root, username, password, false)
}

// NewTLSServer starts a Server on https, with a certificate for 127.0.0.1 that only a runner
// from TrustingRunner accepts, closed when the test ends.
func NewTLSServer(t testing.TB, root, username, password string) *Server {
	t.Helper()
	return newServer(t, root, username, password, true)
}

func newServer(t testing.TB, root, username, password string, tls bool) *Server {
	t.Helper()
	path, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("gittest: %v", err)
	}
	backend := &cgi.Handler{
		Path: path,
		Args: []string{"http-backend"},
		Dir:  root,
		Env: []string{
			"GIT_PROJECT_ROOT=" + root,
			"GIT_HTTP_EXPORT_ALL=1",
			// The backend, like gbu's git, reads neither the user's nor the system's config.
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull,
			// Pushes too: the server has already checked the credential.
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.receivepack",
			"GIT_CONFIG_VALUE_0=true",
		},
	}
	s := &Server{username: username, password: password}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		ok := user == s.username && pass == s.password
		s.mu.Lock()
		s.requests = append(s.requests, Request{URI: r.RequestURI, Authorized: ok})
		s.mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="gittest"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	if tls {
		srv.StartTLS()
		s.caFile = filepath.Join(t.TempDir(), "ca.pem")
		block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		if err := os.WriteFile(s.caFile, block, 0o600); err != nil {
			t.Fatalf("gittest: %v", err)
		}
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// TrustingRunner returns a runner like Runner whose git trusts s's certificate. It runs a
// stand-in for git that sets GIT_SSL_CAINFO, since the runner keeps every GIT_* variable from
// outside away from git.
func (s *Server) TrustingRunner(t testing.TB) *git.Runner {
	t.Helper()
	if s.caFile == "" {
		t.Fatal("gittest: TrustingRunner needs a server from NewTLSServer")
	}
	binary, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("gittest: %v", err)
	}
	path := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nGIT_SSL_CAINFO='" + s.caFile + "' exec '" + binary + "' \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatalf("gittest: %v", err)
	}
	r, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})
	if err != nil {
		t.Fatalf("gittest: %v", err)
	}
	return r
}

// Requests returns every request the server got, in order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}
