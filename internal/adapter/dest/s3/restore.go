package s3

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Restorer = (*Destination)(nil)

// objectKey matches the keys, relative to a repo's prefix, that hold git objects: packs, their
// indexes and loose objects (record 0017).
var objectKey = regexp.MustCompile(`^objects/(pack/pack-[0-9a-f]+\.(pack|idx)|[0-9a-f]{2}/[0-9a-f]{38,62})$`)

// maxRefsSize caps the HEAD and packed-refs objects a restore reads into memory. A
// packed-refs line is about 100 bytes, so this holds over two million refs, archive refs
// included, and stops a damaged or hostile object from exhausting memory.
const maxRefsSize = 256 << 20

// lfsKey matches the keys, relative to a repo's prefix, that hold LFS objects (record 0018):
// lfs/objects/<aa>/<bb>/<oid>, where aa and bb are the oid's first four hex digits (isLFSKey
// checks that part).
var lfsKey = regexp.MustCompile(`^lfs/objects/([0-9a-f]{2})/([0-9a-f]{2})/([0-9a-f]{64})$`)

// isLFSKey reports whether rel is where git-lfs keeps an object: its folders are the first
// four hex digits of its name.
func isLFSKey(rel string) bool {
	m := lfsKey.FindStringSubmatch(rel)
	return m != nil && m[1]+m[2] == m[3][:4]
}

// Restore downloads repo's objects into the new bare repo at gitDir, then writes its refs,
// then downloads its LFS objects, and returns the ref its HEAD names (record 0020). It only
// reads the bucket. A prefix without HEAD holds no complete copy (record 0017), which is an
// error wrapping fs.ErrNotExist. A key gbu doesn't write fails the restore before anything is
// downloaded, since every key becomes a path under gitDir. The refs go in with one git
// update-ref transaction, so a ref name git refuses, or a ref to an object the bucket lacks,
// fails the restore. An LFS object whose content doesn't hash to its name is removed and
// reported as not restored.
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
	head, refs, err := d.copyRefs(ctx, c, prefix)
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
		case isLFSKey(rel):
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
	updates := make([]git.RefUpdate, 0, len(refs))
	for _, ref := range slices.Sorted(maps.Keys(refs)) {
		updates = append(updates, git.RefUpdate{Ref: ref, New: refs[ref], MustNotExist: true})
	}
	if err := d.opts.Git.UpdateRefs(ctx, gitDir, updates); err != nil {
		return "", fmt.Errorf("write the refs of %s: %w", packedRefs, err)
	}
	var bad []error
	for _, rel := range lfs {
		file := filepath.Join(gitDir, filepath.FromSlash(rel))
		if err := d.getFile(ctx, c, prefix+rel, file, have[rel]); err != nil {
			return head, fmt.Errorf("%w: s3 destination %s: %w", core.ErrLFSNotRestored, d.opts.Name, err)
		}
		if err := checkLFSObject(file); err != nil {
			bad = append(bad, fmt.Errorf("%s%s: %w", prefix, rel, err))
		}
	}
	if len(bad) > 0 {
		return head, fmt.Errorf("%w: s3 destination %s: %w", core.ErrLFSNotRestored, d.opts.Name, errors.Join(bad...))
	}
	return head, nil
}

// checkLFSObject removes the LFS object at file, named by its content's SHA-256, unless its
// content hashes to that name.
func checkLFSObject(file string) (err error) {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != path.Base(filepath.ToSlash(file)) {
		return errors.Join(fmt.Errorf("content hashes to %s, not its name; left out", sum), os.Remove(file))
	}
	return nil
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
	_, refs, err := d.copyRefs(ctx, c, prefix)
	return refs, err
}

// copyRefs returns the ref HEAD names, or "" for a detached HEAD, and the refs of the
// packed-refs object, which must be git's format. A prefix without HEAD is an error wrapping
// fs.ErrNotExist.
func (d *Destination) copyRefs(ctx context.Context, c *s3.Client, prefix string) (string, map[string]string, error) {
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return "", nil, err
	}
	if _, ok := have[headFile]; !ok {
		return "", nil, fmt.Errorf("no complete copy here: %w", fs.ErrNotExist)
	}
	b, err := d.getCapped(ctx, c, prefix+headFile)
	if err != nil {
		return "", nil, err
	}
	head, _ := strings.CutPrefix(strings.TrimSpace(string(b)), "ref: ")
	if !strings.HasPrefix(head, "refs/heads/") {
		head = ""
	}
	packed := []byte(packedRefsHeader)
	if _, ok := have[packedRefs]; ok {
		if packed, err = d.getCapped(ctx, c, prefix+packedRefs); err != nil {
			return "", nil, err
		}
	}
	refs, err := parsePackedRefs(packed)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", packedRefs, err)
	}
	return head, refs, nil
}

// getCapped returns the content of key, and fails on one larger than d.maxRefsSize rather
// than read it all into memory.
func (d *Destination) getCapped(ctx context.Context, c *s3.Client, key string) ([]byte, error) {
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(out.Body, d.maxRefsSize+1))
	if err = errors.Join(err, out.Body.Close()); err != nil {
		return nil, err
	}
	if int64(len(b)) > d.maxRefsSize {
		return nil, fmt.Errorf("%s is larger than %d bytes, more than a repo's refs need", key, d.maxRefsSize)
	}
	return b, nil
}

// getFile downloads key into a new file at path, and fails unless it is size bytes, the size
// the listing gave. It reads at most one byte past size, so a body larger than listed can't
// fill the disk.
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
	n, err := io.Copy(f, io.LimitReader(out.Body, size+1))
	if err = errors.Join(err, out.Body.Close()); err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: downloaded %d bytes, the listing says %d", key, n, size)
	}
	return f.Sync()
}
