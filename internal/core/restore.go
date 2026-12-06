package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// Restorer is a Destination that can copy a repo's backup back out (record 0020). Neither
// method writes to the destination.
type Restorer interface {
	Destination
	// Restore copies the copy of repo kept here into the new, empty bare repo at gitDir: its
	// objects, every ref but staging, and its LFS objects. It returns the ref the copy's HEAD
	// names, such as "refs/heads/main", or "" when it names none. A repo with no copy here is
	// an error wrapping fs.ErrNotExist, when the destination can tell a missing copy from one
	// it can't read. When only the LFS objects failed, the error wraps
	// ErrLFSNotRestored and the refs and objects are in place.
	Restore(ctx context.Context, repo Repo, gitDir string) (head string, err error)
	// Refs returns the refs of the copy of repo kept here, staging left out, as ref name to
	// object ID. A repo with no copy here is an error wrapping fs.ErrNotExist.
	Refs(ctx context.Context, repo Repo) (map[string]string, error)
}

// ErrLFSNotRestored marks a restore whose history is complete but whose LFS objects are not
// all there, because git-lfs is missing or their fetch failed.
var ErrLFSNotRestored = errors.New("the repo's LFS objects weren't all restored")

// RestoreRefspecs fetch every ref of a copy but the staging refs, which a copy should never
// hold but can after an update stopped partway.
var RestoreRefspecs = []string{"refs/*:refs/*", "^" + RefsIncoming + "*"}

// RestoreOptions configures Restore. Every field is required unless its comment says
// otherwise.
type RestoreOptions struct {
	Git  *git.Runner
	From Restorer
	Repo Repo
	// To is the folder the repo is restored into, an absolute path. It must be missing or an
	// empty folder.
	To string
	// Branch is the branch to check out when the copy has it, such as "refs/heads/main".
	// Optional: empty, or a branch the copy lacks, checks out the copy's HEAD instead.
	Branch string
}

// Restored says what Restore checked out.
type Restored struct {
	// Branch is the branch checked out, such as "refs/heads/main"; empty when none was.
	Branch string
	// Branches are the copy's branches, for a caller to name when none was checked out.
	Branches []string
	// LFS is the error, wrapping ErrLFSNotRestored, of LFS objects that weren't restored;
	// nil when they all were or the repo has none.
	LFS error
}

// Restore makes a working copy of opts.Repo at opts.To from its copy at opts.From (record
// 0020): a repo whose .git holds every ref of the copy but staging, archive refs included,
// checked with git fsck, with opts.Branch or else the copy's HEAD checked out when the copy has
// that branch. It never writes into a folder that holds anything, and on an error before the
// check, or a cancel before the check passes, it removes what it wrote, so the next try isn't
// refused. A repo that fails the check, or whose checkout fails, is left in place for a person
// to look at, and out.LFS is still set.
func Restore(ctx context.Context, opts RestoreOptions) (Restored, error) {
	created, err := claimFolder(opts.To)
	if err != nil {
		return Restored{}, err
	}
	gitDir := filepath.Join(opts.To, ".git")
	head, err := fill(ctx, opts, gitDir)
	var lfsErr error
	if errors.Is(err, ErrLFSNotRestored) {
		lfsErr, err = err, nil
	}
	if err != nil {
		return Restored{}, errors.Join(err, release(opts.To, created))
	}
	if _, err := opts.Git.Run(ctx, git.Cmd{GitDir: gitDir, Args: []string{"fsck", "--no-progress", "--no-dangling"}}); err != nil {
		if ctx.Err() != nil {
			// Canceled, not damaged: nothing says the repo is worth keeping.
			return Restored{}, errors.Join(err, release(opts.To, created))
		}
		return Restored{}, fmt.Errorf("the restored repo at %s fails git fsck, and is left there to look at: %w", opts.To, err)
	}
	out := Restored{LFS: lfsErr}
	branches, err := opts.Git.ListRefs(ctx, gitDir, "refs/heads/")
	if err != nil {
		return out, err
	}
	for _, b := range []string{opts.Branch, head} {
		if _, ok := branches[b]; ok && b != "" {
			out.Branch = b
			break
		}
	}
	if out.Branch == "" {
		out.Branches = slices.Sorted(maps.Keys(branches))
		return out, nil
	}
	if err := opts.Git.SetHEAD(ctx, gitDir, out.Branch); err != nil {
		return out, err
	}
	// The work tree is named, so git never looks for one around gitDir.
	_, err = opts.Git.Run(ctx, git.Cmd{GitDir: gitDir, Args: []string{"--work-tree=" + opts.To, "reset", "--hard", "--quiet"}})
	if err != nil {
		return out, fmt.Errorf("the repo at %s is restored and passed git fsck, but checking out %s failed, so "+
			"its work tree is partial; run git reset --hard there: %w", opts.To, out.Branch, err)
	}
	return out, nil
}

// fill makes the repo at gitDir and copies the backup into it, returning the copy's HEAD.
func fill(ctx context.Context, opts RestoreOptions, gitDir string) (string, error) {
	// A bare repo with core.bare off is what git clone makes inside a work tree. The cache's
	// ref format, so any git gbu supports can read it.
	err := opts.Git.Init(ctx, gitDir, git.InitOptions{RefFormat: cacheInit.RefFormat, Config: []git.Setting{{Key: "core.bare", Value: configFalse}}})
	if err != nil {
		return "", err
	}
	return opts.From.Restore(ctx, opts.Repo, gitDir)
}

// claimFolder makes dir, or accepts it when it is an empty folder, and reports whether it made
// it. Anything else is an error: a restore never writes next to files someone else put there.
// The folder above dir must exist, so a mistyped path fails instead of growing a tree that a
// failed restore would leave behind.
func claimFolder(dir string) (created bool, err error) {
	if !filepath.IsAbs(dir) {
		return false, fmt.Errorf("restore folder %q must be an absolute path", dir)
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(dir, 0o777); err != nil {
			return false, err
		}
		return true, nil
	case err != nil:
		return false, fmt.Errorf("restore folder %s: %w", dir, err)
	case len(entries) > 0:
		return false, fmt.Errorf("restore folder %s is not empty; gbu restores only into a new or empty folder", dir)
	}
	return false, nil
}

// release removes what a failed restore wrote: dir itself when claimFolder made it, else only
// the .git restore made in it, so anything someone else put there meanwhile stays.
func release(dir string, created bool) error {
	if created {
		return os.RemoveAll(dir)
	}
	return os.RemoveAll(filepath.Join(dir, ".git"))
}

// ArchivedBefore returns the archive refs among refs that were made before t, oldest first:
// each with the ref it kept, the archive ref and the object (record 0020). An archive ref
// whose directory isn't a timestamp gbu writes is an error, since its date can't be told.
func ArchivedBefore(refs map[string]string, t time.Time) ([]ArchivedRef, error) {
	type dated struct {
		ArchivedRef
		when time.Time
		// suffix is the directory's same-second suffix, such as "001"; empty for the first.
		suffix string
	}
	var found []dated
	for ref, obj := range refs {
		rest, ok := strings.CutPrefix(ref, RefsArchive)
		if !ok {
			continue
		}
		dir, orig, ok := strings.Cut(rest, "/")
		stamp, suffix, _ := strings.Cut(dir, "-")
		when, err := time.Parse(stampFormat, stamp)
		if !ok || err != nil {
			return nil, fmt.Errorf("archive ref %s has no timestamp gbu writes", ref)
		}
		if when.Before(t) {
			found = append(found, dated{ArchivedRef{Ref: orig, Archive: ref, Object: obj}, when, suffix})
		}
	}
	// Past -999 a suffix grows a digit (record 0004), so a longer suffix is a later one.
	slices.SortFunc(found, func(a, b dated) int {
		return cmp.Or(a.when.Compare(b.when), cmp.Compare(len(a.suffix), len(b.suffix)),
			strings.Compare(a.suffix, b.suffix), strings.Compare(a.Ref, b.Ref))
	})
	out := make([]ArchivedRef, len(found))
	for i, d := range found {
		out[i] = d.ArchivedRef
	}
	return out, nil
}

// WithoutStaging returns refs without the staging refs, for a copy that should hold none.
func WithoutStaging(refs map[string]string) map[string]string {
	maps.DeleteFunc(refs, func(ref, _ string) bool { return strings.HasPrefix(ref, RefsIncoming) })
	return refs
}
