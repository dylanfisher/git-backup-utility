package core_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// gatedDest holds every Update until open is closed, and records how many were held at once.
type gatedDest struct {
	n    int           // full is closed when n updates are held at once
	full chan struct{} // closed the first time n are held
	open chan struct{} // closed by the test to let every update finish

	mu       sync.Mutex
	inFlight int
	most     int
}

func newGatedDest(n int) *gatedDest {
	return &gatedDest{n: n, full: make(chan struct{}), open: make(chan struct{})}
}

func (d *gatedDest) Name() string { return "gated" }

func (d *gatedDest) Update(ctx context.Context, _ core.Repo, _ string) error {
	d.mu.Lock()
	d.inFlight++
	// Only the first time: once open is closed, later updates can still overlap and bring
	// inFlight back to n.
	if d.inFlight == d.n && d.most < d.n {
		close(d.full)
	}
	d.most = max(d.most, d.inFlight)
	d.mu.Unlock()
	select {
	case <-d.open:
	case <-ctx.Done():
	}
	d.mu.Lock()
	d.inFlight--
	d.mu.Unlock()
	return ctx.Err()
}

// countingRunner returns a runner for the real git that adds a line to the file started each
// time a repo's work begins, with git init.
func countingRunner(t *testing.T, started string) *git.Runner {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "git")
	writeScript(t, wrapper, `[ "$1" = init ] && echo init >> '`+started+`'
exec '`+gitPath+`' "$@"`)
	r, err := git.New(t.Context(), git.Options{Path: wrapper, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// A run works on Concurrency repos at once: never more, and with a limit above one, more than
// one.
func TestRunWorksOnConcurrencyReposAtOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	const limit = 2
	var repos []core.Repo
	for i := range 5 {
		repos = append(repos, f.upstream(fmt.Sprint("r", i)))
	}
	started := filepath.Join(t.TempDir(), "started")
	f.git = countingRunner(t, started)
	gate := newGatedDest(limit)
	opts := f.options(coretest.NewSource("src", repos...))
	opts.Concurrency = limit
	opts.Destinations = []core.Destination{gate}

	done := make(chan core.Summary, 1)
	go func() {
		s, err := core.Run(t.Context(), opts)
		if err != nil {
			t.Error(err)
		}
		done <- s
	}()
	select {
	case <-gate.full:
	case <-time.After(30 * time.Second):
		t.Fatalf("never saw %d repos in flight at once", limit)
	}
	// Every worker starts its repo at once, with git init. With limit repos held, no other
	// repo may have started.
	out, err := os.ReadFile(started)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(out), "\n"); n != limit {
		t.Errorf("%d repos started while %d were held, want %d", n, limit, limit)
	}
	close(gate.open)
	s := <-done

	if s.Failed() {
		t.Errorf("run failed: %+v", s.Repos)
	}
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.most != limit {
		t.Errorf("at most %d repos were in flight at once, want exactly %d", gate.most, limit)
	}
}
