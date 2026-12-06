package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// lfsObjects is where git-lfs keeps a repo's objects, below its git folder. Each file is named
// by its content's SHA-256, so a file of the same name holds the same bytes.
var lfsObjects = filepath.Join("lfs", "objects")

// lfsTmp is git-lfs's folder for files on their way into lfsObjects. A copy is written there and
// renamed into place, so an interrupted copy never leaves half an object under its name.
var lfsTmp = filepath.Join("lfs", "tmp")

// copyLFSObjects copies into the repo at dir each LFS object of the cache repo at cachePath that
// dir lacks (record 0018). It never rewrites or removes an object dir has: objects never change,
// and one the cache no longer has stays in the backup. A cache with no LFS objects copies
// nothing. Anything in the cache's store but folders and plain files is an error, since
// git-lfs writes nothing else there.
func copyLFSObjects(ctx context.Context, cachePath, dir string) error {
	src := filepath.Join(cachePath, lfsObjects)
	if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	err := filepath.WalkDir(src, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, lfsObjects, rel)
		switch {
		case e.IsDir():
			return os.MkdirAll(dst, 0o777)
		case !e.Type().IsRegular():
			return fmt.Errorf("%s in the cache is neither a folder nor a file", path)
		}
		switch _, err := os.Lstat(dst); {
		case err == nil:
			return nil
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		return copyFile(path, dst, filepath.Join(dir, lfsTmp))
	})
	if err != nil {
		return fmt.Errorf("copy LFS objects: %w", err)
	}
	return nil
}

// copyFile copies the file src to dst through a new file in tmp, synced before it is renamed
// to dst, so dst appears whole or not at all. tmp must be on dst's file system.
func copyFile(src, dst, tmp string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.Close()) }()
	if err := os.MkdirAll(tmp, 0o777); err != nil {
		return err
	}
	out, err := os.CreateTemp(tmp, "gbu-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(out.Name()))
		}
	}()
	_, err = io.Copy(out, in)
	if err == nil {
		// CreateTemp makes the file readable by its owner only; git-lfs's objects follow the umask.
		err = out.Chmod(0o644)
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), dst)
}
