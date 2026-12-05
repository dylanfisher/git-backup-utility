// Package clocktest holds a fake clock.Clock for tests, so no test waits on real time.
package clocktest

import (
	"context"
	"sync"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
)

var _ clock.Clock = (*Clock)(nil)

// Clock is a fake clock.Clock. Its time moves only when Set or Advance is called, and a Sleep
// returns once the fake time reaches its deadline. It is safe for concurrent use.
type Clock struct {
	mu       sync.Mutex
	changed  *sync.Cond // broadcast whenever sleepers changes
	now      time.Time
	sleepers map[*sleeper]struct{}
}

type sleeper struct {
	until time.Time
	wake  chan struct{}
}

// New returns a fake clock whose time is now.
func New(now time.Time) *Clock {
	f := &Clock{now: now, sleepers: map[*sleeper]struct{}{}}
	f.changed = sync.NewCond(&f.mu)
	return f
}

// Now returns the fake time.
func (f *Clock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Set moves the fake time to t, forward or back, and wakes every Sleep whose deadline is at or
// before t.
func (f *Clock) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = t
	for s := range f.sleepers {
		if !s.until.After(t) {
			close(s.wake)
			delete(f.sleepers, s)
		}
	}
	f.changed.Broadcast()
}

// Advance moves the fake time forward by d, waking every Sleep that comes due.
func (f *Clock) Advance(d time.Duration) {
	f.Set(f.Now().Add(d))
}

// Sleep waits until the fake time reaches Now()+d, or returns the context's error if it is
// done first.
func (f *Clock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	f.mu.Lock()
	s := &sleeper{until: f.now.Add(d), wake: make(chan struct{})}
	f.sleepers[s] = struct{}{}
	f.changed.Broadcast()
	f.mu.Unlock()

	select {
	case <-s.wake:
		return nil
	case <-ctx.Done():
		f.mu.Lock()
		defer f.mu.Unlock()
		// Set may have woken this sleeper while the context was being canceled; deleting a
		// missing key is harmless.
		delete(f.sleepers, s)
		f.changed.Broadcast()
		return ctx.Err()
	}
}

// Sleepers returns how many Sleep calls are waiting.
func (f *Clock) Sleepers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sleepers)
}

// BlockUntil returns once at least n Sleep calls are waiting, so a test can Advance knowing the
// code under test has started its wait.
func (f *Clock) BlockUntil(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(f.sleepers) < n {
		f.changed.Wait()
	}
}
