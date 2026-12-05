package git

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNoHEAD means a remote reports no branch for HEAD: the repository is empty, or its HEAD is
// detached or missing.
var ErrNoHEAD = errors.New("git: remote reports no default branch")

// Fetch fetches the refspecs from remote, a URL or a path, into the repository at gitDir.
// Only the refspecs are fetched: no tags are followed and FETCH_HEAD isn't written. With prune,
// refs under a refspec's destination that the remote no longer has are deleted.
func (r *Runner) Fetch(ctx context.Context, gitDir, remote string, refspecs []string, prune bool) error {
	if err := checkRemote(remote); err != nil {
		return err
	}
	if len(refspecs) == 0 {
		return errors.New("git: fetch needs at least one refspec")
	}
	args := []string{"fetch", "--no-tags", "--no-write-fetch-head"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, endOfOptions, remote)
	args = append(args, refspecs...)
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: args})
	return err
}

// DefaultBranch returns the ref the remote's HEAD points at, such as "refs/heads/main". It
// returns ErrNoHEAD when the remote reports none. A remote that advertises an unborn HEAD
// reports its branch even though the branch has no commits yet.
func (r *Runner) DefaultBranch(ctx context.Context, remote string) (string, error) {
	if err := checkRemote(remote); err != nil {
		return "", err
	}
	out, err := r.Run(ctx, Cmd{Args: []string{"ls-remote", "--symref", endOfOptions, remote, head}})
	if err != nil {
		return "", err
	}
	// The symref line reads "ref: refs/heads/main<TAB>HEAD".
	for line := range strings.Lines(string(out)) {
		target, ok := strings.CutPrefix(line, "ref: ")
		if !ok {
			continue
		}
		ref, name, ok := strings.Cut(strings.TrimRight(target, "\n"), "\t")
		if !ok || name != head || ref == "" {
			return "", fmt.Errorf("git ls-remote: unrecognized symref line %q", line)
		}
		return ref, nil
	}
	return "", ErrNoHEAD
}

// checkRemote refuses a remote git would read as an option. --end-of-options already stops
// that; this check fails earlier with a clearer message.
func checkRemote(remote string) error {
	if remote == "" {
		return errors.New("git: remote is empty")
	}
	if strings.HasPrefix(remote, "-") {
		return fmt.Errorf("git: remote %q starts with '-'", remote)
	}
	return nil
}
