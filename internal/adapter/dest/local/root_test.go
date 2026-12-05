package local_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
)

func TestUpdateRefusesAMissingRootAndCreatesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	share := filepath.Join(t.TempDir(), "share")
	root := filepath.Join(share, "git")

	err := local.New("nas", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache)

	if err == nil {
		t.Fatal("Update succeeded with a missing root, want an error")
	}
	if msg := err.Error(); !strings.Contains(msg, "nas") || !strings.Contains(msg, root) || !strings.Contains(msg, "mounted") {
		t.Errorf("error %q doesn't name the destination and its root, or ask whether the share is mounted", msg)
	}
	if _, err := os.Stat(share); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Update created %s or failed to check it: %v", share, err)
	}
}

func TestUpdateRefusesARootThatIsAFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(root, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := local.New("nas", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err == nil {
		t.Fatal("Update succeeded with a root that is a file, want an error")
	}
	assertOnly(t, filepath.Dir(root), "file")
	if info, err := os.Stat(root); err != nil || info.Size() != 0 {
		t.Errorf("Update changed the file at the root: %v, %v", info, err)
	}
}

func TestUpdateRefusesADanglingSymlinkRoot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "share")
	root := filepath.Join(dir, "root")
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}

	err := local.New("nas", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), "mounted") {
		t.Fatalf("Update = %v, want the missing-root error", err)
	}
	assertOnly(t, dir, "root")
}

func TestUpdateFailsOnAFileBelowTheRoot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "example.com"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache)

	rel := f.mustPath(t)
	if err == nil || !strings.Contains(err.Error(), "disk") || !strings.Contains(err.Error(), rel) {
		t.Fatalf("Update = %v, want an error naming the destination and %s", err, rel)
	}
	assertOnly(t, root, "example.com")
}

// assertOnly fails the test unless dir holds exactly the one entry name.
func assertOnly(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("%s holds %v, want only %s", dir, entries, name)
	}
}

func TestUpdateRefusesAnUnsafeRepoPath(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	f.repo.Owner = ".."

	err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache)

	if err == nil || !strings.Contains(err.Error(), "disk") {
		t.Fatalf("Update = %v, want an error naming the destination", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Update created %v in the root", entries)
	}
}
