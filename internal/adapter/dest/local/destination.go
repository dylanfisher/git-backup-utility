// Package local is the destination of kind "local": a folder of bare repos, which may be a
// mounted share such as a NAS (record 0005).
package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Destination = (*Destination)(nil)

// refspecs name every namespace a destination carries, and only those: never the cache's
// staging refs under core.RefsIncoming. "+" because a branch rewritten upstream moves here too;
// its old commit stays reachable from the archive ref the cache made for it.
var refspecs = []string{
	"+refs/heads/*:refs/heads/*",
	"+refs/tags/*:refs/tags/*",
	"+" + core.RefsArchive + "*:" + core.RefsArchive + "*",
}

// initOptions are the settings of each destination repo (record 0005). The files ref format
// lets any git since 2.32 read a copy restored elsewhere. gc.auto=0 stops git from repacking a
// copy on a slow share in the middle of a run; the archive refs keep every commit reachable,
// so a repack would save little. fetch.unpackLimit=1 stores each fetch as one pack instead of
// many loose objects, which a network share writes slowly.
var initOptions = git.InitOptions{
	RefFormat: "files",
	Config:    []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "fetch.unpackLimit", Value: "1"}},
}

// Destination keeps a bare copy of each repo under a root folder. It is safe for concurrent
// use on different repos.
type Destination struct {
	name string
	root string
	git  *git.Runner
}

// New returns a destination called name that keeps its repos under root, an absolute path to
// a folder that must exist whenever Update runs.
func New(name, root string, runner *git.Runner) *Destination {
	return &Destination{name: name, root: root, git: runner}
}

// Name returns the destination's name from the config.
func (d *Destination) Name() string { return d.name }

// Update brings <root>/<repo.Path()> up to date with the cache repo at cachePath. It creates
// the repo and the folders between it and the root on first use, but never the root: a
// missing root is an error, so an unmounted share isn't replaced by a folder on the local
// disk. The fetch carries branches, tags and archive refs, and prunes branches and tags the
// cache no longer has. HEAD then points at repo.DefaultBranch, or stays as it was when that is
// empty.
func (d *Destination) Update(ctx context.Context, repo core.Repo, cachePath string) error {
	rel, err := repo.Path()
	if err != nil {
		return fmt.Errorf("local destination %s: %w", d.name, err)
	}
	if err := d.checkRoot(); err != nil {
		return err
	}
	dir := filepath.Join(d.root, rel)
	if err := d.update(ctx, repo, rel, dir, cachePath); err != nil {
		return fmt.Errorf("local destination %s: %s: %w", d.name, rel, err)
	}
	return nil
}

func (d *Destination) update(ctx context.Context, repo core.Repo, rel, dir, cachePath string) error {
	if err := mkdirsBelow(d.root, filepath.Dir(rel)); err != nil {
		return err
	}
	// Init on every update, not only the first: it is cheap, it leaves an existing repo's
	// refs alone, and it repairs one whose first init was interrupted.
	if err := d.git.Init(ctx, dir, initOptions); err != nil {
		return err
	}
	if err := d.git.Fetch(ctx, dir, cachePath, refspecs, true); err != nil {
		return err
	}
	if repo.DefaultBranch == "" {
		return nil
	}
	return d.git.SetHEAD(ctx, dir, "refs/heads/"+repo.DefaultBranch)
}

// checkRoot fails unless the root is an existing folder. Stat follows a symlink, so a root
// that links to a mounted share is fine.
func (d *Destination) checkRoot() error {
	info, err := os.Stat(d.root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("local destination %s: root %s doesn't exist; gbu never creates it, "+
			"so check that the disk or share is mounted", d.name, d.root)
	case err != nil:
		return fmt.Errorf("local destination %s: %w", d.name, err)
	case !info.IsDir():
		return fmt.Errorf("local destination %s: root %s is not a folder", d.name, d.root)
	}
	return nil
}

// mkdirsBelow creates each folder of rel, a relative path, under root, one level at a time.
// Unlike os.MkdirAll it never creates root itself, so a share unmounted after checkRoot makes
// the first Mkdir fail instead of starting a tree on the local disk. Folders that exist,
// including symlinks to folders, are used as they are.
func mkdirsBelow(root, rel string) error {
	dir := root
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0o777); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}
