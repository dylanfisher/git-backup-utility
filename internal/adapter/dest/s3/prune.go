package s3

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// packPrefix is the folder of a repo's packs, relative to its prefix.
const packPrefix = "objects/pack/pack-"

// prune deletes the object files of the copy under prefix that the cache at cachePath no
// longer has, as after a repack (record 0017). have lists what the copy held before this
// update; loose and packs are the cache's files, which the update has just made sure the
// bucket holds. A file goes only when the cache holds every object in it, so no object ever
// leaves the bucket: a pack holding objects only the bucket has, as after the cache was lost
// and rebuilt, stays, since the bucket's archive refs reach them. A pack is checked through
// its index in the bucket, and one without an index stays, since nothing can tell what it
// holds. A pack is deleted before its index, so a delete stopped between the two leaves an
// index without its pack, which git ignores and the next update deletes.
func (d *Destination) prune(ctx context.Context, c *s3.Client, prefix, cachePath string, have map[string]int64, loose []objectFile, packs []pack) error {
	keep := map[string]bool{}
	for _, o := range loose {
		keep[o.rel] = true
	}
	for _, p := range packs {
		keep[p.pack.rel], keep[p.index.rel] = true, true
	}
	var drop, oids, looseRels []string
	for _, rel := range sortedKeys(have) {
		if keep[rel] {
			continue
		}
		if oid, ok := looseOID(rel); ok {
			oids, looseRels = append(oids, oid), append(looseRels, rel)
			continue
		}
		base, ok := strings.CutPrefix(rel, packPrefix)
		if !ok {
			continue
		}
		switch {
		case strings.HasSuffix(base, ".idx"):
			if _, ok := have[strings.TrimSuffix(rel, ".idx")+".pack"]; !ok {
				drop = append(drop, rel) // an index without its pack holds nothing git reads
			}
		case strings.HasSuffix(base, ".pack"):
			idx := strings.TrimSuffix(rel, ".pack") + ".idx"
			if _, ok := have[idx]; !ok {
				continue
			}
			held, err := d.cacheHolds(ctx, c, cachePath, prefix+idx)
			if err != nil {
				return err
			}
			if held {
				drop = append(drop, rel, idx)
			}
		}
	}
	missing, err := d.opts.Git.MissingObjects(ctx, cachePath, oids)
	if err != nil {
		return err
	}
	lacks := map[string]bool{}
	for _, oid := range missing {
		lacks[oid] = true
	}
	for i, oid := range oids {
		if !lacks[oid] {
			drop = append(drop, looseRels[i])
		}
	}
	return d.deleteKeys(ctx, c, prefix, drop)
}

// cacheHolds reports whether the cache at cachePath holds every object the index at key, in
// the bucket, lists.
func (d *Destination) cacheHolds(ctx context.Context, c *s3.Client, cachePath, key string) (bool, error) {
	idx, err := d.get(ctx, c, key)
	if err != nil {
		return false, err
	}
	oids, err := d.opts.Git.IndexObjects(ctx, cachePath, idx)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	missing, err := d.opts.Git.MissingObjects(ctx, cachePath, oids)
	return len(missing) == 0, err
}

// looseOID returns the object ID of rel when it is a loose object's key, objects/xx/yyyy….
func looseOID(rel string) (string, bool) {
	rest, ok := strings.CutPrefix(rel, "objects/")
	if !ok {
		return "", false
	}
	dir, name, ok := strings.Cut(rest, "/")
	if !ok || len(dir) != 2 || !isOID(dir+name) {
		return "", false
	}
	return dir + name, true
}
