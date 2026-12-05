package coretest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestSourceListsConfiguredRepos(t *testing.T) {
	a := core.Repo{Host: "h", Owner: "o", Name: "a"}
	b := core.Repo{Host: "h", Owner: "o", Name: "b"}
	s := coretest.NewSource("src", a, b)
	if s.Name() != "src" {
		t.Errorf("Name() = %q, want %q", s.Name(), "src")
	}
	got, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("List() = %v, want [%v %v]", got, a, b)
	}
	got[0].Name = "changed"
	again, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error: %v", err)
	}
	if again[0] != a {
		t.Errorf("List() returned the fake's own slice: a caller's edit changed it to %v", again[0])
	}
	if s.Calls() != 2 {
		t.Errorf("Calls() = %d, want 2", s.Calls())
	}
}

func TestSourceFails(t *testing.T) {
	want := errors.New("listing failed")
	s := coretest.NewSource("src", core.Repo{Host: "h", Owner: "o", Name: "a"})
	s.Fail(want)
	got, err := s.List(t.Context())
	if !errors.Is(err, want) {
		t.Errorf("List() error = %v, want %v", err, want)
	}
	if got != nil {
		t.Errorf("List() repos = %v, want none with an error", got)
	}
}

func TestSourceFailsPartly(t *testing.T) {
	want := errors.New("page 2 failed")
	a := core.Repo{Host: "h", Owner: "o", Name: "a"}
	s := coretest.NewSource("src", a)
	s.FailPartly(want)
	got, err := s.List(t.Context())
	if !errors.Is(err, want) {
		t.Errorf("List() error = %v, want %v", err, want)
	}
	if len(got) != 1 || got[0] != a {
		t.Errorf("List() repos = %v, want [%v] along with the error", got, a)
	}
}

func TestSourceHonorsCanceledContext(t *testing.T) {
	s := coretest.NewSource("src", core.Repo{Host: "h", Owner: "o", Name: "a"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.List(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("List() error = %v, want context.Canceled", err)
	}
}
