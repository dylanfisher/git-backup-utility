package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// TestVerifyAfterARun backs up a repo to a local and a git destination, verifies, then
// damages the cache, the local copy, and moves a branch at the git target, and expects
// verify to report all three.
func TestVerifyAfterARun(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	if err := os.WriteFile(filepath.Join(src.Dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src.Git("add", "a.txt")
	src.Commit("second")
	targets := t.TempDir()
	cfg := map[string]any{
		"sources": []any{map[string]any{"kind": "list", "name": "mine", "repos": []string{src.Dir}}},
		"destinations": []any{
			map[string]any{"kind": "local", "name": "disk", "path": h.dest},
			map[string]any{"kind": "git", "name": "nas", "url": "file://" + targets + "/{host}/{owner}/{name}.git", "init": true},
		},
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h.writeFile(h.config, b)
	if r := h.gbu("run"); r.code != cli.ExitOK {
		t.Fatalf("run: exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
	}

	ok := h.gbu("verify")
	label := h.relPath(src.Dir)
	if ok.code != cli.ExitOK || !strings.Contains(ok.stdout, label+": cache ok") ||
		!strings.Contains(ok.stdout, label+": destination nas ok") || !strings.Contains(ok.stdout, "verify ok:") {
		t.Fatalf("verify: exit %d\nstdout:\n%s\nstderr:\n%s", ok.code, ok.stdout, ok.stderr)
	}

	cache := filepath.Join(h.data, "mirrors", label)
	local := filepath.Join(h.dest, label)
	for _, dir := range []string{cache, local} {
		truncatePack(t, dir)
	}
	target := filepath.Join(targets, label)
	first := h.gitOut(target, "rev-parse", "refs/heads/trunk~1")
	if _, err := h.git.Run(t.Context(), git.Cmd{GitDir: target, Args: []string{"update-ref", "refs/heads/trunk", first}}); err != nil {
		t.Fatal(err)
	}

	bad := h.gbu("verify")
	for _, want := range []string{
		label + ": cache failed:",
		label + ": destination disk failed:",
		label + ": destination nas failed:",
		"refs/heads/trunk is " + first + " here",
		"verify failed: 3 of 3 copies failed",
	} {
		if !strings.Contains(bad.stdout, want) {
			t.Errorf("verify stdout lacks %q", want)
		}
	}
	if bad.code != cli.ExitFailed {
		t.Errorf("verify exit = %d, want %d", bad.code, cli.ExitFailed)
	}
	if t.Failed() {
		t.Logf("stdout:\n%s\nstderr:\n%s", bad.stdout, bad.stderr)
	}
}

// truncatePack cuts the first pack of the repo at dir short.
func truncatePack(t *testing.T, dir string) {
	t.Helper()
	packs, err := filepath.Glob(filepath.Join(dir, "objects", "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("no pack in %s: %v", dir, err)
	}
	// git writes packs read-only.
	if err := os.Chmod(packs[0], 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(packs[0], 40); err != nil {
		t.Fatal(err)
	}
}
