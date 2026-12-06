package git_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// packs returns the names of the pack files of the repo at gitDir, sorted.
func packs(t *testing.T, gitDir string) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(gitDir, "objects", "pack", "pack-*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		names[i] = filepath.Base(n)
	}
	return names
}

// fetchPacks fills a new bare repo from src in n fetches of one commit each, so it holds n
// packs, and returns the repo.
func fetchPacks(t *testing.T, r *git.Runner, src *gittest.Repo, n int) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "cache.git")
	// The cache's settings: without the first two, a fetch may repack on its own.
	cfg := []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "maintenance.auto", Value: "false"}, {Key: "fetch.unpackLimit", Value: "1"}}
	if err := r.Init(t.Context(), repo, git.InitOptions{Config: cfg}); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		src.Commit("commit " + string(rune('a'+i)))
		if err := r.Fetch(t.Context(), repo, src.Dir, []string{"+refs/heads/*:refs/heads/*"}, false); err != nil {
			t.Fatal(err)
		}
	}
	return repo
}

// A repack combines packs of the same size, keeps every object, unreachable ones included,
// and leaves no loose object behind.
func TestRepackCombinesPacksAndKeepsEveryObject(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	repo := fetchPacks(t, r, src, 4)
	out, err := r.Run(t.Context(), git.Cmd{GitDir: repo, Args: []string{"hash-object", "-w", "--stdin"}, Stdin: strings.NewReader("unreachable\n")})
	if err != nil {
		t.Fatal(err)
	}
	loose := strings.TrimSpace(string(out))
	before := packs(t, repo)

	if err := r.Repack(t.Context(), repo); err != nil {
		t.Fatal(err)
	}

	after := packs(t, repo)
	if len(after) >= len(before) {
		t.Errorf("packs after the repack = %v, want fewer than %v", after, before)
	}
	if missing, err := r.MissingObjects(t.Context(), repo, []string{loose}); err != nil || len(missing) != 0 {
		t.Errorf("MissingObjects(the unreachable blob) = %v, %v; want it kept", missing, err)
	}
	if dirs, err := filepath.Glob(filepath.Join(repo, "objects", "??")); err != nil || len(dirs) != 0 {
		t.Errorf("loose objects left after the repack: %v", dirs)
	}
	if err := r.Fsck(t.Context(), repo); err != nil {
		t.Errorf("fsck after the repack: %v", err)
	}
}

// MissingObjects says which of a list of objects the repo lacks.
func TestMissingObjects(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	repo := fetchPacks(t, r, src, 1)
	head := src.Git("rev-parse", "HEAD")
	tree := src.Git("rev-parse", "HEAD^{tree}")
	absent := strings.Repeat("0", len(head)-1) + "1"

	missing, err := r.MissingObjects(t.Context(), repo, []string{head, absent, tree})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(missing, []string{absent}) {
		t.Errorf("MissingObjects = %v, want only %s", missing, absent)
	}
	if missing, err := r.MissingObjects(t.Context(), repo, nil); err != nil || missing != nil {
		t.Errorf("MissingObjects(nil) = %v, %v; want nothing", missing, err)
	}
}
