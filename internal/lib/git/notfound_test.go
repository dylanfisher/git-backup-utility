package git_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// A remote that has no repository is ErrNotFound, whether it is a local path or an HTTP server
// that answers 404, as GitHub does for a wiki nobody has written. Other failures are not.
func TestDefaultBranchOfMissingRemote(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	status := func(code int) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
		}))
		t.Cleanup(srv.Close)
		return srv.URL + "/me/a.wiki.git"
	}
	missing := filepath.Join(t.TempDir(), "missing.git")

	for _, tc := range []struct {
		remote   string
		notFound bool
	}{
		{missing, true},
		{"file://" + missing, true},
		{status(http.StatusNotFound), true},
		{status(http.StatusInternalServerError), false},
		{status(http.StatusUnauthorized), false},
	} {
		_, err := r.DefaultBranch(t.Context(), tc.remote)
		var gerr *git.Error
		if err == nil || !errors.As(err, &gerr) {
			t.Errorf("DefaultBranch(%s) = %v, want a *git.Error", tc.remote, err)
			continue
		}
		if got := errors.Is(err, git.ErrNotFound); got != tc.notFound {
			t.Errorf("DefaultBranch(%s): errors.Is(err, ErrNotFound) = %v, want %v; err = %v", tc.remote, got, tc.notFound, err)
		}
	}
}

// RemoteRefs of a remote that has no repository is ErrNotFound too, so a dry run of the
// archive retention finds nothing to remove at a target not made yet.
func TestRemoteRefsOfMissingRemote(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	missing := filepath.Join(t.TempDir(), "missing.git")

	_, err := r.RemoteRefs(t.Context(), missing, git.RemoteRefsOptions{})

	if !errors.Is(err, git.ErrNotFound) {
		t.Errorf("RemoteRefs(%s) = %v, want ErrNotFound", missing, err)
	}
}
