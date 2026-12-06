package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.Restorer = (*Destination)(nil)

// objectKey matches the keys, relative to a repo's prefix, that hold git objects: packs, their
// indexes and loose objects (record 0017).
var objectKey = regexp.MustCompile(`^objects/(pack/pack-[0-9a-f]+\.(pack|idx)|[0-9a-f]{2}/[0-9a-f]{38,62})$`)

// lfsKey matches the keys, relative to a repo's prefix, that hold LFS objects (record 0018).
var lfsKey = regexp.MustCompile(`^lfs/objects/[0-9a-f]{2}/[0-9a-f]{2}/[0-9a-f]{64}$`)

// Restore downloads repo's objects into the new bare repo at gitDir, then its packed-refs, then
// its LFS objects, and returns the ref its HEAD names (record 0020). It only reads the bucket.
// A prefix without HEAD holds no complete copy (record 0017), which is an error wrapping
// fs.ErrNotExist. A key gbu doesn't write fails the restore before anything is downloaded,
// since every key becomes a path under gitDir.
func (d *Destination) Restore(ctx context.Context, repo core.Repo, gitDir string) (string, error) {
	prefix, err := d.repoPrefix(repo)
	if err != nil {
		return "", fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	head, err := d.restore(ctx, prefix, gitDir)
	if err != nil && !errors.Is(err, core.ErrLFSNotRestored) {
		return "", fmt.Errorf("s3 destination %s: s3://%s/%s: %w", d.opts.Name, d.opts.Bucket, prefix, err)
	}
	return head, err
}

func (d *Destination) restore(ctx context.Context, prefix, gitDir string) (string, error) {
	c, err := d.client(ctx)
	if err != nil {
		return "", err
	}
	// HEAD and packed-refs are read before the objects are listed: an update writes them
	// last, so every object they need is in the bucket by the time of the listing, even with
	// an update running.
	head, packed, err := d.copyRefs(ctx, c, prefix)
	if err != nil {
		return "", err
	}
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return "", err
	}
	var objects, lfs []string
	for _, rel := range sortedKeys(have) {
		switch {
		case rel == headFile || rel == packedRefs:
		case objectKey.MatchString(rel):
			objects = append(objects, rel)
		case lfsKey.MatchString(rel):
			lfs = append(lfs, rel)
		default:
			return "", fmt.Errorf("unexpected object %s%s; gbu writes only git objects, packed-refs, HEAD and LFS objects", prefix, rel)
		}
	}
	for _, rel := range objects {
		if err := d.getFile(ctx, c, prefix+rel, filepath.Join(gitDir, filepath.FromSlash(rel)), have[rel]); err != nil {
			return "", err
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, packedRefs), packed, 0o666); err != nil {
		return "", err
	}
	for _, rel := range lfs {
		if err := d.getFile(ctx, c, prefix+rel, filepath.Join(gitDir, filepath.FromSlash(rel)), have[rel]); err != nil {
			return head, fmt.Errorf("%w: s3 destination %s: %w", core.ErrLFSNotRestored, d.opts.Name, err)
		}
	}
	return head, nil
}

// Refs returns the refs of repo's packed-refs object, staging left out.
func (d *Destination) Refs(ctx context.Context, repo core.Repo) (map[string]string, error) {
	prefix, err := d.repoPrefix(repo)
	if err != nil {
		return nil, fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	refs, err := d.refs(ctx, prefix)
	if err != nil {
		return nil, fmt.Errorf("s3 destination %s: s3://%s/%s: %w", d.opts.Name, d.opts.Bucket, prefix, err)
	}
	return core.WithoutStaging(refs), nil
}

func (d *Destination) refs(ctx context.Context, prefix string) (map[string]string, error) {
	c, err := d.client(ctx)
	if err != nil {
		return nil, err
	}
	_, packed, err := d.copyRefs(ctx, c, prefix)
	if err != nil {
		return nil, err
	}
	return parsePackedRefs(packed)
}

// copyRefs returns the ref HEAD names, or "" for a detached HEAD, and the packed-refs object,
// checked to be git's format. A prefix without HEAD is an error wrapping fs.ErrNotExist.
func (d *Destination) copyRefs(ctx context.Context, c *s3.Client, prefix string) (string, []byte, error) {
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return "", nil, err
	}
	if _, ok := have[headFile]; !ok {
		return "", nil, fmt.Errorf("no complete copy here: %w", fs.ErrNotExist)
	}
	b, err := d.get(ctx, c, prefix+headFile)
	if err != nil {
		return "", nil, err
	}
	head, _ := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: ")
	if !strings.HasPrefix(head, "refs/heads/") {
		head = ""
	}
	packed := []byte(packedRefsHeader)
	if _, ok := have[packedRefs]; ok {
		if packed, err = d.get(ctx, c, prefix+packedRefs); err != nil {
			return "", nil, err
		}
	}
	if _, err := parsePackedRefs(packed); err != nil {
		return "", nil, fmt.Errorf("%s: %w", packedRefs, err)
	}
	return head, packed, nil
}

// getFile downloads key into a new file at path, and fails unless it is size bytes, the size
// the listing gave.
func (d *Destination) getFile(ctx context.Context, c *s3.Client, key, path string, size int64) (err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o444)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key})
	if err != nil {
		return err
	}
	n, err := io.Copy(f, out.Body)
	if err = errors.Join(err, out.Body.Close()); err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: downloaded %d bytes, the listing says %d", key, n, size)
	}
	return f.Sync()
}
