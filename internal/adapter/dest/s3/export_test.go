package s3

// SetPartSize sets the size of d's multipart upload parts, so a test can send a small pack in
// several.
func SetPartSize(d *Destination, n int64) { d.partSize = n }

// PartSize returns the part size d uses for a file of size bytes.
func PartSize(d *Destination, size int64) int64 { return d.sizeOfParts(size) }
