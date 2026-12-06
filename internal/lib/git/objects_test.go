package git_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// filledBare returns a bare repo fetched from a source with one file, its objects loose, and
// the ID of that file's blob.
func filledBare(t *testing.T, r *git.Runner) (dir, blob string) {
	t.Helper()
	src := gittest.NewRepo(t, r)
	if err := os.WriteFile(filepath.Join(src.Dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src.Git("add", "a.txt")
	src.Commit("one")
	blob = src.Git("rev-parse", "HEAD:a.txt")
	dir = newBare(t, r)
	if err := r.Fetch(t.Context(), dir, src.Dir, []string{"refs/heads/*:refs/heads/*"}, false); err != nil {
		t.Fatal(err)
	}
	return dir, blob
}

func TestFsckPassesAWholeRepo(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir, _ := filledBare(t, r)
	if err := r.Fsck(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
}

// A missing object is reported on fsck's stdout, so the error must carry it.
func TestFsckReportsAMissingObject(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir, blob := filledBare(t, r)
	if err := os.Remove(filepath.Join(dir, "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	err := r.Fsck(t.Context(), dir)
	if err == nil || !strings.Contains(err.Error(), blob) {
		t.Fatalf("Fsck = %v, want an error naming %s", err, blob)
	}
}

func TestReachableObjects(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir, blob := filledBare(t, r)
	main := listRefs(t, r, dir, "")["refs/heads/main"]
	missing := strings.Repeat("0", len(main))

	var got []string
	err := r.ReachableObjects(t.Context(), dir, []string{main, missing}, func(oid string) { got = append(got, oid) })
	if err != nil {
		t.Fatal(err)
	}
	// The commit, its tree and the blob; the missing tip is left out.
	if len(got) != 3 || !slices.Contains(got, main) || !slices.Contains(got, blob) || slices.Contains(got, missing) {
		t.Errorf("ReachableObjects = %v, want the commit %s, its tree and the blob %s", got, main, blob)
	}
}

// fsck repeats the same line for each object of a damaged pack; the error says it once.
func TestFsckSaysEachLineOnce(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	dir, _ := filledBare(t, r)
	if _, err := r.Run(t.Context(), git.Cmd{GitDir: dir, Args: []string{"repack", "-a", "-d", "-q"}}); err != nil {
		t.Fatal(err)
	}
	packs, err := filepath.Glob(filepath.Join(dir, "objects", "pack", "*.pack"))
	if err != nil || len(packs) != 1 {
		t.Fatalf("packs = %v, %v; want one", packs, err)
	}
	// git writes packs read-only.
	if err := os.Chmod(packs[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(packs[0], 40); err != nil {
		t.Fatal(err)
	}
	err = r.Fsck(t.Context(), dir)
	if err == nil {
		t.Fatal("Fsck = nil for a damaged pack")
	}
	lines := strings.Split(err.Error(), "\n")
	if len(slices.Compact(slices.Sorted(slices.Values(lines)))) != len(lines) {
		t.Errorf("Fsck repeats lines:\n%v", err)
	}
}
