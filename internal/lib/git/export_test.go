package git

import "time"

// SetWaitDelay shortens how long r waits for a canceled git, so a test of the kill that follows
// doesn't wait the full delay.
func SetWaitDelay(r *Runner, d time.Duration) { r.waitDelay = d }

// SetTimeout changes r's deadline per invocation after New, so a test can give New's own
// `git version` a generous deadline and the call under test a short one.
func SetTimeout(r *Runner, d time.Duration) { r.timeout = d }

// LFSEndpoint exposes lfsEndpoint for its table test.
var LFSEndpoint = lfsEndpoint
