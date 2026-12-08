package core

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// TargetRefspecs push the cache's refs over a target's (record 0005), all but refs/gbu/, which
// goes by its own rules, and the pull request refs: a host that has pull requests keeps
// refs/pull/ for its own and refuses a push there, which would fail the whole push. With prune
// they delete the target's refs the cache lacks, the same two namespaces left alone;
// PlanTarget says which of those need an archive ref first.
var TargetRefspecs = []string{"+" + refsAll + "*:" + refsAll + "*", "^" + refsGBU + "*", "^" + RefsPull + "*"}

// TargetPlan is what a push must do so a target's refs match the cache's without dropping a
// commit any of the target's refs pointed at.
type TargetPlan struct {
	// NewArchives is set when the cache holds archive refs the target lacks.
	NewArchives bool
	// Archived lists the archive refs to create at the target, with Archive set, before its
	// other refs change. Each keeps the old object of a ref the push deletes
	// or moves without keeping it, which no archive ref of the same ref at the target or in
	// the cache holds. The object can be missing from the cache, when the cache was lost and
	// rebuilt; the target has it.
	Archived []ArchivedRef
	// Mirror is set when the target's refs outside refs/gbu/ differ from the cache's.
	Mirror bool
}

// PlanTarget compares target, the refs of a destination that git can only push to, with those
// of the cache repo at gitDir, and returns what the push must do (record 0004, "Archiving at a
// destination"). With pulls the target takes the cache's pull request refs like any other;
// without, as for a target TargetRefspecs are pushed to, they are left out on both sides. It
// decides what to archive the way the cache does: only a fast-forward of a ref that isn't a
// tag keeps its old commit. The archive refs it plans go in a timestamp directory,
// dated by clk, that neither the target nor the cache uses. It fails when the target holds an
// archive ref under a name the cache uses for a different object, since an archive ref never
// changes.
func PlanTarget(ctx context.Context, g *git.Runner, clk clock.Clock, gitDir string, target map[string]string, pulls bool) (TargetPlan, error) {
	var plan TargetPlan
	all, err := g.ListRefs(ctx, gitDir, refsAll)
	if err != nil {
		return plan, err
	}
	for _, ref := range slices.Sorted(maps.Keys(all)) {
		if !strings.HasPrefix(ref, RefsArchive) {
			continue
		}
		have, ok := target[ref]
		switch {
		case !ok:
			plan.NewArchives = true
		case have != all[ref]:
			return plan, fmt.Errorf("archive ref %s is %s in the cache but %s at the target; gbu "+
				"never rewrites an archive ref", ref, all[ref], have)
		}
	}
	live, _, stamps, kept := splitRefs(all)
	tLive, _, tStamps, tKept := splitRefs(target)
	if !pulls {
		WithoutPulls(live)
		WithoutPulls(tLive)
	}
	plan.Mirror = !maps.Equal(live, tLive)

	c := &cache{git: g}
	var lost []ArchivedRef
	for _, ref := range slices.Sorted(maps.Keys(tLive)) {
		old := tLive[ref]
		obj, ok := live[ref]
		if ok && obj == old {
			continue
		}
		if ok {
			// An old commit the cache lacks makes merge-base fail, which counts as rewritten:
			// the cache's commits can't contain a commit it doesn't have.
			keeps, err := c.contains(ctx, gitDir, ref, old, obj)
			if err != nil {
				return plan, err
			}
			if keeps {
				continue
			}
		}
		a := ArchivedRef{Ref: ref, Object: old}
		if !kept[a] && !tKept[a] {
			lost = append(lost, a)
		}
	}
	if len(lost) > 0 {
		maps.Copy(stamps, tStamps)
		dir := RefsArchive + freeStamp(clk.Now().UTC().Format(stampFormat), stamps) + "/"
		for i := range lost {
			lost[i].Archive = dir + lost[i].Ref
		}
	}
	plan.Archived = lost
	return plan, nil
}
