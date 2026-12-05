package coretest_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestDestinationRecordsCalls(t *testing.T) {
	d := coretest.NewDestination("dst")
	if d.Name() != "dst" {
		t.Errorf("Name() = %q, want %q", d.Name(), "dst")
	}
	r := core.Repo{Host: "h", Owner: "o", Name: "a"}
	if err := d.Update(t.Context(), r, "/cache/h/o/a.git"); err != nil {
		t.Fatalf("Update() error: %v", err)
	}
	calls := d.Calls()
	want := coretest.Call{Repo: r, CachePath: "/cache/h/o/a.git"}
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("Calls() = %v, want [%v]", calls, want)
	}
}

func TestDestinationFailsForOneRepo(t *testing.T) {
	bad := core.Repo{Host: "h", Owner: "o", Name: "bad"}
	good := core.Repo{Host: "h", Owner: "o", Name: "good"}
	want := errors.New("disk full")
	d := coretest.NewDestination("dst")
	d.FailFor(bad, want)
	if err := d.Update(t.Context(), bad, "/c/bad.git"); !errors.Is(err, want) {
		t.Errorf("Update(bad) error = %v, want %v", err, want)
	}
	if err := d.Update(t.Context(), good, "/c/good.git"); err != nil {
		t.Errorf("Update(good) error = %v, want nil", err)
	}
	if n := len(d.Calls()); n != 2 {
		t.Errorf("len(Calls()) = %d, want 2: a failed call is recorded too", n)
	}
}

func TestDestinationHonorsCanceledContext(t *testing.T) {
	d := coretest.NewDestination("dst")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := d.Update(ctx, core.Repo{Host: "h", Owner: "o", Name: "a"}, "/c/a.git")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Update() error = %v, want context.Canceled", err)
	}
}

// TestDestinationConcurrentUpdates is for -race: the run calls a destination from several
// goroutines.
func TestDestinationConcurrentUpdates(t *testing.T) {
	d := coretest.NewDestination("dst")
	var wg sync.WaitGroup
	const n = 50
	for i := range n {
		wg.Go(func() {
			r := core.Repo{Host: "h", Owner: "o", Name: fmt.Sprint(i)}
			if err := d.Update(t.Context(), r, "/c"); err != nil {
				t.Errorf("Update() error: %v", err)
			}
			_ = d.Calls()
		})
	}
	wg.Wait()
	if got := len(d.Calls()); got != n {
		t.Errorf("len(Calls()) = %d, want %d", got, n)
	}
}
