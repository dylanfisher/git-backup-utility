package s3

import (
	"context"
	"encoding/hex"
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
// holds. The index is read as Verify reads it (parseIndex). A pack is deleted before its index, so a delete stopped between the two leaves an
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
		if raw, ok := looseOID(rel); ok {
			oids, looseRels = append(oids, hex.EncodeToString([]byte(raw))), append(looseRels, rel)
			continue
		}
		base, ok := strings.CutPrefix(rel, packPrefix)
		if !ok {
			continue
		}
		// Only the names gbu writes, pack-<checksum>.pack and .idx, as git names every pack
		// (record 0022): whatever else a newer gbu or a person put here stays.
		name, ext, _ := strings.Cut(base, ".")
		if !isOID(name) {
			continue
		}
		switch ext {
		case "idx":
			if _, ok := have[strings.TrimSuffix(rel, ".idx")+".pack"]; !ok {
				drop = append(drop, rel) // an index without its pack holds nothing git reads
			}
		case "pack":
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
// the bucket, lists. An index that isn't whole, by its layout or its checksum, is an error
// naming key: nothing can tell what its pack holds, so the pack stays, and every update
// fails until someone replaces or removes the index.
func (d *Destination) cacheHolds(ctx context.Context, c *s3.Client, cachePath, key string) (bool, error) {
	b, err := d.get(ctx, c, key)
	if err != nil {
		return false, fmt.Errorf("can't read %s: %w", key, err)
	}
	idx, err := parseIndex(b)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	oids := make([]string, 0, len(idx.oids)/idx.hashLen)
	for i := 0; i < len(idx.oids); i += idx.hashLen {
		oids = append(oids, hex.EncodeToString(idx.oids[i:i+idx.hashLen]))
	}
	missing, err := d.opts.Git.MissingObjects(ctx, cachePath, oids)
	return len(missing) == 0, err
}
