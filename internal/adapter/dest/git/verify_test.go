package git_test

import (
	"os"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

func TestVerifyPassesAFreshTarget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyReportsAMovedRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, false)
	f.newTarget(t, target)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	v1 := f.refs(t, target, "refs/tags/")["refs/tags/v1"]
	if err := f.r.UpdateRefs(t.Context(), target, []git.RefUpdate{{Ref: "refs/heads/trunk", New: v1}}); err != nil {
		t.Fatal(err)
	}
	err := d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "refs/heads/trunk is "+v1+" here") || !strings.Contains(err.Error(), "git destination nas") {
		t.Fatalf("Verify = %v, want it to name the moved branch and the destination", err)
	}
}

// A missing target is a problem, and Verify never creates one, even with init.
func TestVerifyReportsAMissingTargetAndCreatesNone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.dest(t, true)
	if err := d.Verify(t.Context(), f.repo, f.cache); err == nil {
		t.Fatal("Verify = nil for a missing target")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("Verify made the target: %v", err)
	}
}
