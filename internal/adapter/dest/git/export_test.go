package git

// SetBatch sets how many refspecs d passes to one git call, so a test can make a few refs span
// several batches.
func SetBatch(d *Destination, n int) { d.batch = n }
