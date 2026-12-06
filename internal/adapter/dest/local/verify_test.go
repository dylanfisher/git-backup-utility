package local_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// updated returns a destination that has just updated f.repo, and the copy's path.
func updated(t *testing.T, f *fixture) (*local.Destination, string) {
	t.Helper()
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	return d, filepath.Join(root, f.mustPath(t))
}

func TestVerifyPassesAFreshCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, _ := updated(t, f)
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyReportsACorruptCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, dir := updated(t, f)
	packs, err := filepath.Glob(filepath.Join(dir, "objects", "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("no pack in the copy: %v", err)
	}
	// git writes packs read-only.
	if err := os.Chmod(packs[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(packs[0], 40); err != nil {
		t.Fatal(err)
	}
	err = d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "git fsck") || !strings.Contains(err.Error(), "local destination disk") {
		t.Fatalf("Verify = %v, want fsck's error, naming the destination", err)
	}
}

func TestVerifyReportsAMovedRef(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, dir := updated(t, f)
	v1 := f.refs(t, dir, "refs/tags/")["refs/tags/v1"]
	if err := f.r.UpdateRefs(t.Context(), dir, []git.RefUpdate{{Ref: "refs/heads/trunk", New: v1}}); err != nil {
		t.Fatal(err)
	}
	err := d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "refs/heads/trunk is "+v1+" here") {
		t.Fatalf("Verify = %v, want it to name the moved branch", err)
	}
}

func TestVerifyReportsAMissingCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d := local.New("disk", t.TempDir(), f.r, f.clk)
	err := d.Verify(t.Context(), f.repo, f.cache)
	if err == nil || !strings.Contains(err.Error(), "no copy") {
		t.Fatalf("Verify = %v, want no copy", err)
	}
}
