package s3

// SetPartSize sets the size of d's multipart upload parts, so a test can send a small pack in
// several.
func SetPartSize(d *Destination, n int64) { d.partSize = n }

// PartSize returns the part size d uses for a file of size bytes.
func PartSize(d *Destination, size int64) int64 { return d.sizeOfParts(size) }

// SetVerifyLimits sets the largest pack index and packed-refs object d's Verify downloads.
func SetVerifyLimits(d *Destination, index, refs int64) { d.indexLimit, d.refsLimit = index, refs }

// ParseIndex reads a pack index as Verify does, and returns how many objects it lists and
// the checksum of its pack.
func ParseIndex(b []byte) (int, []byte, error) {
	idx, err := parseIndex(b)
	return len(idx.oids) / max(idx.hashLen, 1), idx.packSum, err
}
