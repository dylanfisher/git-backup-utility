package git

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

// Repack combines the packs of the repository at gitDir so their sizes form a geometric
// progression, each pack at least twice the size of the next smaller one, and packs the loose
// objects with them: `git repack --geometric=2 -d`. Only the small packs are rewritten, so a
// repack costs about the size of what arrived since the last one, and the pack count stays
// near the logarithm of the object count. Every object of a combined pack goes into the new
// one, unreachable ones included, so a repack never drops an object. Every git since 2.32,
// the minimum, has --geometric.
func (r *Runner) Repack(ctx context.Context, gitDir string) error {
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"repack", "--geometric=2", "-d"}})
	return err
}

// IndexObjects returns the object IDs a pack index file lists, given its content. It runs in
// the repository at gitDir, so the index is read with that repository's hash function.
func (r *Runner) IndexObjects(ctx context.Context, gitDir string, idx []byte) ([]string, error) {
	out, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"show-index"}, Stdin: bytes.NewReader(idx)})
	if err != nil {
		return nil, err
	}
	var oids []string
	for line := range strings.Lines(string(out)) {
		// "<offset> <oid> (<crc>)" for a version 2 index, "<offset> <oid>" for version 1.
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return nil, fmt.Errorf("git show-index: unrecognized line %q", line)
		}
		oids = append(oids, fields[1])
	}
	return oids, nil
}

// MissingObjects returns the object IDs in oids that the repository at gitDir doesn't have,
// packed or loose, in the order given.
func (r *Runner) MissingObjects(ctx context.Context, gitDir string, oids []string) ([]string, error) {
	if len(oids) == 0 {
		return nil, nil
	}
	var in strings.Builder
	for _, oid := range oids {
		if strings.ContainsAny(oid, " \n") {
			return nil, fmt.Errorf("git: object ID %q holds a space or a line break", oid)
		}
		in.WriteString(oid + "\n")
	}
	out, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"cat-file", "--batch-check=%(objectname)"}, Stdin: strings.NewReader(in.String())})
	if err != nil {
		return nil, err
	}
	var missing []string
	for line := range strings.Lines(string(out)) {
		if oid, ok := strings.CutSuffix(strings.TrimSuffix(line, "\n"), " missing"); ok {
			missing = append(missing, oid)
		}
	}
	return missing, nil
}
