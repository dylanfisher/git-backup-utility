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

// Renamer is a Destination that follows a repo renamed upstream, so the destination ends with
// one copy, under the new name (record 0005). Before a run updates a repo at a destination
// that last kept it under another name, it calls Rename, then Update with the new name. A
// destination that isn't a Renamer keeps its old copy where it was, and the run summary names
// it.
type Renamer interface {
	// Rename makes the copy of from, the repo as this destination last kept it, the copy of
	// to: the same repo (same ID) under its new name. local moves the folder; s3 copies the
	// objects to the new prefix and removes the old prefix once the copy is complete; git
	// can't rename a repo on another host and moves nothing.
	//
	// left describes an old copy Rename left in place, such as the old URL without its
	// userinfo, for the run summary; it is "" when nothing was left. When from has no copy of
	// its own here (none at all, or the one at to's place already), Rename changes nothing
	// and returns an error wrapping fs.ErrNotExist, and the run goes on to Update. When to's place is taken already, it changes
	// nothing and returns an error wrapping fs.ErrExist. On that or any other error the run
	// fails the repo at this destination without calling Update, and tries again next run, so
	// an error must leave a whole copy at one place or the other.
	Rename(ctx context.Context, from, to Repo) (left string, err error)
}

// Repacker is a Destination whose copies are git repos that git never repacks on its own,
// such as local's (record 0005). After a run updates a repo there, it calls Repack when the
// copy at that destination is due, on the same interval as the cache (record 0004).
type Repacker interface {
	// Repack combines the packs of repo's copy the way git.Runner.Repack does, keeping every
	// object. An error fails the repo at this destination, and the next run tries again.
	Repack(ctx context.Context, repo Repo) error
}

// Verifier is a Destination that can check its copy of a repo against the cache (record
// 0021). Every kind gbu ships is one; gbu verify reports a destination that isn't.
type Verifier interface {
	// Verify checks the destination's copy of repo against the cache repo at cachePath, an
	// absolute path, and returns an error that describes every problem it found, or nil. A
	// missing copy is a problem. It writes nothing, at the destination or in the cache.
	Verify(ctx context.Context, repo Repo, cachePath string) error
}
