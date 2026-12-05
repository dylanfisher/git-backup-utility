package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// RefUpdate is one command in a ref transaction.
type RefUpdate struct {
	// Ref is the full ref name, such as "refs/heads/main".
	Ref string
	// New is the object ID the ref points at afterwards. Empty deletes the ref.
	New string
	// Old is the object ID the ref must point at beforehand, or the transaction fails. Empty
	// skips the check.
	Old string
	// MustNotExist fails the transaction if the ref already exists. It needs New and excludes
	// Old.
	MustNotExist bool
}

// command returns u in the NUL-separated form of `git update-ref -z --stdin`.
func (u RefUpdate) command() (string, error) {
	switch {
	case strings.ContainsRune(u.Ref+u.New+u.Old, 0):
		// A NUL ends a field in the -z stream, so one here would start a command of its own.
		return "", fmt.Errorf("git: ref update of %q contains a NUL byte", u.Ref)
	case !strings.HasPrefix(u.Ref, "refs/"):
		// HEAD and other names outside refs/ would move whatever branch HEAD points at.
		return "", fmt.Errorf("git: ref update of %q: ref must start with refs/", u.Ref)
	case u.MustNotExist && (u.New == "" || u.Old != ""):
		return "", fmt.Errorf("git: ref update of %s: MustNotExist needs New and no Old", u.Ref)
	case u.MustNotExist:
		return "create " + u.Ref + "\x00" + u.New + "\x00", nil
	case u.New == "":
		return "delete " + u.Ref + "\x00" + u.Old + "\x00", nil
	default:
		return "update " + u.Ref + "\x00" + u.New + "\x00" + u.Old + "\x00", nil
	}
}

// UpdateRefs applies updates in the repository at gitDir as one transaction: all of them take
// effect, or none does.
func (r *Runner) UpdateRefs(ctx context.Context, gitDir string, updates []RefUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	// The -z form separates fields with NUL, so a newline in a ref name can't start a second
	// command.
	var in strings.Builder
	for _, u := range updates {
		c, err := u.command()
		if err != nil {
			return err
		}
		in.WriteString(c)
	}
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"update-ref", "-z", "--stdin"}, Stdin: strings.NewReader(in.String())})
	return err
}

// ListRefs returns the refs in the repository at gitDir, as ref name to object ID. A non-empty
// prefix, such as "refs/heads/", limits the list to the refs under it.
func (r *Runner) ListRefs(ctx context.Context, gitDir, prefix string) (map[string]string, error) {
	args := []string{"for-each-ref", "--format=%(objectname) %(refname)", endOfOptions}
	if prefix != "" {
		args = append(args, prefix)
	}
	out, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: args})
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for line := range strings.Lines(string(out)) {
		oid, name, ok := strings.Cut(strings.TrimRight(line, "\n"), " ")
		if !ok {
			return nil, fmt.Errorf("git for-each-ref: unrecognized line %q", line)
		}
		refs[name] = oid
	}
	return refs, nil
}

// SetHEAD points HEAD in the repository at gitDir at ref, such as "refs/heads/main". The ref
// doesn't have to exist yet.
func (r *Runner) SetHEAD(ctx context.Context, gitDir, ref string) error {
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"symbolic-ref", endOfOptions, head, ref}})
	return err
}

// IsAncestor reports whether commit ancestor is reachable from commit descendant in the
// repository at gitDir. A commit counts as its own ancestor.
func (r *Runner) IsAncestor(ctx context.Context, gitDir, ancestor, descendant string) (bool, error) {
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: []string{"merge-base", "--is-ancestor", endOfOptions, ancestor, descendant}})
	if err == nil {
		return true, nil
	}
	// Exit status 1 is merge-base's "no"; anything else, such as 128 for a missing commit, is
	// a failure.
	var gerr *Error
	if errors.As(err, &gerr) && gerr.ExitCode == 1 {
		return false, nil
	}
	return false, err
}
