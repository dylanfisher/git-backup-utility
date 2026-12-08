package core_test

import (
	"maps"
	"os"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestRunForcePushArchivesOldCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	old := f.up.Commit("one")
	f.run()

	f.up.Git("commit", "--amend", "--allow-empty", "--message=rewritten")
	rewritten := f.up.Git("rev-parse", "HEAD")
	s := f.run()

	want := map[string]string{"refs/heads/main": rewritten, stamp0 + "refs/heads/main": old}
	if got := f.refs("refs/heads/"); got["refs/heads/main"] != rewritten {
		t.Errorf("main = %v, want %s", got, rewritten)
	}
	if got := f.refs(core.RefsArchive); !maps.Equal(got, map[string]string{stamp0 + "refs/heads/main": old}) {
		t.Errorf("archive refs = %v, want %v", got, want)
	}
	wantArchived := []core.ArchivedRef{{Ref: "refs/heads/main", Archive: stamp0 + "refs/heads/main", Object: old}}
	if got := s.Repos[0].Archived; len(got) != 1 || got[0] != wantArchived[0] {
		t.Errorf("summary Archived = %v, want %v", got, wantArchived)
	}
}

func TestRunFastForwardArchivesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	two := f.up.Commit("two")
	s := f.run()

	if got := f.refs("refs/heads/")["refs/heads/main"]; got != two {
		t.Errorf("main = %s, want %s", got, two)
	}
	if got := f.refs(core.RefsArchive); len(got) != 0 {
		t.Errorf("archive refs = %v, want none for a fast-forward", got)
	}
	if s.Repos[0].Changed != 1 {
		t.Errorf("Changed = %d, want 1", s.Repos[0].Changed)
	}
}

func TestRunDeletedBranchIsArchived(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("branch", "feature")
	f.run()

	f.up.Git("branch", "--delete", "--force", "feature")
	f.run()

	if _, ok := f.refs("refs/heads/")["refs/heads/feature"]; ok {
		t.Error("feature is still live after upstream deleted it")
	}
	if got := f.refs(core.RefsArchive)[stamp0+"refs/heads/feature"]; got != one {
		t.Errorf("archived feature = %q, want %s", got, one)
	}
}

// An upstream whose every branch was deleted is not a failed fetch: each branch is archived.
func TestRunEmptiedUpstreamArchivesEveryBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("branch", "feature")
	f.run()

	f.up.Git("update-ref", "-d", "refs/heads/main")
	f.up.Git("update-ref", "-d", "refs/heads/feature")
	f.run()

	if got := f.refs("refs/heads/"); len(got) != 0 {
		t.Errorf("live branches = %v, want none", got)
	}
	want := map[string]string{stamp0 + "refs/heads/main": one, stamp0 + "refs/heads/feature": one}
	if got := f.refs(core.RefsArchive); !maps.Equal(got, want) {
		t.Errorf("archive refs = %v, want %v", got, want)
	}
}

// A failed fetch is never read as every branch deleted upstream: the live refs stay, and
// nothing is archived.
func TestRunFailedFetchChangesNoRefs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	before := f.kept()
	if err := os.RemoveAll(f.up.Dir); err != nil {
		t.Fatal(err)
	}
	// With the default branch known, the fetch is the step that fails.
	repo := f.repo()
	repo.DefaultBranch = "main"

	s := f.runWith(f.options(coretest.NewSource("src", repo)))

	if s.Repos[0].Status != core.StatusFailed {
		t.Errorf("status = %s, want failed", s.Repos[0].Status)
	}
	if after := f.kept(); !maps.Equal(before, after) {
		t.Errorf("refs changed from %v to %v", before, after)
	}
}

// A run that stops after the staged fetch, as a crash would, leaves the live refs where they
// were, so the old commit keeps its ref, and the next run archives it.
func TestCrashBeforeTransactionLosesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	old := f.up.Commit("one")
	f.run()
	f.up.Git("commit", "--amend", "--allow-empty", "--message=rewritten")
	rewritten := f.up.Git("rev-parse", "HEAD")

	c := core.NewCache(f.git, f.clock)
	if _, err := c.Stage(t.Context(), f.repo(), f.cacheDir()); err != nil {
		t.Fatal(err)
	}
	if got := f.refs("refs/heads/")["refs/heads/main"]; got != old {
		t.Fatalf("after the staged fetch alone, main = %s, want the old %s", got, old)
	}
	if got := f.refs(core.RefsIncoming)[core.RefsIncoming+"heads/main"]; got != rewritten {
		t.Fatalf("staged main = %s, want %s", got, rewritten)
	}

	f.run()
	if got := f.refs(core.RefsArchive)[stamp0+"refs/heads/main"]; got != old {
		t.Errorf("archived main = %q, want %s", got, old)
	}
	if got := f.refs("refs/heads/")["refs/heads/main"]; got != rewritten {
		t.Errorf("main = %s, want %s", got, rewritten)
	}
}

// A run that stops after the transaction leaves staging equal to the live refs, so the next
// run changes nothing.
func TestCrashAfterTransactionIsANoOp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	f.up.Git("commit", "--amend", "--allow-empty", "--message=rewritten")

	c := core.NewCache(f.git, f.clock)
	if _, err := c.Stage(t.Context(), f.repo(), f.cacheDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(t.Context(), f.cacheDir()); err != nil {
		t.Fatal(err)
	}
	before := f.kept()

	s := f.run()
	if r := s.Repos[0]; r.Changed != 0 || len(r.Archived) != 0 {
		t.Errorf("Changed = %d, Archived = %v, want nothing", r.Changed, r.Archived)
	}
	if after := f.kept(); !maps.Equal(before, after) {
		t.Errorf("refs changed from %v to %v", before, after)
	}
}

// Moved and deleted tags are archived whatever they point at: a commit, a tag object, a tree
// or a blob. None of them fails the repo.
func TestRunArchivesMovedAndDeletedTags(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	tree := f.up.Git("rev-parse", "HEAD^{tree}")
	f.up.Git("tag", "light")
	f.up.Git("tag", "--annotate", "--message=v1", "annotated")
	f.up.Git("tag", "gone")
	f.up.Git("tag", "tree", tree)
	annotated := f.up.Git("rev-parse", "refs/tags/annotated")
	f.run()

	f.up.Commit("two")
	f.up.Git("tag", "--force", "light")
	f.up.Git("tag", "--force", "--annotate", "--message=v1 again", "annotated")
	f.up.Git("tag", "--delete", "gone")
	blob := f.up.Git("hash-object", "-w", "--stdin")
	f.up.Git("tag", "--force", "tree", blob)
	f.run()

	want := map[string]string{
		stamp0 + "refs/tags/light":     one,
		stamp0 + "refs/tags/annotated": annotated,
		stamp0 + "refs/tags/gone":      one,
		stamp0 + "refs/tags/tree":      tree,
	}
	if got := f.refs(core.RefsArchive); !maps.Equal(got, want) {
		t.Errorf("archive refs = %v, want %v", got, want)
	}
	if got := f.refs("refs/tags/")["refs/tags/tree"]; got != blob {
		t.Errorf("tag tree = %s, want the blob %s", got, blob)
	}
}

// Runs in the same second, here with the clock standing still, each archive into a directory
// of their own, including a branch archived where an earlier archive holds a file of the same
// name as one of its directories.
func TestRunArchivesInTheSameSecondDontCollide(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.up.Commit("one")
	f.up.Git("branch", "a")
	f.run()

	f.up.Git("commit", "--amend", "--allow-empty", "--message=second")
	second := f.up.Git("rev-parse", "HEAD")
	f.up.Git("branch", "--delete", "--force", "a")
	f.run()

	f.up.Git("commit", "--amend", "--allow-empty", "--message=third")
	f.up.Git("branch", "a/b")
	f.run()
	f.up.Git("branch", "--delete", "--force", "a/b")
	f.run()

	want := map[string]string{
		stamp0 + "refs/heads/main":                                first,
		stamp0 + "refs/heads/a":                                   first,
		core.RefsArchive + "20261205T090000Z-001/refs/heads/main": second,
		core.RefsArchive + "20261205T090000Z-002/refs/heads/a/b":  f.up.Git("rev-parse", "HEAD"),
	}
	if got := f.refs(core.RefsArchive); !maps.Equal(got, want) {
		t.Errorf("archive refs = %v, want %v", got, want)
	}
}

// A branch deleted upstream and replaced by one that uses its name as a directory, and the
// reverse, which git can't apply in one transaction, is applied and archived.
func TestRunBranchReplacedByDirectory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("branch", "a")
	f.run()

	f.up.Git("branch", "--delete", "--force", "a")
	f.up.Git("branch", "a/b")
	f.run()

	if got := f.refs("refs/heads/a"); !maps.Equal(got, map[string]string{"refs/heads/a/b": one}) {
		t.Errorf("live refs under a = %v, want only a/b", got)
	}
	if got := f.refs(core.RefsArchive)[stamp0+"refs/heads/a"]; got != one {
		t.Errorf("archived a = %q, want %s", got, one)
	}

	f.clock.Advance(time.Second)
	f.up.Git("branch", "--delete", "--force", "a/b")
	f.up.Git("branch", "a")
	f.run()

	if got := f.refs("refs/heads/a"); !maps.Equal(got, map[string]string{"refs/heads/a": one}) {
		t.Errorf("live refs under a = %v, want only a", got)
	}
	if got := f.refs(core.RefsArchive)[core.RefsArchive+"20261205T090001Z/refs/heads/a/b"]; got != one {
		t.Errorf("archived a/b = %q, want %s", got, one)
	}
}

// Every ref of the remote is backed up, not only branches and tags: notes and any namespace
// someone pushed. The remote's pull request refs and its own refs/gbu/ are left out.
func TestRunBacksUpEveryRefNamespace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	for _, ref := range []string{
		"refs/notes/commits", "refs/meta/config", "refs/pull/1/head", "refs/pull/1/merge",
		core.RefsArchive + "20200101T000000Z/refs/heads/theirs", core.RefsIncoming + "heads/theirs",
	} {
		f.up.Git("update-ref", ref, one)
	}

	f.run()

	want := map[string]string{"refs/heads/main": one, "refs/notes/commits": one, "refs/meta/config": one}
	if got := f.kept(); !maps.Equal(got, want) {
		t.Errorf("cache refs = %v, want %v", got, want)
	}
}

// A ref outside the branches is archived by the same rules: a fast-forward keeps nothing, a
// rewrite and a deletion keep the old commit.
func TestRunArchivesOtherRefsLikeBranches(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("update-ref", "refs/notes/commits", one)
	f.up.Git("update-ref", "refs/meta/config", one)
	f.run()

	two := f.up.Commit("two")
	f.up.Git("update-ref", "refs/notes/commits", two)
	f.run()
	if got := f.refs(core.RefsArchive); len(got) != 0 {
		t.Fatalf("archive refs = %v, want none for fast-forwarded notes", got)
	}

	f.up.Git("update-ref", "refs/notes/commits", one)
	f.up.Git("update-ref", "-d", "refs/meta/config")
	f.run()

	want := map[string]string{
		"refs/heads/main": two, "refs/notes/commits": one,
		stamp0 + "refs/notes/commits": two, stamp0 + "refs/meta/config": one,
	}
	if got := f.kept(); !maps.Equal(got, want) {
		t.Errorf("cache refs = %v, want %v", got, want)
	}
}

// A repo that asks for pull requests gets each one's head and never GitHub's trial merge. When
// it stops asking, the heads it has stay as they are: they are no longer fetched, which is not
// the same as deleted upstream.
func TestRunBacksUpPullHeadsWhenAsked(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("update-ref", "refs/pull/1/head", one)
	f.up.Git("update-ref", "refs/pull/1/merge", one)
	repo := f.repo()
	repo.Pulls = true

	if s := f.runWith(f.options(coretest.NewSource("src", repo))); s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}

	want := map[string]string{"refs/heads/main": one, "refs/pull/1/head": one}
	if got := f.kept(); !maps.Equal(got, want) {
		t.Fatalf("cache refs = %v, want %v", got, want)
	}

	f.run()

	if got := f.kept(); !maps.Equal(got, want) {
		t.Errorf("cache refs after a run without pulls = %v, want %v unchanged", got, want)
	}
}
