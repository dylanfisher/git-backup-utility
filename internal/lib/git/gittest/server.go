package gittest

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"
)

// Server serves the bare repositories under a root over git's smart HTTP protocol, through
// git http-backend, to clients that send its username and password with Basic auth. Others
// get a 401 that asks for them, as GitHub answers a private repo.
type Server struct {
	// URL is the server's root, such as "http://127.0.0.1:1234". A repository at
	// <root>/me/a.git is at URL+"/me/a.git".
	URL string

	username, password string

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

// NewServer starts a Server for the repositories under root, closed when the test ends.
func NewServer(t testing.TB, root, username, password string) *Server {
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
		},
	}
	s := &Server{username: username, password: password}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Requests returns every request the server got, in order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}
