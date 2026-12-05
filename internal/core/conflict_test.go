package core_test

import (
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// Two listings at one cache path with different clone URLs: the first is backed up, the second
// fails the run, and its error names both URLs without their userinfo.
func TestRunConflictingURLsFailTheSecondListing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	other := f.repo()
	other.CloneURL = "https://me:s3cret@example.com/o/up.git"

	s := f.runWith(f.options(coretest.NewSource("a", f.repo()), coretest.NewSource("b", other)))

	if len(s.Repos) != 2 || s.Repos[0].Status != core.StatusOK || s.Repos[1].Status != core.StatusFailed {
		t.Fatalf("repos = %+v, want the first ok and the second failed", s.Repos)
	}
	msg := s.Repos[1].Err.Error()
	for _, want := range []string{f.up.Dir, "https://example.com/o/up.git"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q doesn't name %s", msg, want)
		}
	}
	if strings.Contains(msg, "s3cret") || strings.Contains(msg, "me:") {
		t.Errorf("error %q shows the URL's userinfo", msg)
	}
	if s.Repos[1].Sources[0] != "b" || s.Repos[1].Destinations[0].Status != core.StatusSkipped {
		t.Errorf("conflicting listing = %+v, want source b with its destination skipped", s.Repos[1])
	}
	if !s.Failed() {
		t.Error("Failed() = false, want true")
	}
	if n := len(f.dst.Calls()); n != 1 {
		t.Errorf("destination updated %d times, want 1", n)
	}
}

// Cache paths that differ only in letter case are one folder on a case-insensitive disk, so
// the second listing is the same conflict, even with the same clone URL.
func TestRunCaseOnlyPathDifferenceIsAConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	upper := f.repo()
	upper.Name = "UP"

	s := f.runWith(f.options(coretest.NewSource("src", f.repo(), upper)))

	if len(s.Repos) != 2 || s.Repos[0].Status != core.StatusOK || s.Repos[1].Status != core.StatusFailed {
		t.Fatalf("repos = %+v, want the first ok and the second failed", s.Repos)
	}
	if !s.Failed() {
		t.Error("Failed() = false, want true")
	}
}

func TestWithoutUserinfo(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://me:pa/ss@example.com/o/r.git": "https://example.com/o/r.git",
		"https://example.com/o/r.git":          "https://example.com/o/r.git",
		"git@example.com:o/r.git":              "example.com:o/r.git",
		"/srv/git/o/r.git":                     "/srv/git/o/r.git",
		"/srv/a@b/r.git":                       "/srv/a@b/r.git",
	} {
		if got := core.WithoutUserinfo(in); got != want {
			t.Errorf("WithoutUserinfo(%q) = %q, want %q", in, got, want)
		}
	}
}
