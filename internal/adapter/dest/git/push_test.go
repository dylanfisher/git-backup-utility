package git_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gitdest "github.com/dylanfisher/git-backup-utility/internal/adapter/dest/git"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// stamp0 is the archive directory the fixture's clock gives a destination's own archive refs.
const stamp0 = core.RefsArchive + "20261205T090000Z/"

// pushed creates the target, pushes f.repo to it once, and returns the destination and the
// target's path.
func (f *fixture) pushed(t *testing.T) (*gitdest.Destination, string) {
	t.Helper()
	d, target := f.dest(t, true)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	return d, target
}

// writeHook installs a pre-receive hook in the bare repo at gitDir.
func writeHook(t *testing.T, gitDir, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(gitDir, "hooks", "pre-receive"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The cache below is the same repo throughout but never archives, so each change reaches the
// target with no archive from the cache, and the target must decide for itself.

func TestUpdateArchivesAMovedTag(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushed(t)
	old := f.refs(t, target, "refs/tags/")["refs/tags/v1"]
	f.src.Git("tag", "--force", "v1")
	f.sync(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	got := f.refs(t, target, "")
	if got[stamp0+"refs/tags/v1"] != old || got["refs/tags/v1"] != f.refs(t, f.cache, "")["refs/tags/v1"] {
		t.Errorf("target refs = %v, want v1 moved and its old object %s under %s", got, old, stamp0)
	}
}

func TestUpdateArchivesAForcePushedBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushed(t)
	old := f.refs(t, target, "")["refs/heads/trunk"]
	f.src.Git("commit", "--quiet", "--amend", "--allow-empty", "--message=two, rewritten")
	f.sync(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := f.refs(t, target, ""), f.withArchives(t, map[string]string{stamp0 + "refs/heads/trunk": old}); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
}

func TestUpdateDoesNotArchiveAFastForward(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushed(t)
	f.src.Commit("three")
	f.sync(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v, with no new archive ref", got, want)
	}
}

// withArchives returns the refs a target should hold plus the archive refs it made itself.
func (f *fixture) withArchives(t *testing.T, own map[string]string) map[string]string {
	t.Helper()
	want := f.wantRefs(t)
	maps.Copy(want, own)
	return want
}

// When the second push fails, the target's branches stay as they were, and the archive refs
// the first push added are reused by the next update instead of being made again.
func TestUpdateAfterAFailedMirrorPushReusesItsArchives(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushed(t)
	before := f.refs(t, target, "refs/heads/")
	old := before["refs/heads/trunk"]
	f.src.Git("commit", "--quiet", "--amend", "--allow-empty", "--message=two, rewritten")
	f.sync(t)
	writeHook(t, target, "grep -q ' refs/heads/' && { echo no branches today >&2; exit 1; }\nexit 0\n")

	if err := d.Update(t.Context(), f.repo, f.cache); err == nil || !strings.Contains(err.Error(), "no branches today") {
		t.Fatalf("Update = %v, want the hook's refusal", err)
	}
	if got := f.refs(t, target, "refs/heads/"); !maps.Equal(got, before) {
		t.Errorf("after the failed push, target branches = %v, want them unchanged at %v", got, before)
	}
	if got := f.refs(t, target, "")[stamp0+"refs/heads/trunk"]; got != old {
		t.Fatalf("after the failed push, the archive of trunk is %q, want %s", got, old)
	}

	writeHook(t, target, "exit 0\n")
	f.clk.Advance(time.Hour)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := f.refs(t, target, ""), f.withArchives(t, map[string]string{stamp0 + "refs/heads/trunk": old}); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v, with no second archive of trunk", got, want)
	}
}

// A first update after a rebuild can archive thousands of refs; each git call takes at most a
// batch of refspecs, so none outgrows the argument limit. Every archive batch lands before the
// branches move.
func TestUpdatePushesArchivesInBatches(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const branches = 5
	for i := range branches {
		f.src.Git("branch", fmt.Sprintf("b%d", i))
	}
	f.sync(t)
	d, target := f.pushed(t)
	gitdest.SetBatch(d, 2)
	log := filepath.Join(t.TempDir(), "pushes")
	// Logs, per push, how many archive refs and how many other refs it updates.
	writeHook(t, target, `a=0; o=0
while read old new ref; do case $ref in refs/gbu/archive/*) a=$((a+1));; *) o=$((o+1));; esac; done
echo "$a $o" >> '`+log+"'\n")
	for i := range branches {
		f.src.Git("branch", "--delete", "--force", fmt.Sprintf("b%d", i))
	}
	f.cache = f.cache[:len(f.cache)-len(".git")] + "-rebuilt.git"
	if err := f.r.Init(t.Context(), f.cache, git.InitOptions{}); err != nil {
		t.Fatal(err)
	}
	f.sync(t)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	pushes := strings.Split(strings.TrimSpace(string(out)), "\n")
	// Push 1: the five archives, two at a time, alone. Push 2: the branches, last.
	want := []string{"2 0", "2 0", "1 0", fmt.Sprintf("0 %d", branches)}
	if strings.Join(pushes, ",") != strings.Join(want, ",") {
		t.Errorf("pushes (archive refs, other refs) = %q, want %q", pushes, want)
	}
	for i := range branches {
		if _, ok := f.refs(t, target, "")[fmt.Sprintf("%srefs/heads/b%d", stamp0, i)]; !ok {
			t.Errorf("target lacks the archive of b%d", i)
		}
	}
}

// A literal % in a name stays in the folder name: git decodes a URL's path, so Expand encodes
// it, and a%41b must not become aAb.
func TestUpdateKeepsAPercentInTheName(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.repo.Name = "a%41b"
	d, _ := f.dest(t, true)

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(f.root, "example.com", "me", "a%41b.git")
	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("refs at %s = %v, want %v", target, got, want)
	}
}

// A scp-style host:path target goes through the user's ssh command, here a stand-in that runs
// the remote command locally, and takes its path as written: a space stays a space.
func TestUpdatePushesToAScpStyleTarget(t *testing.T) {
	f := newFixture(t)
	useFakeSSH(t)
	tmpl, err := git.ParseRemoteTemplate("nas:" + f.root + "/{owner}/{name}.git")
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Name = "my repo"
	target := filepath.Join(f.root, "me", "my repo.git")
	f.newTarget(t, target)

	if err := gitdest.New("nas", tmpl, false, core.Auth{}, nil, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	if got, want := f.refs(t, target, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
}

// A push carries notes and any other namespace, but never pull request refs: a host with pull
// requests keeps refs/pull/ for itself and refuses the whole push. The target's own are left
// alone too, and verify counts neither side's.
func TestUpdatePushesOtherRefsAndLeavesPullRefsAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	d, target := f.pushed(t)
	trunk := f.refs(t, f.cache, "")["refs/heads/trunk"]
	f.update(t,
		git.RefUpdate{Ref: "refs/notes/commits", New: trunk},
		git.RefUpdate{Ref: "refs/pull/1/head", New: trunk},
	)
	if err := f.r.UpdateRefs(t.Context(), target, []git.RefUpdate{{Ref: "refs/pull/9/head", New: trunk}}); err != nil {
		t.Fatal(err)
	}

	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	want := f.wantRefs(t)
	delete(want, "refs/pull/1/head")
	want["refs/pull/9/head"] = trunk
	if got := f.refs(t, target, ""); !maps.Equal(got, want) {
		t.Errorf("target refs = %v, want %v", got, want)
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Errorf("Verify = %v, want nil", err)
	}

	// Notes deleted upstream are archived at the target and pruned, like a branch.
	f.update(t, git.RefUpdate{Ref: "refs/notes/commits"})
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	got := f.refs(t, target, "")
	if _, ok := got["refs/notes/commits"]; ok || got[stamp0+"refs/notes/commits"] != trunk {
		t.Errorf("target refs = %v, want the notes pruned and kept under %s", got, stamp0)
	}
}
