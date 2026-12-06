package s3

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// putLFSObjects uploads each LFS object of the cache repo at cachePath that the bucket lacks,
// under prefix with the same relative path, lfs/objects/<aa>/<bb>/<oid> (record 0018). have
// holds the objects under prefix and their sizes. An object is named by its content's
// SHA-256, so one the bucket has is never rewritten, and one the cache no longer has stays. An
// object in the bucket of another size than the cache's fails the update, for a person to
// check, and so does anything in the cache's store but folders and plain files. A cache with
// no LFS objects uploads nothing.
func (d *Destination) putLFSObjects(ctx context.Context, c *s3.Client, prefix, cachePath string, have map[string]int64) error {
	src := git.LFSObjects(cachePath)
	if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	err := filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !e.Type().IsRegular() {
			return fmt.Errorf("%s in the cache is neither a folder nor a file", path)
		}
		rel, err := filepath.Rel(cachePath, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := e.Info()
		if err != nil {
			return err
		}
		size, ok := have[rel]
		switch {
		case !ok:
			return d.putFile(ctx, c, prefix+rel, path, info.Size())
		case size != info.Size():
			return fmt.Errorf("%s%s is %d bytes in the bucket but %d in the cache; gbu never "+
				"rewrites an object, so check it and remove it if it is damaged", prefix, rel, size, info.Size())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("upload LFS objects: %w", err)
	}
	return nil
}
