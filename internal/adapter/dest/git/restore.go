package git

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	libgit "github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Restorer = (*Destination)(nil)

// Restore fetches repo's target into the new bare repo at gitDir, every ref but staging, and
// returns the ref the target's HEAD names (record 0020). When the restored refs use LFS, it
// then fetches every LFS object from the target's LFS server. It only reads the target, and
// never creates one, init or not. A target git reports missing is an error wrapping
// fs.ErrNotExist.
func (d *Destination) Restore(ctx context.Context, repo core.Repo, gitDir string) (string, error) {
	remote, g, err := d.target(ctx, repo)
	if err != nil {
		return "", err
	}
	shown := libgit.WithoutUserinfo(remote)
	head, err := g.DefaultBranch(ctx, remote)
	switch {
	case errors.Is(err, libgit.ErrNoHEAD):
		head = ""
	case errors.Is(err, libgit.ErrNotFound):
		return "", fmt.Errorf("git destination %s has no copy of %s at %s: %w: %w", d.name, repo.Label(), shown, err, fs.ErrNotExist)
	case err != nil:
		return "", fmt.Errorf("git destination %s: %s: %w", d.name, shown, err)
	}
	if err := g.Fetch(ctx, gitDir, remote, core.RestoreRefspecs, false); err != nil {
		return "", fmt.Errorf("git destination %s: %s: %w", d.name, shown, err)
	}
	uses, err := g.UsesLFS(ctx, gitDir)
	if err != nil || !uses {
		return head, err
	}
	switch err := g.LFSFetchAll(ctx, gitDir, remote); {
	case errors.Is(err, libgit.ErrNoLFS):
		return head, fmt.Errorf("%w: the repo uses Git LFS but git-lfs isn't installed; install it "+
			"and run git lfs fetch --all in the restored repo against %s", core.ErrLFSNotRestored, shown)
	case err != nil:
		return head, fmt.Errorf("%w: git destination %s: %s: %w", core.ErrLFSNotRestored, d.name, shown, err)
	}
	return head, nil
}

// Refs returns the refs of repo's target, staging left out.
func (d *Destination) Refs(ctx context.Context, repo core.Repo) (map[string]string, error) {
	remote, g, err := d.target(ctx, repo)
	if err != nil {
		return nil, err
	}
	refs, err := g.RemoteRefs(ctx, remote, libgit.RemoteRefsOptions{})
	if err != nil {
		return nil, fmt.Errorf("git destination %s: %s: %w", d.name, libgit.WithoutUserinfo(remote), err)
	}
	return core.WithoutStaging(refs), nil
}

// target returns repo's target and a runner that sends the destination's credential to it.
func (d *Destination) target(ctx context.Context, repo core.Repo) (string, *libgit.Runner, error) {
	remote, err := d.remote(repo)
	if err != nil {
		return "", nil, fmt.Errorf("git destination %s: %w", d.name, err)
	}
	g, err := d.creds.Git(ctx, d.git, d.auth, remote)
	if err != nil {
		return "", nil, fmt.Errorf("git destination %s: %w", d.name, err)
	}
	return remote, g, nil
}
