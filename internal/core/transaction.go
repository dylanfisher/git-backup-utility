package core

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// stampFormat names an archive's directory: UTC, a valid ref component, and in the order of
// time when sorted as text.
const stampFormat = "20060102T150405Z"

// apply compares staging with the live branches and tags of the cache repo at gitDir and makes
// the live refs match staging in one transaction (record 0004), or two when a new ref's name
// clashes with a deleted one (see splitConflicts). A ref deleted upstream, or
// moved to an object that doesn't contain its old one, is kept under refs/gbu/archive/ in the
// same transaction, unless reuseArchives is set and an archive ref of that ref already holds
// the old object. Every update and delete names the old object, and every create requires
// the ref to be absent, so a ref changed by someone else meanwhile fails the transaction
// instead of being lost.
//
// apply must run only after a fetch into staging succeeded: staging after a failed fetch may
// be missing refs, which would read as deleted upstream.
func (c *cache) apply(ctx context.Context, gitDir string) (applied, error) {
	all, err := c.git.ListRefs(ctx, gitDir, "refs/")
	if err != nil {
		return applied{}, err
	}
	live, staged, stamps, kept := splitRefs(all)

	var updates, creates []git.RefUpdate
	var lost []ArchivedRef
	var deleted []string
	for _, ref := range slices.Sorted(maps.Keys(staged)) {
		obj := staged[ref]
		old, ok := live[ref]
		switch {
		case !ok:
			creates = append(creates, git.RefUpdate{Ref: ref, New: obj, MustNotExist: true})
		case old != obj:
			updates = append(updates, git.RefUpdate{Ref: ref, New: obj, Old: old})
			kept, err := c.contains(ctx, gitDir, ref, old, obj)
			if err != nil {
				return applied{}, err
			}
			if !kept {
				lost = append(lost, ArchivedRef{Ref: ref, Object: old})
			}
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(live)) {
		if _, ok := staged[ref]; !ok {
			updates = append(updates, git.RefUpdate{Ref: ref, Old: live[ref]})
			lost = append(lost, ArchivedRef{Ref: ref, Object: live[ref]})
			deleted = append(deleted, ref)
		}
	}
	// git can't delete refs/heads/a and create refs/heads/a/b, or the reverse, in one
	// transaction. Such creates wait for a second one. A crash between the two loses nothing:
	// the first already archived what it deleted, and the next run makes the creates again.
	creates, later := splitConflicts(creates, deleted)
	updates = append(creates, updates...)

	if c.reuseArchives {
		lost = slices.DeleteFunc(lost, func(a ArchivedRef) bool { return kept[a] })
	}
	if len(lost) > 0 {
		dir := RefsArchive + freeStamp(c.clock.Now().UTC().Format(stampFormat), stamps) + "/"
		for i := range lost {
			lost[i].Archive = dir + lost[i].Ref
			updates = append(updates, git.RefUpdate{Ref: lost[i].Archive, New: lost[i].Object, MustNotExist: true})
		}
	}
	if c.beforeTransaction != nil {
		c.beforeTransaction()
	}
	if err := c.git.UpdateRefs(ctx, gitDir, updates); err != nil {
		return applied{}, err
	}
	if err := c.git.UpdateRefs(ctx, gitDir, later); err != nil {
		// The first transaction took effect: report what it did along with the error.
		return applied{archived: lost, changed: len(updates) - len(lost)}, err
	}
	return applied{archived: lost, changed: len(updates) + len(later) - len(lost), live: staged}, nil
}

// splitConflicts returns the creates that can share a transaction with deleting the refs in
// deleted, and those that can't because one name is a directory of the other.
func splitConflicts(creates []git.RefUpdate, deleted []string) (now, later []git.RefUpdate) {
	for _, u := range creates {
		conflict := slices.ContainsFunc(deleted, func(d string) bool {
			return strings.HasPrefix(u.Ref, d+"/") || strings.HasPrefix(d, u.Ref+"/")
		})
		if conflict {
			later = append(later, u)
		} else {
			now = append(now, u)
		}
	}
	return now, later
}

// contains reports whether the object new still contains old, so moving ref from old to new
// loses nothing. Only a branch's fast-forward counts. A moved tag is always archived: its old
// target may be a tag object, a tree or a blob, which no ancestry check covers, and an extra
// archive ref costs nothing while a missing one is the loss gbu exists to prevent. For the same
// reason a branch whose ancestry can't be checked, because one side isn't a commit, counts as
// rewritten.
func (c *cache) contains(ctx context.Context, gitDir, ref, old, obj string) (bool, error) {
	if !strings.HasPrefix(ref, refsHeads) {
		return false, nil
	}
	ok, err := c.git.IsAncestor(ctx, gitDir, old, obj)
	if err != nil {
		if ctx.Err() != nil {
			return false, err
		}
		return false, nil
	}
	return ok, nil
}

// splitRefs sorts a cache repo's refs into the live branches and tags, staging under the live
// names it will take, the archive directories already in use, and the original ref and object
// of each archive ref, with Archive left empty.
func splitRefs(all map[string]string) (live, staged map[string]string, stamps map[string]bool, kept map[ArchivedRef]bool) {
	live, staged, stamps, kept = map[string]string{}, map[string]string{}, map[string]bool{}, map[ArchivedRef]bool{}
	for ref, obj := range all {
		switch {
		case strings.HasPrefix(ref, refsHeads), strings.HasPrefix(ref, refsTags):
			live[ref] = obj
		case strings.HasPrefix(ref, stagedHeads):
			staged[refsHeads+strings.TrimPrefix(ref, stagedHeads)] = obj
		case strings.HasPrefix(ref, stagedTags):
			staged[refsTags+strings.TrimPrefix(ref, stagedTags)] = obj
		case strings.HasPrefix(ref, RefsArchive):
			stamp, orig, _ := strings.Cut(strings.TrimPrefix(ref, RefsArchive), "/")
			stamps[stamp] = true
			kept[ArchivedRef{Ref: orig, Object: obj}] = true
		}
	}
	return live, staged, stamps, kept
}

// freeStamp returns stamp, or stamp with the first free suffix -001, -002 and so on when an
// earlier transaction in the same second already used it. A directory of its own per
// transaction means no archive ref can collide with an older one, by name or as a file where
// a directory is needed. The fixed width keeps the suffixes in order when sorted as text.
func freeStamp(stamp string, used map[string]bool) string {
	free := stamp
	for n := 1; used[free]; n++ {
		free = fmt.Sprintf("%s-%03d", stamp, n)
	}
	return free
}
