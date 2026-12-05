package core

import (
	"context"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// WithoutUserinfo exposes withoutUserinfo for its table test.
var WithoutUserinfo = withoutUserinfo

// LogLine exposes logLine for its table test.
var LogLine = logLine

// Cache exposes the cache's two stages, so a test can stop a run between the staged fetch and
// the ref transaction, as a crash would.
type Cache = cache

// NewCache returns a cache that runs g and dates archive refs with c.
func NewCache(g *git.Runner, c clock.Clock) *Cache { return &cache{git: g, clock: c} }

// Stage runs the staged fetch only.
func (c *Cache) Stage(ctx context.Context, repo Repo, gitDir string) (Repo, error) {
	return c.stage(ctx, repo, gitDir)
}

// SetBeforeTransaction makes Apply call f after it lists the refs and before its transaction,
// so a test can change a ref in between, as another process could.
func (c *Cache) SetBeforeTransaction(f func()) { c.beforeTransaction = f }

// Apply runs the ref transaction only, and returns the refs it archived.
func (c *Cache) Apply(ctx context.Context, gitDir string) ([]ArchivedRef, error) {
	a, err := c.apply(ctx, gitDir)
	return a.archived, err
}
