package core_test

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// A repo that fails after its ref transaction took effect, here at SetHEAD, still reports what
// the transaction changed and archived.
func TestRunReportsAppliedRefsWhenSetHEADFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.up.Commit("one")
	f.up.Git("branch", "old")
	f.run()

	f.up.Git("branch", "--delete", "--force", "old")
	f.up.Git("branch", "dev")
	// git refuses to move HEAD while HEAD.lock exists. The transaction doesn't touch HEAD: it
	// points at main, which doesn't change.
	if err := os.WriteFile(filepath.Join(f.cacheDir(), "HEAD.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	repo := f.repo()
	repo.DefaultBranch = "dev"

	s := f.runWith(f.options(coretest.NewSource("src", repo)))

	r := s.Repos[0]
	if r.Status != core.StatusFailed {
		t.Fatalf("status = %s, want failed at SetHEAD", r.Status)
	}
	want := core.ArchivedRef{Ref: "refs/heads/old", Archive: stamp0 + "refs/heads/old", Object: one}
	if len(r.Archived) != 1 || r.Archived[0] != want || r.Changed != 2 {
		t.Errorf("Archived = %v, Changed = %d; want [%v] and 2", r.Archived, r.Changed, want)
	}
	if got := f.refs(core.RefsArchive)[want.Archive]; got != one {
		t.Errorf("archive ref = %q, want %s", got, one)
	}
}

// A live ref that someone else moves between the listing and the transaction fails the
// transaction, which then changes no ref at all.
func TestApplyGuardFailsOnConcurrentChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	f.run()
	f.up.Git("commit", "--amend", "--allow-empty", "--message=rewritten")
	rewritten := f.up.Git("rev-parse", "HEAD")

	c := core.NewCache(f.git, f.clock)
	if _, err := c.Stage(t.Context(), f.repo(), f.cacheDir()); err != nil {
		t.Fatal(err)
	}
	var moved map[string]string
	c.SetBeforeTransaction(func() {
		err := f.git.UpdateRefs(t.Context(), f.cacheDir(), []git.RefUpdate{{Ref: "refs/heads/main", New: rewritten}})
		if err != nil {
			t.Fatal(err)
		}
		moved = f.kept()
	})

	if _, err := c.Apply(t.Context(), f.cacheDir()); err == nil {
		t.Fatal("Apply() error = nil, want the guard on refs/heads/main to fail it")
	}
	if got := f.kept(); !maps.Equal(got, moved) {
		t.Errorf("refs = %v, want them as the concurrent change left them, %v", got, moved)
	}
}
