package core_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// renamingDest is a fake destination that follows renames. Rename calls onRename, then fails
// with fs.ErrExist for an old place named in taken, and otherwise reports a move. The run
// calls Rename one repo at a time, so the fake needs no lock of its own.
type renamingDest struct {
	*coretest.Destination
	taken    map[string]bool
	onRename func(from, to core.Repo)
}

var _ core.Renamer = (*renamingDest)(nil)

func newRenamingDest(name string) *renamingDest {
	return &renamingDest{Destination: coretest.NewDestination(name), taken: map[string]bool{}}
}

func (d *renamingDest) Rename(_ context.Context, from, to core.Repo) (string, error) {
	if d.onRename != nil {
		d.onRename(from, to)
	}
	if d.taken[from.Label()] {
		return "", fmt.Errorf("move %s to %s: %w", from.Label(), to.Label(), fs.ErrExist)
	}
	return "", nil
}

// A new repo listed at the old place of a repo whose move failed at a destination is failed
// there too, and the state stays readable: it gets no entry for a destination that never held
// it, and the other repo's move stays pending.
func TestRunKeepsTheStateWhenANewRepoTakesAnOldPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dst := newRenamingDest("ren")
	b := f.upstream("b")
	b.ID = "example.com/2"
	opts := f.options(coretest.NewSource("src", b))
	opts.Destinations = []core.Destination{dst}
	if s := f.runWith(opts); s.Failed() {
		t.Fatalf("first run failed: %+v", s.Repos)
	}
	n := f.upstream("b")
	n.ID = "example.com/3"
	moved := renamed(b, "o", "c")
	dst.taken["example.com/o/b.git"] = true
	opts.Sources = []core.Source{coretest.NewSource("src", moved, n)}

	s := f.runWith(opts)

	for i, r := range s.Repos {
		if d := r.Destinations[0]; d.Status != core.StatusFailed {
			t.Errorf("repo %d at ren = %+v, want failed", i, d)
		}
	}
	var log bytes.Buffer
	opts.Log = slog.New(slog.NewTextHandler(&log, nil))
	f.runWith(opts)
	if strings.Contains(log.String(), "discarded") {
		t.Fatalf("the next run discarded the state:\n%s", log.String())
	}
	if d := f.repoState(moved).Destinations["ren"]; d == nil || d.Name != "b" {
		t.Errorf("b's place at ren = %+v, want still b, its move pending", d)
	}
	if d := f.repoState(n).Destinations["ren"]; d != nil {
		t.Errorf("new repo's place at ren = %+v, want none", d)
	}
}

// Each move is saved as soon as it is made, so a run that dies before its end still knows
// where every moved copy is: in a chain of renames, the next run would otherwise find both the
// old and the new place taken and fail every time.
func TestRunSavesTheStateAfterEachMove(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dst := newRenamingDest("ren")
	a, b := f.upstream("a"), f.upstream("b")
	a.ID, b.ID = "example.com/1", "example.com/2"
	opts := f.options(coretest.NewSource("src", a, b))
	opts.Destinations = []core.Destination{dst}
	if s := f.runWith(opts); s.Failed() {
		t.Fatalf("first run failed: %+v", s.Repos)
	}
	movedA, movedB := renamed(a, "o", "x"), renamed(b, "o", "y")
	ka, kaErr := a.Key()
	kb, kbErr := b.Key()
	if kaErr != nil || kbErr != nil {
		t.Fatal(kaErr, kbErr)
	}
	var saw []string
	dst.onRename = func(from, _ core.Repo) {
		st := f.readState()
		saw = append(saw, fmt.Sprintf("%s: cache %s %s, ren %s", from.Name,
			st.Repos[ka].Name, st.Repos[kb].Name, st.Repos[ka].Destinations["ren"].Name))
	}
	opts.Sources = []core.Source{coretest.NewSource("src", movedA, movedB)}

	if s := f.runWith(opts); s.Failed() {
		t.Fatalf("run failed: %+v", s.Repos)
	}

	// Both caches moved, and were saved, before any destination; a's copy was saved as moved
	// before b's move started.
	want := []string{"a: cache x y, ren a", "b: cache x y, ren x"}
	if len(saw) != 2 || saw[0] != want[0] || saw[1] != want[1] {
		t.Errorf("state seen by each Rename = %q, want %q", saw, want)
	}
}
