package core

// Ref namespaces in a cache repo (record 0004).
const (
	// RefsIncoming is where a fetch stages the remote's refs. It never leaves the cache.
	RefsIncoming = "refs/gbu/incoming/"
	// RefsArchive holds the old targets of refs that were deleted or rewritten upstream.
	RefsArchive = "refs/gbu/archive/"
)
