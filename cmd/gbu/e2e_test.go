package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// TestRunTwiceKeepsRewrittenHistory is the plan's end-to-end check for phase 1: two runs with
// a force-push and a deleted branch in between leave the old commits under archive refs at
// the destination.
func TestRunTwiceKeepsRewrittenHistory(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	a, b := h.newSource(), h.newSource()
	oldTrunk := a.Commit("second")
	b.Git("branch", "feature")
	feature := b.Git("rev-parse", "feature")
	entryA, entryB := a.Dir, "file://"+b.Dir
	h.writeConfig([]string{entryA, entryB}, h.dest)

	first := h.gbu("run", "--config", h.config)
	if first.code != cli.ExitOK {
		t.Fatalf("first run: exit %d\nstdout:\n%s\nstderr:\n%s", first.code, first.stdout, first.stderr)
	}
	destA := filepath.Join(h.dest, h.relPath(entryA))
	destB := filepath.Join(h.dest, h.relPath(entryB))
	for _, d := range []string{destA, destB} {
		h.assertClonesTrunk(d)
	}

	// Force-push a: trunk moves to a commit that doesn't contain the old one. Delete b's branch.
	a.Git("reset", "--quiet", "--hard", "HEAD~1")
	newTrunk := a.Commit("rewritten")
	b.Git("branch", "--delete", "--force", "feature")

	second := h.gbu("run", "--config", h.config)
	if second.code != cli.ExitOK {
		t.Fatalf("second run: exit %d\nstdout:\n%s\nstderr:\n%s", second.code, second.stdout, second.stderr)
	}
	t.Logf("second run stdout:\n%s\nstderr:\n%s", second.stdout, second.stderr)

	archive := regexp.MustCompile(`^refs/gbu/archive/\d{8}T\d{6}Z(-\d+)?/refs/heads/(trunk|feature) [0-9a-f]+$`)
	for _, c := range []struct{ dest, branch, old string }{
		{destA, "trunk", oldTrunk},
		{destB, "feature", feature},
	} {
		refs := h.gitOut(c.dest, "for-each-ref", "--format=%(refname) %(objectname)", "refs/gbu/archive/")
		if !archive.MatchString(refs) || !strings.HasSuffix(refs, "/refs/heads/"+c.branch+" "+c.old) {
			t.Errorf("%s archive refs = %q, want refs/heads/%s at %s", c.dest, refs, c.branch, c.old)
		}
		if in := h.gitOut(c.dest, "for-each-ref", "refs/gbu/incoming/"); in != "" {
			t.Errorf("%s has staging refs: %q", c.dest, in)
		}
		if !strings.Contains(second.stdout, "archived refs/heads/"+c.branch) {
			t.Errorf("summary doesn't mention archiving refs/heads/%s:\n%s", c.branch, second.stdout)
		}
	}
	if got := h.gitOut(destA, "rev-parse", "refs/heads/trunk"); got != newTrunk {
		t.Errorf("destination trunk = %s, want the rewritten %s", got, newTrunk)
	}
	if got := h.gitOut(destB, "for-each-ref", "refs/heads/feature"); got != "" {
		t.Errorf("destination still has the deleted branch: %q", got)
	}
	for _, dir := range []string{h.state, h.data, filepath.Join(h.data, "mirrors")} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Errorf("%s mode = %v, want 0700", dir, perm)
		}
	}
	if !exists(filepath.Join(h.state, cli.StateFile)) {
		t.Errorf("no run state in %s", h.state)
	}
	if !exists(filepath.Join(h.data, "mirrors", h.relPath(entryA))) {
		t.Errorf("no cache repo for %s under %s", entryA, h.data)
	}
}

// assertClonesTrunk clones the bare repo at dir and checks that the clone is on trunk.
func (h *home) assertClonesTrunk(dir string) {
	h.t.Helper()
	work := filepath.Join(h.t.TempDir(), "clone")
	if _, err := h.git.Run(h.t.Context(), git.Cmd{Args: []string{"clone", "--quiet", dir, work}}); err != nil {
		h.t.Fatalf("clone %s: %v", dir, err)
	}
	out, err := h.git.Run(h.t.Context(), git.Cmd{Dir: work, Args: []string{"symbolic-ref", "--short", "HEAD"}})
	if err != nil {
		h.t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "trunk" {
		h.t.Errorf("clone of %s is on %q, want trunk", dir, got)
	}
}

// TestInitThenRun is the first-use path: init writes the default file, the user uncomments an
// example and edits it, and run backs up.
func TestInitThenRun(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()

	res := h.gbu("init")
	if res.code != cli.ExitOK {
		t.Fatalf("init: exit %d, stderr %s", res.code, res.stderr)
	}
	if !strings.Contains(res.stdout, h.config) {
		t.Errorf("init stdout = %q, want the path it wrote", res.stdout)
	}
	body, err := os.ReadFile(h.config)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(body), `"sources": [`,
		`"sources": [{"kind": "list", "name": "mine", "repos": ["`+src.Dir+`"]},`, 1)
	edited = strings.Replace(edited, `"destinations": [`,
		`"destinations": [{"kind": "local", "name": "disk", "path": "`+h.dest+`"},`, 1)
	h.writeFile(h.config, []byte(edited))

	res = h.gbu("run")
	if res.code != cli.ExitOK {
		t.Fatalf("run: exit %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	h.assertClonesTrunk(filepath.Join(h.dest, h.relPath(src.Dir)))
}

// A git destination with init creates its target on the first run, and after a branch is
// deleted upstream the target keeps it only under an archive ref.
func TestRunPushesToAGitDestination(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	src.Git("branch", "feature")
	feature := src.Git("rev-parse", "feature")
	h.writeFile(h.config, []byte(`{
  "sources": [{"kind": "list", "name": "mine", "repos": ["`+src.Dir+`"]}],
  "destinations": [{"kind": "git", "name": "nas", "init": true,
                    "url": "file://`+h.dest+`/{host}/{owner}/{name}.git"}],
}`))
	target := filepath.Join(h.dest, h.relPath(src.Dir))

	for i := range 2 {
		if i == 1 {
			src.Git("branch", "--delete", "--force", "feature")
		}
		res := h.gbu("run")
		if res.code != cli.ExitOK {
			t.Fatalf("run %d: exit %d\nstdout:\n%s\nstderr:\n%s", i+1, res.code, res.stdout, res.stderr)
		}
	}

	h.assertClonesTrunk(target)
	if got := h.gitOut(target, "for-each-ref", "refs/heads/feature", "refs/gbu/incoming/"); got != "" {
		t.Errorf("target still has %q", got)
	}
	refs := h.gitOut(target, "for-each-ref", "--format=%(refname) %(objectname)", "refs/gbu/archive/")
	if !strings.HasSuffix(refs, "/refs/heads/feature "+feature) {
		t.Errorf("target archive refs = %q, want refs/heads/feature at %s", refs, feature)
	}
}
