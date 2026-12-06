package s3

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// packedRefsHeader names the one trait gbu's packed-refs has: lines sorted by ref name, as
// git compares them, byte by byte. Without "peeled", git peels tags itself. The trailing
// space is part of git's format.
const packedRefsHeader = "# pack-refs with: sorted \n"

// packRefs returns refs in git's packed-refs format.
func packRefs(refs map[string]string) string {
	var b strings.Builder
	b.WriteString(packedRefsHeader)
	for _, ref := range slices.Sorted(maps.Keys(refs)) {
		fmt.Fprintf(&b, "%s %s\n", refs[ref], ref)
	}
	return b.String()
}

// parsePackedRefs reads a packed-refs file. Comment lines are skipped, and so are peeled lines
// (^<oid>) after a ref. Anything else that isn't "<oid> refs/…", and a ref named twice, is an
// error: the result decides which archive refs the bucket keeps, so a guess could drop one.
func parsePackedRefs(b []byte) (map[string]string, error) {
	refs := map[string]string{}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, "#") {
			continue
		}
		if peeled, ok := strings.CutPrefix(line, "^"); ok && isOID(peeled) && len(refs) > 0 {
			continue
		}
		oid, ref, ok := strings.Cut(line, " ")
		switch {
		case !ok || !isOID(oid) || !strings.HasPrefix(ref, "refs/") || strings.ContainsAny(ref, " \t\r"):
			return nil, fmt.Errorf("unrecognized line %q", line)
		case refs[ref] != "":
			return nil, fmt.Errorf("ref %s is listed twice", ref)
		}
		refs[ref] = oid
	}
	return refs, nil
}

// isOID reports whether s is an object ID as git writes one: 40 lowercase hex digits for
// SHA-1, 64 for SHA-256.
func isOID(s string) bool { return (len(s) == 40 || len(s) == 64) && isHex(s) }

// objectFile is one file of a cache repo's object store, by its path relative to the repo
// with forward slashes, which is also its key relative to the repo's prefix.
type objectFile struct {
	rel  string
	size int64
}

// pack is one pack file and its index.
type pack struct {
	pack, index objectFile
	// named is set when the pack's name is the checksum its last bytes hold, a hash of the
	// whole file, as git names every pack it writes. Then a pack of that name and size in
	// the bucket is this pack. Otherwise only uploading it again makes sure.
	named bool
}

// objectFiles returns the loose objects and the packs of the repo at gitDir. Other files of
// the object store, such as .rev and .bitmap, are left out: git rebuilds what it needs
// without them. An index whose pack is missing is an error: the cache is damaged, or git is
// in the middle of writing it, and either way its objects can't be backed up.
func objectFiles(gitDir string) (loose []objectFile, packs []pack, err error) {
	objects := filepath.Join(gitDir, "objects")
	entries, err := os.ReadDir(objects)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !isHex(e.Name()) || len(e.Name()) != 2 {
			continue
		}
		files, err := os.ReadDir(filepath.Join(objects, e.Name()))
		if err != nil {
			return nil, nil, err
		}
		for _, l := range files {
			if !isHex(l.Name()) {
				continue
			}
			o, err := statObject(gitDir, "objects/"+e.Name()+"/"+l.Name())
			if err != nil {
				return nil, nil, err
			}
			loose = append(loose, o)
		}
	}
	idxs, err := filepath.Glob(filepath.Join(objects, "pack", "pack-*.idx"))
	if err != nil {
		return nil, nil, err
	}
	for _, idx := range idxs {
		base := "objects/pack/" + strings.TrimSuffix(filepath.Base(idx), ".idx")
		p := pack{}
		if p.pack, err = statObject(gitDir, base+".pack"); err != nil {
			return nil, nil, fmt.Errorf("the cache has an index without its pack: %w", err)
		}
		if p.index, err = statObject(gitDir, base+".idx"); err != nil {
			return nil, nil, err
		}
		if p.named, err = namedByContent(filepath.Join(gitDir, filepath.FromSlash(p.pack.rel))); err != nil {
			return nil, nil, err
		}
		packs = append(packs, p)
	}
	return loose, packs, nil
}

// namedByContent reports whether the pack at path is named pack-<checksum>.pack after the
// checksum that ends it.
func namedByContent(path string) (ok bool, err error) {
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "pack-"), ".pack")
	if !isOID(name) {
		return false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil || info.Size() < int64(len(name)/2) {
		return false, err
	}
	sum := make([]byte, len(name)/2)
	if _, err := f.ReadAt(sum, info.Size()-int64(len(sum))); err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return hex.EncodeToString(sum) == name, nil
}

func statObject(gitDir, rel string) (objectFile, error) {
	info, err := os.Stat(filepath.Join(gitDir, filepath.FromSlash(rel)))
	if err != nil {
		return objectFile{}, err
	}
	return objectFile{rel: rel, size: info.Size()}, nil
}

// isHex reports whether s is a non-empty string of lowercase hex digits, as git names loose
// objects and their folders.
func isHex(s string) bool {
	return s != "" && strings.Trim(s, "0123456789abcdef") == ""
}
