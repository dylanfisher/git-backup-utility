package core

import "context"

// Destination is one place backups are copied to, filled from the mirror cache (record 0005).
type Destination interface {
	// Name is the destination's name from the config, used in logs and the run summary.
	Name() string
	// Update brings the destination's copy of repo up to date with the cache's bare repo at
	// cachePath, an absolute path. It carries branches, tags and refs/gbu/archive/*, never
	// refs/gbu/incoming/*. An error affects only this repo at this destination.
	Update(ctx context.Context, repo Repo, cachePath string) error
}
