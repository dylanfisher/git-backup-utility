package s3

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // git's SHA-1 object format, not a security check
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// maxMissingShown is how many missing object IDs Verify names before it gives only the count.
const maxMissingShown = 3

// The largest objects Verify downloads whole (record 0021). An index takes 28 bytes per object
// in a SHA-1 repo, so 512 MiB covers about 19 million objects, twice the Linux kernel's. 64 MiB
// of packed-refs is about 700,000 refs.
const (
	indexLimit = 512 << 20
	refsLimit  = 64 << 20
)

// Verify checks repo's objects in the bucket against the cache repo at cachePath without
// downloading a pack (record 0021). The prefix must hold HEAD and a packed-refs object whose
// refs match the cache's (core.CompareRefs). Each pack index must be a whole version 2 index,
// its own checksum right, and its pack must be there and end in the checksum the index names.
// Every object a ref of packed-refs names, and every object the cache reaches from those refs,
// must be in an index or a loose object. A pack's contents past its last bytes, loose objects'
// contents and LFS objects aren't read. It makes only list and read requests.
func (d *Destination) Verify(ctx context.Context, repo core.Repo, cachePath string) error {
	prefix, err := d.repoPrefix(repo)
	if err != nil {
		return fmt.Errorf("s3 destination %s: %w", d.opts.Name, err)
	}
	if err := d.verify(ctx, prefix, cachePath); err != nil {
		return fmt.Errorf("s3 destination %s: s3://%s/%s: %w", d.opts.Name, d.opts.Bucket, prefix, err)
	}
	return nil
}

func (d *Destination) verify(ctx context.Context, prefix, cachePath string) error {
	c, err := d.client(ctx)
	if err != nil {
		return err
	}
	have, err := d.list(ctx, c, prefix)
	if err != nil {
		return err
	}
	if _, ok := have[headFile]; !ok {
		return errors.New("no copy here: there is no HEAD")
	}
	b, err := d.getLimited(ctx, c, prefix, packedRefs, have, d.refsLimit)
	if err != nil {
		return err
	}
	refs, err := parsePackedRefs(b)
	if err != nil {
		return fmt.Errorf("%s: %w", packedRefs, err)
	}
	cacheRefs, err := d.opts.Git.ListRefs(ctx, cachePath, "")
	if err != nil {
		return err
	}
	problems := []error{core.CompareRefs(cacheRefs, refs)}

	objs, packProblems, err := d.indexedObjects(ctx, c, prefix, have)
	if err != nil {
		return err
	}
	problems = append(problems, packProblems...)

	// rev-list lists each tip the cache has; the rest are checked after it.
	tips := map[string]bool{}
	for _, oid := range refs {
		tips[oid] = false
	}
	var missing missingObjects
	check := func(oid string) {
		if !objs.has(oid) {
			missing.add(oid)
		}
	}
	err = d.opts.Git.ReachableObjects(ctx, cachePath, slices.Sorted(maps.Keys(tips)), func(oid string) {
		if _, ok := tips[oid]; ok {
			tips[oid] = true
		}
		check(oid)
	})
	if err != nil {
		return fmt.Errorf("list the objects the refs reach in the cache: %w", err)
	}
	for _, oid := range slices.Sorted(maps.Keys(tips)) {
		if !tips[oid] {
			check(oid)
		}
	}
	return errors.Join(append(problems, missing.err())...)
}

// missingObjects counts the objects Verify found missing and keeps the first few to name.
type missingObjects struct {
	n     int
	shown []string
}

func (m *missingObjects) add(oid string) {
	m.n++
	if len(m.shown) < maxMissingShown {
		m.shown = append(m.shown, oid)
	}
}

// err describes the missing objects, or is nil when there are none.
func (m *missingObjects) err() error {
	switch m.n {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("1 object the refs need is missing: %s", m.shown[0])
	}
	return fmt.Errorf("%d objects the refs need are missing, such as %s", m.n, strings.Join(m.shown, ", "))
}

// objectSet is the objects of a repo in the bucket: the sorted ID tables of its good pack
// indexes, kept as they are, and its loose objects, which are few.
type objectSet struct {
	indexes []packIndex
	loose   map[string]bool
}

// has reports whether the object with the hex ID oid is in the set.
func (s objectSet) has(oid string) bool {
	var buf [sha256.Size]byte
	n, err := hex.Decode(buf[:], []byte(oid))
	if err != nil || (n != sha1.Size && n != sha256.Size) {
		return false
	}
	raw := buf[:n]
	if s.loose[string(raw)] {
		return true
	}
	for _, idx := range s.indexes {
		if idx.hashLen == n && idx.has(raw) {
			return true
		}
	}
	return false
}

// indexedObjects returns the objects the bucket's pack indexes and loose objects hold, and the
// problems it found with the packs: an index that can't be read, is too large or isn't whole,
// or a pack that is missing, can't be read or doesn't end in the checksum its index names.
// The objects of a pack with a problem don't count. have holds the objects under prefix. It
// returns an error, and stops, only when ctx ends.
func (d *Destination) indexedObjects(ctx context.Context, c *s3.Client, prefix string, have map[string]int64) (objectSet, []error, error) {
	set := objectSet{loose: map[string]bool{}}
	var problems []error
	for _, rel := range sortedKeys(have) {
		if oid, ok := looseOID(rel); ok {
			set.loose[oid] = true
			continue
		}
		base, ok := strings.CutSuffix(rel, ".idx")
		if !ok || !strings.HasPrefix(rel, "objects/pack/pack-") {
			continue
		}
		idx, err := d.readIndex(ctx, c, prefix, rel, base+".pack", have)
		switch {
		case ctx.Err() != nil:
			return objectSet{}, nil, ctx.Err()
		case err != nil:
			problems = append(problems, err)
		default:
			set.indexes = append(set.indexes, idx)
		}
	}
	return set, problems, nil
}

// readIndex downloads and checks the index at rel and the last bytes of its pack.
func (d *Destination) readIndex(ctx context.Context, c *s3.Client, prefix, rel, pack string, have map[string]int64) (packIndex, error) {
	b, err := d.getLimited(ctx, c, prefix, rel, have, d.indexLimit)
	if err != nil {
		return packIndex{}, err
	}
	idx, err := parseIndex(b)
	if err != nil {
		return packIndex{}, fmt.Errorf("%s: %w", rel, err)
	}
	if _, ok := have[pack]; !ok {
		return packIndex{}, fmt.Errorf("%s is missing; its index is there", pack)
	}
	tail, err := d.getTail(ctx, c, prefix+pack, len(idx.packSum))
	if err != nil {
		return packIndex{}, fmt.Errorf("can't read %s: %w", pack, err)
	}
	if !bytes.Equal(tail, idx.packSum) {
		return packIndex{}, fmt.Errorf("%s doesn't end in the checksum its index names; it is damaged or cut short", pack)
	}
	return idx, nil
}

// getLimited returns the content of the object at rel under prefix, refusing one that have,
// the listing, says is larger than limit, or that turns out larger when read.
func (d *Destination) getLimited(ctx context.Context, c *s3.Client, prefix, rel string, have map[string]int64, limit int64) ([]byte, error) {
	size, ok := have[rel]
	if !ok {
		return nil, fmt.Errorf("%s is missing", rel)
	}
	tooLarge := func(n int64) error {
		return fmt.Errorf("%s is %d bytes, over the %d-byte limit verify reads", rel, n, limit)
	}
	if size > limit {
		return nil, tooLarge(size)
	}
	key := prefix + rel
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key})
	if err != nil {
		return nil, fmt.Errorf("can't read %s: %w", rel, err)
	}
	b, err := io.ReadAll(io.LimitReader(out.Body, limit+1))
	if err = errors.Join(err, out.Body.Close()); err != nil {
		return nil, fmt.Errorf("can't read %s: %w", rel, err)
	}
	if int64(len(b)) > limit {
		return nil, tooLarge(int64(len(b)))
	}
	return b, nil
}

// getTail returns the last n bytes of key.
func (d *Destination) getTail(ctx context.Context, c *s3.Client, key string, n int) ([]byte, error) {
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key, Range: aws.String(fmt.Sprintf("bytes=-%d", n))})
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(out.Body, int64(n)))
	return b, errors.Join(err, out.Body.Close())
}

// looseOID returns the raw ID of the loose object at rel, objects/<2 hex>/<rest>, and
// reports whether rel is one.
func looseOID(rel string) (string, bool) {
	dir, name, ok := strings.Cut(strings.TrimPrefix(rel, "objects/"), "/")
	if !ok || !strings.HasPrefix(rel, "objects/") || len(dir) != 2 || !isOID(dir+name) {
		return "", false
	}
	raw, err := hex.DecodeString(dir + name)
	return string(raw), err == nil
}

// packIndex is what Verify keeps of a pack's .idx file.
type packIndex struct {
	// oids holds the object IDs, each hashLen bytes, back to back, in order, as git sorts
	// them in every index.
	oids    []byte
	hashLen int
	// packSum is the checksum that ends the pack the index describes.
	packSum []byte
}

// has reports whether the index lists the object with the raw ID oid.
func (p packIndex) has(oid []byte) bool {
	n := len(p.oids) / p.hashLen
	i := sort.Search(n, func(i int) bool { return bytes.Compare(p.oids[i*p.hashLen:(i+1)*p.hashLen], oid) >= 0 })
	return i < n && bytes.Equal(p.oids[i*p.hashLen:(i+1)*p.hashLen], oid)
}

// idxMagic starts every version 2 pack index; version 1 has no header.
var idxMagic = []byte{0xff, 't', 'O', 'c', 0, 0, 0, 2}

// parseIndex reads a version 2 pack index, of a SHA-1 or a SHA-256 repo: the one whose
// layout fits b and whose hash of b matches the checksum b ends in.
func parseIndex(b []byte) (packIndex, error) {
	if !bytes.HasPrefix(b, idxMagic) {
		return packIndex{}, errors.New("not a version 2 pack index")
	}
	for _, h := range []struct {
		n   int
		new func() hash.Hash
	}{{sha1.Size, sha1.New}, {sha256.Size, sha256.New}} {
		if idx, ok := parseIndexWith(b, h.n, h.new()); ok {
			return idx, nil
		}
	}
	return packIndex{}, errors.New("the pack index is damaged: its layout or checksum is wrong")
}

// parseIndexWith reads b as a version 2 pack index whose object IDs are n bytes and whose
// checksum is h, and reports whether it fits.
func parseIndexWith(b []byte, n int, h hash.Hash) (packIndex, bool) {
	const fanout = 256 * 4
	head := len(idxMagic) + fanout
	if len(b) < head+2*n {
		return packIndex{}, false
	}
	h.Write(b[:len(b)-n])
	if !bytes.Equal(h.Sum(nil), b[len(b)-n:]) {
		return packIndex{}, false
	}
	count := int(binary.BigEndian.Uint32(b[head-4 : head]))
	// Each object has its ID, a CRC-32 and a 4-byte offset; 8-byte offsets of large packs
	// follow, then the two checksums.
	rest := len(b) - head - count*(n+8) - 2*n
	if count < 0 || rest < 0 || rest%8 != 0 {
		return packIndex{}, false
	}
	// Copied out, so the rest of the index, offsets and CRCs, can be freed.
	return packIndex{
		oids:    bytes.Clone(b[head : head+count*n]),
		hashLen: n,
		packSum: bytes.Clone(b[len(b)-2*n : len(b)-n]),
	}, true
}
