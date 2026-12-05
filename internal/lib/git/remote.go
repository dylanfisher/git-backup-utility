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

// Fetch fetches the refspecs from remote, a URL or an absolute path, into the repository at
// gitDir.
// Only the refspecs are fetched: no tags are followed and FETCH_HEAD isn't written. With prune,
// refs under a refspec's destination that the remote no longer has are deleted. The ref
// updates and deletions are one transaction: a fetch that fails or is interrupted, or meets a
// ref another git has locked, changes no ref.
func (r *Runner) Fetch(ctx context.Context, gitDir, remote string, refspecs []string, prune bool) error {
	if err := checkRemote(remote); err != nil {
		return err
	}
	if len(refspecs) == 0 {
		return errors.New("git: fetch needs at least one refspec")
	}
	// --atomic needs git 2.31; the minimum is 2.32.
	args := []string{"fetch", "--atomic", "--no-tags", "--no-write-fetch-head"}
	if prune {
		args = append(args, "--prune")
	}
	args = append(args, endOfOptions, remote)
	args = append(args, refspecs...)
	_, err := r.Run(ctx, Cmd{GitDir: gitDir, Args: args})
	return err
}

// DefaultBranch returns the ref the remote's HEAD points at, such as "refs/heads/main". It
// returns ErrNoHEAD when the remote reports none. An empty repository usually reports none,
// though a server may report the branch its HEAD names before that branch has a commit.
func (r *Runner) DefaultBranch(ctx context.Context, remote string) (string, error) {
	if err := checkRemote(remote); err != nil {
		return "", err
	}
	out, err := r.Run(ctx, Cmd{Args: []string{"ls-remote", "--symref", endOfOptions, remote, head}})
	if err != nil {
		return "", err
	}
	// The symref line reads "ref: refs/heads/main<TAB>HEAD". The pattern HEAD also matches the
	// end of other names, such as a clone's refs/remotes/origin/HEAD, so only the line named
	// exactly HEAD counts.
	for line := range strings.Lines(string(out)) {
		target, ok := strings.CutPrefix(line, "ref: ")
		if !ok {
			continue
		}
		ref, name, ok := strings.Cut(strings.TrimRight(target, "\n"), "\t")
		if !ok || ref == "" {
			return "", fmt.Errorf("git ls-remote: unrecognized symref line %q", line)
		}
		if name == head {
			return ref, nil
		}
	}
	return "", ErrNoHEAD
}

// checkRemote refuses a remote git would read as an option, and a relative local path.
// --end-of-options already stops the first; this check fails earlier with a clearer message.
func checkRemote(remote string) error {
	if remote == "" {
		return errors.New("git: remote is empty")
	}
	if strings.HasPrefix(remote, "-") {
		return fmt.Errorf("git: remote %q starts with '-'", remote)
	}
	// git's own rule: a remote is a local path when it has no ':' or a '/' comes before the
	// first ':'. Anything else is a URL or scp-style host:path.
	colon, slash := strings.IndexByte(remote, ':'), strings.IndexByte(remote, '/')
	if colon < 0 || (slash >= 0 && slash < colon) {
		return checkAbs("local remote", remote)
	}
	return nil
}
