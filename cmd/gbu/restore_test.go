package main

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// TestRestoreRoundTrip is the plan's check for step 4c through the real command line: two runs
// back a repo up to a local and a git destination, with a branch deleted in between, and a
// restore from each holds the source's refs and the archive refs, passes git fsck, and has
// the source's default branch checked out. The s3 round trip runs against the S3 fake in the
// s3 package's tests.
func TestRestoreRoundTrip(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	src.Git("branch", "feature")
	feature := src.Git("rev-parse", "feature")
	gitRoot := filepath.Join(t.TempDir(), "nas")
	h.writeFile(h.config, []byte(`{
  "sources": [{"kind": "list", "name": "mine", "repos": ["`+src.Dir+`"]}],
  "destinations": [
    {"kind": "local", "name": "disk", "path": "`+h.dest+`"},
    {"kind": "git", "name": "nas", "init": true, "url": "file://`+gitRoot+`/{host}/{owner}/{name}.git"},
  ],
}`))
	for i := range 2 {
		if i == 1 {
			src.Git("branch", "--delete", "--force", "feature")
			src.Commit("after")
		}
		if res := h.gbu("run"); res.code != cli.ExitOK {
			t.Fatalf("run %d: exit %d\nstdout:\n%s\nstderr:\n%s", i+1, res.code, res.stdout, res.stderr)
		}
	}
	rel := h.relPath(src.Dir)

	// The source's refs, plus the archive refs the cache made: what every restore must hold.
	want := refMap(src.Git("for-each-ref", "--format=%(objectname) %(refname)"))
	maps.Copy(want, refMap(h.gitOut(filepath.Join(h.data, "mirrors", rel), "for-each-ref", "--format=%(objectname) %(refname)", core.RefsArchive)))
	if !slices.Contains(slices.Collect(maps.Values(want)), feature) {
		t.Fatalf("no archive ref keeps the deleted branch: %v", want)
	}

	for _, from := range []string{"disk", "nas"} {
		to := filepath.Join(t.TempDir(), "restored")
		res := h.gbu("restore", rel, "--to", to, "--from", from)
		if res.code != cli.ExitOK {
			t.Fatalf("restore from %s: exit %d\nstdout:\n%s\nstderr:\n%s", from, res.code, res.stdout, res.stderr)
		}
		gitDir := filepath.Join(to, ".git")
		if got := refMap(h.gitOut(gitDir, "for-each-ref", "--format=%(objectname) %(refname)")); !maps.Equal(got, want) {
			t.Errorf("restore from %s: refs = %v\nwant %v", from, got, want)
		}
		h.gitOut(gitDir, "fsck", "--strict")
		if head := h.gitOut(gitDir, "symbolic-ref", "HEAD"); head != "refs/heads/trunk" {
			t.Errorf("restore from %s: HEAD = %s, want trunk", from, head)
		}
		if st := h.gitOut(gitDir, "--work-tree="+to, "status", "--porcelain"); st != "" {
			t.Errorf("restore from %s: work tree not clean: %q", from, st)
		}
	}
}

// refMap reads for-each-ref's "<object> <ref>" lines.
func refMap(out string) map[string]string {
	refs := map[string]string{}
	for line := range strings.Lines(out) {
		oid, ref, _ := strings.Cut(strings.TrimSpace(line), " ")
		refs[ref] = oid
	}
	return refs
}
