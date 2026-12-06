package s3

import (
	"context"
	"fmt"
	"io/fs"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// Rename moves the copy of from to to's prefix, for a repo renamed upstream (record 0005). It
// copies every object inside the store, packed-refs and HEAD last, and deletes the old prefix,
// packed-refs and HEAD first, only once the copy is complete. It leaves nothing behind, so
// left is always "".
//
// A prefix holds a copy when it has HEAD, the object an update and a copy write last and a
// delete removes first. From at to's prefix already, or with no objects at all, is an error
// wrapping fs.ErrNotExist, and so is from with objects but no HEAD while to has none either:
// that is an upload stopped before its first HEAD, not a copy. To with HEAD already is an
// error wrapping fs.ErrExist, and nothing changes. Objects under to without HEAD are a copy
// that was stopped partway, and the copy starts again over them. From without HEAD while to
// has one is a delete that was stopped partway, and Rename finishes it. So a rename stopped
// anywhere leaves a whole copy at one prefix or the other, and the next one completes it.
func (d *Destination) Rename(ctx context.Context, from, to core.Repo) (string, error) {
	src, err := d.repoPrefix(from)
	if err != nil {
		return "", fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	dst, err := d.repoPrefix(to)
	if err != nil {
		return "", fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	if err := d.rename(ctx, src, dst); err != nil {
		return "", fmt.Errorf("s3 destination %s: moving s3://%s/%s to %s: %w", d.opts.Name, d.opts.Bucket, src, dst, err)
	}
	return "", nil
}

func (d *Destination) rename(ctx context.Context, src, dst string) error {
	if src == dst {
		return fmt.Errorf("the copy is at the new prefix already: %w", fs.ErrNotExist)
	}
	c, err := d.client(ctx)
	if err != nil {
		return err
	}
	have, err := d.list(ctx, c, src)
	if err != nil {
		return err
	}
	taken, err := d.list(ctx, c, dst)
	if err != nil {
		return err
	}
	// HEAD marks a whole copy: an update and a copy write it last, a delete removes it first.
	_, srcWhole := have[headFile]
	_, dstWhole := taken[headFile]
	switch {
	case len(have) == 0:
		return fmt.Errorf("it holds no objects: %w", fs.ErrNotExist)
	case !srcWhole && dstWhole:
		return d.deleteCopy(ctx, c, src, have)
	case !srcWhole:
		return fmt.Errorf("it holds objects but no %s, so no copy: %w", headFile, fs.ErrNotExist)
	case dstWhole:
		return fmt.Errorf("%s already holds a copy: %w", dst, fs.ErrExist)
	}
	// Every object is copied, even one a stopped copy already made: the copy happens inside
	// the store, and an object of the same name under dst may not be the same object.
	for _, rel := range refsLast(have) {
		if err := d.copyObject(ctx, c, src+rel, dst+rel); err != nil {
			return err
		}
	}
	return d.deleteCopy(ctx, c, src, have)
}

// deleteCopy deletes the objects of the copy under prefix, HEAD and packed-refs first, so a
// delete stopped partway leaves no refs pointing at objects that are gone.
func (d *Destination) deleteCopy(ctx context.Context, c *s3.Client, prefix string, have map[string]int64) error {
	order := refsLast(have)
	slices.Reverse(order)
	return d.deleteKeys(ctx, c, prefix, order)
}

// refsLast returns the keys of have in order, with packed-refs and HEAD, when present, moved
// to the end in that order.
func refsLast(have map[string]int64) []string {
	keys := slices.DeleteFunc(sortedKeys(have), func(k string) bool { return k == packedRefs || k == headFile })
	for _, k := range []string{packedRefs, headFile} {
		if _, ok := have[k]; ok {
			keys = append(keys, k)
		}
	}
	return keys
}
