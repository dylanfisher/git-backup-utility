package s3

import "context"

// SetPartSize sets the size of d's multipart upload parts, so a test can send a small pack in
// several.
func SetPartSize(d *Destination, n int64) { d.partSize = n }

// PartSize returns the part size d uses for a file of size bytes.
func PartSize(d *Destination, size int64) int64 { return d.sizeOfParts(size) }

// SetMaxRefsSize sets the largest HEAD or packed-refs object d reads when it restores.
func SetMaxRefsSize(d *Destination, n int64) { d.maxRefsSize = n }

// Download downloads key into a new file at path, as a restore does an object the listing
// says is size bytes.
func Download(ctx context.Context, d *Destination, key, path string, size int64) error {
	c, err := d.client(ctx)
	if err != nil {
		return err
	}
	return d.getFile(ctx, c, key, path, size)
}
