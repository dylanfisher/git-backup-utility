package git

import (
	"bytes"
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

// ReachableObjects calls each with the ID of every object reachable from tips, object IDs,
// in the repository at gitDir, the tips included, as git lists them, so a repo of millions of
// objects is never held in memory. A tip the repository lacks is left out, along with what it
// would reach; any other missing object is an error.
func (r *Runner) ReachableObjects(ctx context.Context, gitDir string, tips []string, each func(oid string)) error {
	// On stdin, so thousands of archive refs don't exceed the argument limit.
	in := strings.Join(tips, "\n") + "\n"
	w := &lineWriter{each: each}
	_, err := r.Run(ctx, Cmd{
		GitDir: gitDir,
		Args:   []string{"rev-list", "--objects", "--no-object-names", "--ignore-missing", stdinFlag},
		Stdin:  strings.NewReader(in),
		Stdout: w,
	})
	if err != nil {
		return err
	}
	if len(w.part) > 0 {
		each(string(w.part))
	}
	return nil
}

// lineWriter calls each with every whole line written to it, without its newline. part holds
// a line not yet ended.
type lineWriter struct {
	each func(string)
	part []byte
}

func (w *lineWriter) Write(b []byte) (int, error) {
	n := len(b)
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			w.part = append(w.part, b...)
			return n, nil
		}
		w.part = append(w.part, b[:i]...)
		if len(w.part) > 0 {
			w.each(string(w.part))
		}
		w.part = w.part[:0]
		b = b[i+1:]
	}
}
