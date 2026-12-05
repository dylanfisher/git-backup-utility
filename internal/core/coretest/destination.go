package coretest

import (
	"context"
	"slices"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.Destination = (*Destination)(nil)

// Call is one Update a fake Destination received.
type Call struct {
	Repo      core.Repo
	CachePath string
}

// Destination is a fake core.Destination that records every Update and fails for the repos
// given to FailFor.
type Destination struct {
	name string

	mu    sync.Mutex
	fail  map[core.Repo]error
	calls []Call
}

// NewDestination returns a fake destination called name that accepts every update.
func NewDestination(name string) *Destination {
	return &Destination{name: name, fail: map[core.Repo]error{}}
}

// FailFor makes every later Update of repo return err. The repo must match field for field.
func (d *Destination) FailFor(repo core.Repo, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fail[repo] = err
}

// Name returns the name the fake was made with.
func (d *Destination) Name() string { return d.name }

// Update records the call, then returns the context's error if it is done, the error set by
// FailFor for repo, or nil.
func (d *Destination) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, Call{Repo: repo, CachePath: cachePath})
	if err := ctx.Err(); err != nil {
		return err
	}
	return d.fail[repo]
}

// Calls returns a copy of the updates received, in the order they took the fake's lock. Under
// concurrent calls that order is not the order the caller started them in.
func (d *Destination) Calls() []Call {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}
