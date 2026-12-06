package s3

import (
	"errors"
	"fmt"
	"io/fs"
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

// parsePackedRefs reads a packed-refs file: comment lines and peeled lines (^<oid>) are
// skipped.
func parsePackedRefs(b []byte) (map[string]string, error) {
	refs := map[string]string{}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimRight(line, "\n")
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		oid, ref, ok := strings.Cut(line, " ")
		if !ok || oid == "" || !strings.HasPrefix(ref, "refs/") {
			return nil, fmt.Errorf("unrecognized line %q", line)
		}
		refs[ref] = oid
	}
	return refs, nil
}

// objectFile is one file of a cache repo's object store, by its path relative to the repo
// with forward slashes, which is also its key relative to the repo's prefix.
type objectFile struct {
	rel  string
	size int64
}

// objectFiles returns the object files of the repo at gitDir: first the packs and loose
// objects, then the pack indexes, which git reads to find a pack, so a pack's index never
// reaches the bucket before the pack does. A pack without an index is one git is still
// writing, and is left out. Other files, such as .rev and .bitmap, are left out too: git
// rebuilds what it needs without them.
func objectFiles(gitDir string) (first, last []objectFile, err error) {
	objects := filepath.Join(gitDir, "objects")
	entries, err := os.ReadDir(objects)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if !e.IsDir() || !isHex(e.Name()) || len(e.Name()) != 2 {
			continue
		}
		loose, err := os.ReadDir(filepath.Join(objects, e.Name()))
		if err != nil {
			return nil, nil, err
		}
		for _, l := range loose {
			if !isHex(l.Name()) {
				continue
			}
			o, err := statObject(gitDir, "objects/"+e.Name()+"/"+l.Name())
			if err != nil {
				return nil, nil, err
			}
			first = append(first, o)
		}
	}
	idxs, err := filepath.Glob(filepath.Join(objects, "pack", "pack-*.idx"))
	if err != nil {
		return nil, nil, err
	}
	for _, idx := range idxs {
		base := "objects/pack/" + strings.TrimSuffix(filepath.Base(idx), ".idx")
		pack, err := statObject(gitDir, base+".pack")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		index, err := statObject(gitDir, base+".idx")
		if err != nil {
			return nil, nil, err
		}
		first = append(first, pack)
		last = append(last, index)
	}
	return first, last, nil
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
