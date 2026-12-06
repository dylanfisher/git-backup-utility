package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Restorer = (*Destination)(nil)

// Restore fetches the copy of repo into the new bare repo at gitDir, every ref but staging,
// then copies its LFS objects, and returns the ref the copy's HEAD names (record 0020). It
// only reads the copy. A missing copy is an error wrapping fs.ErrNotExist.
func (d *Destination) Restore(ctx context.Context, repo core.Repo, gitDir string) (string, error) {
	dir, err := d.copyOf(repo)
	if err != nil {
		return "", err
	}
	if err := d.git.Fetch(ctx, gitDir, dir, core.RestoreRefspecs, false); err != nil {
		return "", fmt.Errorf("local destination %s: %s: %w", d.name, dir, err)
	}
	head, err := d.git.DefaultBranch(ctx, dir)
	if errors.Is(err, git.ErrNoHEAD) {
		head, err = "", nil
	}
	if err != nil {
		return "", fmt.Errorf("local destination %s: %s: %w", d.name, dir, err)
	}
	if err := copyLFSObjects(ctx, dir, gitDir); err != nil {
		return head, fmt.Errorf("%w: local destination %s: %s: %w", core.ErrLFSNotRestored, d.name, dir, err)
	}
	return head, nil
}

// Refs returns the refs of the copy of repo, staging left out.
func (d *Destination) Refs(ctx context.Context, repo core.Repo) (map[string]string, error) {
	dir, err := d.copyOf(repo)
	if err != nil {
		return nil, err
	}
	refs, err := d.git.ListRefs(ctx, dir, "refs/")
	if err != nil {
		return nil, fmt.Errorf("local destination %s: %s: %w", d.name, dir, err)
	}
	return core.WithoutStaging(refs), nil
}

// copyOf returns the folder of repo's copy, or an error wrapping fs.ErrNotExist when there is
// none.
func (d *Destination) copyOf(repo core.Repo) (string, error) {
	rel, err := repo.Path()
	if err != nil {
		return "", fmt.Errorf("local destination %s: %w", d.name, err)
	}
	if err := d.checkRoot(); err != nil {
		return "", err
	}
	dir := filepath.Join(d.root, rel)
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("local destination %s has no copy of %s at %s: %w", d.name, rel, dir, fs.ErrNotExist)
	} else if err != nil {
		return "", fmt.Errorf("local destination %s: %w", d.name, err)
	}
	return dir, nil
}
