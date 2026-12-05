package git

import "time"

// SetWaitDelay shortens how long r waits for a canceled git, so a test of the kill that follows
// doesn't wait the full delay.
func SetWaitDelay(r *Runner, d time.Duration) { r.waitDelay = d }
