package core

import "time"

// Status is the outcome of one step of a run: a repo's fetch, or one destination's update of a
// repo.
type Status string

const (
	// StatusOK means the step finished without an error.
	StatusOK Status = "ok"
	// StatusFailed means the step failed; the result's Err says why. Any failed step fails the
	// run.
	StatusFailed Status = "failed"
	// StatusSkipped means the step never started: the run was canceled first, or, for a
	// destination, the repo's fetch or ref transaction failed, so there was nothing new to send.
	StatusSkipped Status = "skipped"
	// StatusAbsent means an optional repo's remote has no repository there (Repo.Optional),
	// so there was nothing to back up. The result's Err says what the remote reported. It
	// doesn't fail the run.
	StatusAbsent Status = "absent"
	// StatusPlanned means a dry run would have done the step.
	StatusPlanned Status = "planned"
)

// Summary is what a run did, as plain data: the CLI turns it into output and an exit code, and
// the state file records the last result of each repo and destination from it.
type Summary struct {
	// Started and Finished are the run's start and end, from the run's clock.
	Started  time.Time
	Finished time.Time
	// DryRun is true when nothing was fetched or written.
	DryRun bool
	// ArchiveCutoff is the date before which the run removed archive refs, or a dry run
	// would have (record 0004); zero when archive refs are kept forever.
	ArchiveCutoff time.Time
	// Canceled is true when the run's context was canceled with work left unfinished. Repos and
	// destinations it never reached are StatusSkipped; those it was working on are
	// StatusFailed with an error wrapping the context's. A cancel that lands after every step
	// finished doesn't count. A canceled run fails.
	Canceled bool
	// Sources has one entry per source, in the order the run was given them.
	Sources []SourceResult
	// Repos has one entry per listed repo, in the order the sources listed them. A repo listed
	// again with the same cache path and clone URL shares the first entry; one that clashes with
	// an earlier entry, by a different clone URL or a path that differs only in letter case, gets
	// a failed entry of its own and is not backed up.
	Repos []RepoResult
	// Unlisted names the repos the state flags as no longer listed by their sources after this
	// run, by Repo.Label of their cache folder, sorted. Their backups are kept (record 0004).
	// Empty in a dry run, which reads no state.
	Unlisted []string
	// StateErr is the error saving the run state, which fails the run: the next run would
	// miss this one's renames and results.
	StateErr error
}

// Failed reports whether the run was canceled or any source, repo or destination failed.
func (s Summary) Failed() bool {
	if s.Canceled || s.StateErr != nil {
		return true
	}
	for _, src := range s.Sources {
		if src.Err != nil {
			return true
		}
	}
	for _, r := range s.Repos {
		if r.Status == StatusFailed {
			return true
		}
		for _, d := range r.Destinations {
			if d.Status == StatusFailed {
				return true
			}
		}
	}
	return false
}

// SourceResult is one source's listing.
type SourceResult struct {
	// Name is the source's name.
	Name string
	// Listed is how many repos the source returned, duplicates included.
	Listed int
	// Err is the listing's error. The run still backs up any repos returned with it, and treats
	// none of the source's repos as unlisted (record 0004).
	Err error
}

// RepoResult is one repo's fetch into the cache and its destinations' updates.
type RepoResult struct {
	// Repo is the repo as its first source listed it, with DefaultBranch filled in when the run
	// read it from the remote. DefaultBranch is empty when the remote reports none, or names a
	// branch the fetch didn't bring.
	Repo Repo
	// Sources names every source that listed this repo with this cache path and clone URL. The
	// repo is fetched once however many times it was listed.
	Sources []string
	// CachePath is the absolute path of the repo's cache repo. Empty when Repo.Path failed.
	CachePath string
	// Status and Err are the outcome of the fetch, the ref transaction that follows it, and
	// the fetch of LFS objects. A repo that failed only in the LFS fetch still has its
	// destinations updated.
	Status Status
	Err    error
	// Archived lists the refs this run kept under refs/gbu/archive/ because they were deleted
	// or rewritten upstream.
	Archived []ArchivedRef
	// Changed is how many branches and tags the run created, moved or deleted in the cache.
	Changed int
	// ArchivesRemoved lists the archive refs the run removed from the cache because they
	// were dated before Summary.ArchiveCutoff; in a dry run, those it would remove.
	ArchivesRemoved []ArchivedRef
	// MovedFrom is the repo's old cache folder, relative to the cache root, when the run moved
	// it there because the repo was renamed upstream; empty otherwise.
	MovedFrom string
	// Destinations has one entry per destination, in the order the run was given them.
	Destinations []DestResult
	// repack marks a cache repo due for a repack, and repacked one the run repacked.
	repack, repacked bool
}

// ArchivedRef is one ref kept because it was deleted or rewritten upstream.
type ArchivedRef struct {
	// Ref is the original ref, such as "refs/heads/main".
	Ref string
	// Archive is the ref that now keeps the old object, such as
	// "refs/gbu/archive/20261205T090000Z/refs/heads/main".
	Archive string
	// Object is the ID the original ref pointed at before the run.
	Object string
}

// DestResult is one destination's update of one repo.
type DestResult struct {
	// Name is the destination's name.
	Name   string
	Status Status
	Err    error
	// MovedFrom is the copy's old place under the destination's root when the run moved it
	// because the repo was renamed upstream (Renamer); empty otherwise.
	MovedFrom string
	// Left describes an old copy the rename left in place, as the destination names it, or
	// the old place for a destination that isn't a Renamer; empty otherwise.
	Left string
	// ArchivesRemoved lists the archive refs the run removed from this destination's copy
	// because they were dated before Summary.ArchiveCutoff; in a dry run, those it would
	// remove.
	ArchivesRemoved []ArchivedRef
	// renameFailed marks a failed Status that came from Rename: the copy is still at its old
	// place, and Update never ran.
	renameFailed bool
	// repack marks a copy due for a repack at a Repacker, and repacked one the run repacked.
	repack, repacked bool
}
