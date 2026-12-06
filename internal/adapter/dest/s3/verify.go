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
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// maxMissingShown is how many missing object IDs Verify names before it gives only the count.
const maxMissingShown = 3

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
	if _, ok := have[packedRefs]; !ok {
		return errors.New(packedRefs + " is missing")
	}
	refs, _, err := d.readRefs(ctx, c, prefix, have)
	if err != nil {
		return err
	}
	cacheRefs, err := d.opts.Git.ListRefs(ctx, cachePath, "")
	if err != nil {
		return err
	}
	problems := []error{core.CompareRefs(cacheRefs, refs)}

	present, packProblems, err := d.indexedObjects(ctx, c, prefix, have)
	if err != nil {
		return err
	}
	problems = append(problems, packProblems...)
	tips := slices.Compact(slices.Sorted(maps.Values(refs)))
	reached, err := d.opts.Git.ReachableObjects(ctx, cachePath, tips)
	if err != nil {
		return fmt.Errorf("list the objects the refs reach in the cache: %w", err)
	}
	var missing []string
	for _, oid := range slices.Compact(slices.Sorted(slices.Values(append(tips, reached...)))) {
		raw, err := hex.DecodeString(oid)
		if err != nil {
			return fmt.Errorf("object ID %q: %w", oid, err)
		}
		if !present[string(raw)] {
			missing = append(missing, oid)
		}
	}
	if len(missing) > 0 {
		shown := missing[:min(len(missing), maxMissingShown)]
		problems = append(problems, fmt.Errorf("%d %s the refs need are missing, such as %s",
			len(missing), plural(len(missing), "object"), strings.Join(shown, ", ")))
	}
	return errors.Join(problems...)
}

// indexedObjects returns, as raw bytes, the ID of every object the bucket's pack indexes and
// loose objects hold, and the problems it found with the packs: an index that isn't whole, a
// pack that is missing or doesn't end in the checksum its index names. The objects of a pack
// with a problem don't count as present. have holds the objects under prefix.
func (d *Destination) indexedObjects(ctx context.Context, c *s3.Client, prefix string, have map[string]int64) (map[string]bool, []error, error) {
	present := map[string]bool{}
	var problems []error
	for _, rel := range sortedKeys(have) {
		if oid, ok := looseOID(rel); ok {
			present[oid] = true
			continue
		}
		base, ok := strings.CutSuffix(rel, ".idx")
		if !ok || !strings.HasPrefix(rel, "objects/pack/pack-") {
			continue
		}
		b, err := d.get(ctx, c, prefix+rel)
		if err != nil {
			return nil, nil, err
		}
		idx, err := parseIndex(b)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", rel, err))
			continue
		}
		pack := base + ".pack"
		if _, ok := have[pack]; !ok {
			problems = append(problems, fmt.Errorf("%s is missing; its index is there", pack))
			continue
		}
		tail, err := d.getTail(ctx, c, prefix+pack, len(idx.packSum))
		if err != nil {
			return nil, nil, err
		}
		if !bytes.Equal(tail, idx.packSum) {
			problems = append(problems, fmt.Errorf("%s doesn't end in the checksum its index names; it is damaged or cut short", pack))
			continue
		}
		for oid := range idx.objects() {
			present[oid] = true
		}
	}
	return present, problems, nil
}

// getTail returns the last n bytes of key.
func (d *Destination) getTail(ctx context.Context, c *s3.Client, key string, n int) ([]byte, error) {
	out, err := c.GetObject(ctx, &s3.GetObjectInput{Bucket: &d.opts.Bucket, Key: &key, Range: aws.String(fmt.Sprintf("bytes=-%d", n))})
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(out.Body)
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

// packIndex is what Verify reads from a pack's .idx file.
type packIndex struct {
	// oids holds the object IDs, each hashLen bytes, back to back.
	oids    []byte
	hashLen int
	// packSum is the checksum that ends the pack the index describes.
	packSum []byte
}

// objects yields each object ID of the index as a string of raw bytes.
func (p packIndex) objects() func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for i := 0; i < len(p.oids); i += p.hashLen {
			if !yield(string(p.oids[i : i+p.hashLen])) {
				return
			}
		}
	}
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
	return packIndex{
		oids:    b[head : head+count*n],
		hashLen: n,
		packSum: b[len(b)-2*n : len(b)-n],
	}, true
}

// plural returns word, with an s unless n is 1.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
