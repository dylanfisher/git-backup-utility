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
	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var (
	_ core.Destination   = (*Destination)(nil)
	_ core.Renamer       = (*Destination)(nil)
	_ core.Verifier      = (*Destination)(nil)
	_ core.ArchivePruner = (*Destination)(nil)
)

// archiveRefspec copies archive refs without "+" and is fetched without prune: an archive ref
// is only ever added, so one the cache has lost, as a rebuilt cache has, stays here.
const archiveRefspec = core.RefsArchive + "*:" + core.RefsArchive + "*"

// initOptions are the settings of each destination repo (record 0005). The files ref format
// lets any git since 2.32 read a copy restored elsewhere. gc.auto=0 and maintenance.auto=false
// stop git from repacking a copy on a slow share whenever a fetch adds to it; the run repacks
// it on its own interval instead (Repack). fetch.unpackLimit=1 stores each fetch as one pack
// instead of many loose objects, which a network share writes slowly.
var initOptions = git.InitOptions{
	RefFormat: "files",
	Config: []git.Setting{
		{Key: "gc.auto", Value: "0"}, {Key: "maintenance.auto", Value: "false"}, {Key: "fetch.unpackLimit", Value: "1"},
	},
}

// Destination keeps a bare copy of each repo under a root folder. It is safe for concurrent
// use on different repos.
type Destination struct {
	name  string
	root  string
	git   *git.Runner
	clock clock.Clock
}

// New returns a destination called name that keeps its repos under root, an absolute path to
// a folder that must exist whenever Update runs. clk dates the archive refs it makes.
func New(name, root string, runner *git.Runner, clk clock.Clock) *Destination {
	return &Destination{name: name, root: root, git: runner, clock: clk}
}

// Name returns the destination's name from the config.
func (d *Destination) Name() string { return d.name }

// Update brings <root>/<repo.Path()> up to date with the cache repo at cachePath. It creates
// the repo and the folders between it and the root on first use, but never the root: a
// missing root is an error, so an unmounted share isn't replaced by a folder on the local
// disk. It first adds the cache's new archive refs, and fails if the cache holds a different
// commit under the name of an archive ref this copy has, since an archive ref never changes.
// Then it brings branches and tags in line with the cache the way the cache follows its
// remote (core.MirrorRefs): a ref it deletes or moves without keeping the old object gets an
// archive ref here, unless one from the cache already keeps that object, so the copy never
// drops a commit even when the cache was lost and rebuilt. HEAD then points at
// repo.DefaultBranch, or stays as it was when that is empty. Last, the cache's LFS objects
// that the copy lacks are copied into it.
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

// Verify checks the copy of repo under the root against the cache repo at cachePath (record
// 0021): git fsck on the copy, then its refs against the cache's (core.CompareRefs). A missing
// root or copy is a problem; LFS objects aren't checked.
func (d *Destination) Verify(ctx context.Context, repo core.Repo, cachePath string) error {
	rel, err := repo.Path()
	if err != nil {
		return fmt.Errorf("local destination %s: %w", d.name, err)
	}
	if err := d.checkRoot(); err != nil {
		return err
	}
	if err := d.verify(ctx, filepath.Join(d.root, rel), cachePath); err != nil {
		return fmt.Errorf("local destination %s: %s: %w", d.name, rel, err)
	}
	return nil
}

func (d *Destination) verify(ctx context.Context, dir, cachePath string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return errors.New("no copy here")
	} else if err != nil {
		return err
	}
	have, err := d.git.ListRefs(ctx, dir, "")
	if err != nil {
		return err
	}
	want, err := d.git.ListRefs(ctx, cachePath, "")
	if err != nil {
		return err
	}
	return errors.Join(d.git.Fsck(ctx, dir), core.CompareRefs(want, have))
}

// Rename moves the copy of from to where to's copy belongs, for a repo renamed upstream
// (record 0005), and returns "": nothing is left behind. It creates the folders above the new
// place below the root, never the root, as Update does. A missing old copy is an error
// wrapping fs.ErrNotExist, and a new place that is taken one wrapping fs.ErrExist; either way
// nothing changes. The folders the old copy leaves empty stay.
func (d *Destination) Rename(_ context.Context, from, to core.Repo) (string, error) {
	fromRel, err := from.Path()
	if err != nil {
		return "", fmt.Errorf("local destination %s: %w", d.name, err)
	}
	toRel, err := to.Path()
	if err != nil {
		return "", fmt.Errorf("local destination %s: %w", d.name, err)
	}
	if err := d.checkRoot(); err != nil {
		return "", err
	}
	if err := d.move(fromRel, toRel); err != nil {
		return "", fmt.Errorf("local destination %s: move %s to %s: %w", d.name, fromRel, toRel, err)
	}
	return "", nil
}

// Repack combines the packs of repo's copy (git.Runner.Repack), which otherwise gains one
// with every update. The run calls it on the cache's repack interval (record 0005). A repo
// with no copy is an error wrapping fs.ErrNotExist, and nothing is created.
func (d *Destination) Repack(ctx context.Context, repo core.Repo) error {
	rel, err := repo.Path()
	if err != nil {
		return fmt.Errorf("local destination %s: %w", d.name, err)
	}
	if err := d.checkRoot(); err != nil {
		return err
	}
	dir := filepath.Join(d.root, rel)
	if _, err := os.Stat(filepath.Join(dir, "objects")); err != nil {
		return fmt.Errorf("local destination %s: %s: %w", d.name, rel, err)
	}
	if err := d.git.Repack(ctx, dir); err != nil {
		return fmt.Errorf("local destination %s: %s: %w", d.name, rel, err)
	}
	return nil
}

// RemoveArchives deletes archives from repo's copy for the archive retention (record 0004),
// in one ref transaction, each only while it still points at the object the run listed. A
// repo with no copy is an error wrapping fs.ErrNotExist.
func (d *Destination) RemoveArchives(ctx context.Context, repo core.Repo, _ string, archives []core.ArchivedRef) error {
	dir, err := d.copyOf(repo)
	if err != nil {
		return err
	}
	if err := core.DeleteArchives(ctx, d.git, dir, archives); err != nil {
		return fmt.Errorf("local destination %s: %s: %w", d.name, dir, err)
	}
	return nil
}

// move renames the folder at fromRel to toRel, both under the root.
func (d *Destination) move(fromRel, toRel string) error {
	old := filepath.Join(d.root, fromRel)
	if _, err := os.Lstat(old); err != nil {
		return err // checked first, so a missing copy creates no folders
	}
	if err := mkdirsBelow(d.root, filepath.Dir(toRel)); err != nil {
		return err
	}
	return file.Move(old, filepath.Join(d.root, toRel))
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
	if err := d.addArchives(ctx, dir, cachePath); err != nil {
		return err
	}
	if err := core.MirrorRefs(ctx, d.git, d.clock, dir, cachePath); err != nil {
		return err
	}
	if repo.DefaultBranch != "" {
		if err := d.git.SetHEAD(ctx, dir, "refs/heads/"+repo.DefaultBranch); err != nil {
			return err
		}
	}
	// After the refs, so a failed copy, such as on a full disk, doesn't hold back the history.
	return copyLFSObjects(ctx, cachePath, dir)
}

// addArchives fetches the cache's archive refs that the repo at dir lacks. It compares the two
// lists first because git, without "+", still moves a ref forward to a descendant commit, and
// an archive ref must not move at all.
func (d *Destination) addArchives(ctx context.Context, dir, cachePath string) error {
	have, err := d.git.ListRefs(ctx, dir, core.RefsArchive)
	if err != nil {
		return err
	}
	want, err := d.git.ListRefs(ctx, cachePath, core.RefsArchive)
	if err != nil {
		return err
	}
	missing := false
	for ref, oid := range want {
		old, ok := have[ref]
		switch {
		case !ok:
			missing = true
		case old != oid:
			return fmt.Errorf("archive ref %s is %s in the cache but %s here; gbu never rewrites "+
				"an archive ref", ref, oid, old)
		}
	}
	if !missing {
		return nil
	}
	return d.git.Fetch(ctx, dir, cachePath, []string{archiveRefspec}, false)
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
