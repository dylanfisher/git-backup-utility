package git

import (
	"context"
	"errors"
	"strings"
)

// Fsck checks the repository at gitDir with git fsck --full: every object, loose or packed,
// is whole, and every object a ref or the reflog reaches is present. Dangling objects aren't
// reported, since archive refs and staging leave them in every cache. fsck writes missing and
// broken links to stdout, so the error carries stdout as well as stderr, each line once: a
// damaged pack makes fsck repeat the same line for every object it tries to read there.
func (r *Runner) Fsck(ctx context.Context, gitDir string) error {
	out, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"fsck", "--full", "--no-dangling", "--no-progress"}})
	if gerr := (*Error)(nil); errors.As(err, &gerr) {
		var lines []string
		seen := map[string]bool{}
		for line := range strings.Lines(string(out) + "\n" + gerr.Stderr) {
			line = strings.TrimSpace(line)
			if line != "" && !seen[line] {
				seen[line] = true
				lines = append(lines, line)
			}
		}
		gerr.Stderr = strings.Join(lines, "\n")
	}
	return err
}

// ReachableObjects returns the ID of every object reachable from tips, object IDs, in the
// repository at gitDir, the tips included. A tip the repository lacks is left out, along with
// what it would reach; any other missing object is an error.
func (r *Runner) ReachableObjects(ctx context.Context, gitDir string, tips []string) ([]string, error) {
	// On stdin, so thousands of archive refs don't exceed the argument limit.
	in := strings.Join(tips, "\n") + "\n"
	out, err := r.Run(ctx, Cmd{
		GitDir: gitDir,
		Args:   []string{"rev-list", "--objects", "--no-object-names", "--ignore-missing", stdinFlag},
		Stdin:  strings.NewReader(in),
	})
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}
