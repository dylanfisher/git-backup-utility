package core

// Ref namespaces in a cache repo (record 0004).
const (
	// refsGBU holds every ref gbu makes itself. A remote's own refs under it are never fetched.
	refsGBU = "refs/gbu/"
	// RefsPull is where GitHub keeps each pull request's commits: refs/pull/<n>/head, and a
	// refs/pull/<n>/merge it rewrites whenever the base branch moves.
	RefsPull = "refs/pull/"
	// RefsIncoming is where a fetch stages the remote's refs. It never leaves the cache.
	RefsIncoming = "refs/gbu/incoming/"
	// RefsArchive holds the old targets of refs that were deleted or rewritten upstream.
	RefsArchive = "refs/gbu/archive/"
)
