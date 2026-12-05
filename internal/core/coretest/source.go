// Package coretest holds fakes of the core interfaces for tests. Every fake is safe for
// concurrent use.
package coretest

import (
	"context"
	"slices"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.Source = (*Source)(nil)

// Source is a fake core.Source that returns the repos it was made with, the error set by
// Fail, or both after FailPartly.
type Source struct {
	name  string
	repos []core.Repo

	mu      sync.Mutex
	err     error
	partial bool
	calls   int
}

// NewSource returns a fake source called name that lists repos.
func NewSource(name string, repos ...core.Repo) *Source {
	return &Source{name: name, repos: slices.Clone(repos)}
}

// Fail makes every later List return err and no repos.
func (s *Source) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.partial = err, false
}

// FailPartly makes every later List return the repos together with err, as a source does when
// part of its listing failed.
func (s *Source) FailPartly(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err, s.partial = err, true
}

// Name returns the name the fake was made with.
func (s *Source) Name() string { return s.name }

// List returns a copy of the repos, the error set by Fail, both after FailPartly, or the
// context's error if it is done. Every call counts toward Calls.
func (s *Source) List(ctx context.Context) ([]core.Repo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.err != nil && !s.partial {
		return nil, s.err
	}
	return slices.Clone(s.repos), s.err
}

// Calls returns how many times List was called.
func (s *Source) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}
