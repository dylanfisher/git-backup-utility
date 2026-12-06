package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// lfsTmp is git-lfs's folder for files on their way into its objects folder. A copy is written
// there and renamed into place, so an interrupted copy never leaves half an object under its
// name. Objects are named by their content's SHA-256, so one of the same name is the same.
var lfsTmp = filepath.Join("lfs", "tmp")

// tmpPrefix starts the name of each temporary file copyFile makes, so a later copy can tell
// the ones an interrupted copy left from git-lfs's own.
const tmpPrefix = "gbu-"

// copyLFSObjects copies into the repo at dir each LFS object of the cache repo at cachePath that
// dir lacks (record 0018). It never rewrites or removes an object dir has: objects never change,
// and one the cache no longer has stays in the backup. A cache with no LFS objects copies
// nothing. Anything in the cache's store but folders and plain files is an error, since
// git-lfs writes nothing else there, and so is an object here that isn't a plain file of the
// cache's size, which no copy of the same content can be. Temporary files an interrupted copy
// left are removed first.
func copyLFSObjects(ctx context.Context, cachePath, dir string) error {
	src := git.LFSObjects(cachePath)
	if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	tmp := filepath.Join(dir, lfsTmp)
	if err := removeLeftovers(tmp); err != nil {
		return fmt.Errorf("copy LFS objects: %w", err)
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
		dst := filepath.Join(git.LFSObjects(dir), rel)
		switch {
		case e.IsDir():
			return os.MkdirAll(dst, 0o777)
		case !e.Type().IsRegular():
			return fmt.Errorf("%s in the cache is neither a folder nor a file", path)
		}
		have, err := os.Lstat(dst)
		if errors.Is(err, fs.ErrNotExist) {
			return copyFile(ctx, path, dst, tmp)
		}
		if err != nil {
			return err
		}
		want, err := e.Info()
		if err != nil {
			return err
		}
		if !have.Mode().IsRegular() || have.Size() != want.Size() {
			return fmt.Errorf("%s isn't a file of the cache's %d bytes; gbu never rewrites an object, "+
				"so check it and remove it if it is damaged", dst, want.Size())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("copy LFS objects: %w", err)
	}
	return nil
}

// copyFile copies the file src to dst through a new file in tmp, synced before it is renamed
// to dst, so dst appears whole or not at all. tmp must be on dst's file system. A canceled ctx
// stops the copy between reads.
func copyFile(ctx context.Context, src, dst, tmp string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.Close()) }()
	if err := os.MkdirAll(tmp, 0o777); err != nil {
		return err
	}
	out, err := os.CreateTemp(tmp, tmpPrefix+"*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(out.Name()))
		}
	}()
	_, err = io.Copy(out, ctxReader{ctx, in})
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

// removeLeftovers removes the temporary files an interrupted copyFile left in tmp, if it exists.
func removeLeftovers(tmp string) error {
	entries, err := os.ReadDir(tmp)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tmpPrefix) {
			if err := os.Remove(filepath.Join(tmp, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// ctxReader reads from r until ctx is canceled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
