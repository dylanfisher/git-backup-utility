package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// ArchivePruner is a Destination that can remove archive refs from its copy of a repo, for the
// archive retention (record 0004). The run reads the copy's refs with Refs, picks the archive
// refs dated before its cutoff (ExpiredArchives), and asks RemoveArchives to delete them.
type ArchivePruner interface {
	Restorer
	// RemoveArchives deletes archives, archive refs that Refs listed, from repo's copy. It
	// touches no other ref and deletes no object. cachePath is the repo's cache repo, for a
	// kind that needs a local repo to send from. An error may leave some of them removed.
	RemoveArchives(ctx context.Context, repo Repo, cachePath string, archives []ArchivedRef) error
}

// ExpiredArchives returns the archive refs among refs that are dated before cutoff, oldest
// first, and, sorted, the names under refs/gbu/archive/ it can't date. A ref expires only when
// its name is exactly what gbu writes, refs/gbu/archive/<YYYYMMDDTHHMMSSZ>[-NNN]/<ref> with a
// branch or a tag as <ref>, since its date is all that says it may go. Any other name under
// refs/gbu/archive/ is kept, so the run can warn about it.
func ExpiredArchives(refs map[string]string, cutoff time.Time) (expired []ArchivedRef, unknown []string) {
	type dated struct {
		ArchivedRef
		when time.Time
		dir  int // the length of the timestamp directory's name
	}
	var found []dated
	for ref, obj := range refs {
		if !strings.HasPrefix(ref, RefsArchive) {
			continue
		}
		orig, when, ok := archiveDate(ref)
		switch {
		case !ok:
			unknown = append(unknown, ref)
		case when.Before(cutoff):
			dir := len(ref) - len(RefsArchive) - len(orig) - 1
			found = append(found, dated{ArchivedRef{Ref: orig, Archive: ref, Object: obj}, when, dir})
		}
	}
	// Past -999 a suffix grows a digit (record 0004), so a longer directory name in the same
	// second is a later one.
	slices.SortFunc(found, func(a, b dated) int {
		return cmp.Or(a.when.Compare(b.when), cmp.Compare(a.dir, b.dir), strings.Compare(a.Archive, b.Archive))
	})
	for _, d := range found {
		expired = append(expired, d.ArchivedRef)
	}
	slices.Sort(unknown)
	return expired, unknown
}

// archiveDate returns the original ref and the date of ref, an archive ref, when its name is
// one gbu writes (record 0004): a UTC timestamp, then an optional same-second suffix of three
// or more digits, then a branch or tag.
func archiveDate(ref string) (orig string, when time.Time, ok bool) {
	dir, orig, ok := strings.Cut(strings.TrimPrefix(ref, RefsArchive), "/")
	if !ok {
		return "", time.Time{}, false
	}
	stamp, suffix, hasSuffix := strings.Cut(dir, "-")
	if hasSuffix && (len(suffix) < 3 || strings.Trim(suffix, "0123456789") != "") {
		return "", time.Time{}, false
	}
	when, err := time.Parse(stampFormat, stamp)
	// The round trip refuses a stamp time.Parse accepts loosely.
	if err != nil || when.Format(stampFormat) != stamp {
		return "", time.Time{}, false
	}
	branch := strings.TrimPrefix(orig, refsHeads)
	tag := strings.TrimPrefix(orig, refsTags)
	if (branch == orig || branch == "") && (tag == orig || tag == "") {
		return "", time.Time{}, false
	}
	return orig, when, true
}

// DeleteArchives deletes archives from the git repo at gitDir in one transaction, each only
// while it still points at its object, so all go or none does.
func DeleteArchives(ctx context.Context, g *git.Runner, gitDir string, archives []ArchivedRef) error {
	updates := make([]git.RefUpdate, len(archives))
	for i, a := range archives {
		if !strings.HasPrefix(a.Archive, RefsArchive) {
			return fmt.Errorf("delete archive refs: %s is not an archive ref", a.Archive)
		}
		updates[i] = git.RefUpdate{Ref: a.Archive, Old: a.Object}
	}
	return g.UpdateRefs(ctx, gitDir, updates)
}

// expired returns the archive refs among refs that the run's cutoff expires, and warns about
// archive refs whose names it can't date, which are kept. place names where refs came from.
func (w worker) expired(log *slog.Logger, place string, refs map[string]string) []ArchivedRef {
	expired, unknown := ExpiredArchives(refs, w.cutoff)
	if len(unknown) > 0 {
		log.Warn("kept archive refs whose names gbu doesn't write", "place", place,
			"count", len(unknown), "first", unknown[0])
	}
	return expired
}

// pruneCache removes the expired archive refs from the cache repo at gitDir, or with dryRun
// only returns them. A failed removal removes none.
func (w worker) pruneCache(ctx context.Context, log *slog.Logger, gitDir string, dryRun bool) ([]ArchivedRef, error) {
	refs, err := w.opts.Git.ListRefs(ctx, gitDir, RefsArchive)
	if err != nil {
		return nil, fmt.Errorf("list archive refs: %w", err)
	}
	expired := w.expired(log, "the cache", refs)
	if dryRun || len(expired) == 0 {
		return expired, nil
	}
	if err := DeleteArchives(ctx, w.opts.Git, gitDir, expired); err != nil {
		return nil, fmt.Errorf("remove expired archive refs: %w", err)
	}
	log.Info("removed expired archive refs", "place", "the cache", "count", len(expired))
	return expired, nil
}

// pruneDest removes the expired archive refs from repo's copy at d, or with dryRun only
// returns them. A copy that doesn't exist has none. A destination that isn't an ArchivePruner
// keeps them all, with a warning.
func (w worker) pruneDest(ctx context.Context, log *slog.Logger, d Destination, repo Repo, cachePath string, dryRun bool) ([]ArchivedRef, error) {
	p, ok := d.(ArchivePruner)
	if !ok {
		log.Warn("this destination can't remove archive refs, so it keeps them all", "destination", d.Name())
		return nil, nil
	}
	refs, err := p.Refs(ctx, repo)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, git.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list archive refs: %w", err)
	}
	expired := w.expired(log, "destination "+d.Name(), refs)
	if dryRun || len(expired) == 0 {
		return expired, nil
	}
	if err := p.RemoveArchives(ctx, repo, cachePath, expired); err != nil {
		return nil, fmt.Errorf("remove expired archive refs: %w", err)
	}
	log.Info("removed expired archive refs", "destination", d.Name(), "count", len(expired))
	return expired, nil
}
