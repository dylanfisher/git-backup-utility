package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// maxRefProblems is how many ref differences CompareRefs names before it gives a count of
// the rest: a copy that missed a run can lack hundreds of tags, and ten show the pattern.
const maxRefProblems = 10

// CompareRefs checks a destination's refs, dest, against the cache's, cache (record 0021).
// The branches and tags must be the same, at the same objects, and every archive ref of the
// cache must be at the destination at the same object. Archive refs only the destination
// holds are fine: a rebuilt cache lacks them, and an update adds some at the destination
// alone. Staging and any other refs are left out. The error names each difference, one per
// line.
func CompareRefs(cache, dest map[string]string) error {
	var problems []string
	for _, ref := range slices.Sorted(maps.Keys(cache)) {
		if !comparedRef(ref) {
			continue
		}
		have, ok := dest[ref]
		switch {
		case !ok:
			problems = append(problems, ref+" is missing")
		case have != cache[ref]:
			problems = append(problems, fmt.Sprintf("%s is %s here but %s in the cache", ref, have, cache[ref]))
		}
	}
	for _, ref := range slices.Sorted(maps.Keys(dest)) {
		if _, ok := cache[ref]; !ok && comparedRef(ref) && !strings.HasPrefix(ref, RefsArchive) {
			problems = append(problems, ref+" is here but not in the cache")
		}
	}
	if len(problems) == 0 {
		return nil
	}
	if n := len(problems); n > maxRefProblems {
		problems = append(problems[:maxRefProblems], fmt.Sprintf("and %d more", n-maxRefProblems))
	}
	return errors.New("refs differ from the cache's:\n" + strings.Join(problems, "\n"))
}

// comparedRef reports whether CompareRefs checks ref: a branch, a tag or an archive ref.
func comparedRef(ref string) bool {
	return strings.HasPrefix(ref, refsHeads) || strings.HasPrefix(ref, refsTags) || strings.HasPrefix(ref, RefsArchive)
}

// VerifyOptions configures Verify. Every field is required unless its comment says otherwise.
type VerifyOptions struct {
	Git       *git.Runner
	CacheRoot string
	// State says which repos to check, where each one's cache copy is and where each
	// destination keeps it.
	State *State
	// Destinations are the config's destinations. Optional: none checks the cache alone.
	Destinations []Destination
	// Log gets a line per repo checked. Optional: nil logs nothing.
	Log *slog.Logger
}

// VerifyReport is what Verify found.
type VerifyReport struct {
	// Repos has one entry per repo checked, in label order.
	Repos []RepoCheck
	// Canceled is set when the context ended before every repo was checked.
	Canceled bool
}

// RepoCheck is what Verify found for one repo.
type RepoCheck struct {
	// Label names the repo by its cache folder (Repo.Label).
	Label string
	// Cache is the problem with the cache's copy; nil when it passed git fsck.
	Cache error
	// Destinations has one entry per destination, in config order, unless the cache has no
	// copy to compare with.
	Destinations []DestCheck
}

// DestCheck is what Verify found for one repo at one destination.
type DestCheck struct {
	Name string
	// Err is the problem with the destination's copy; nil when it passed.
	Err error
}

// Failed reports whether any check failed or the verify was canceled.
func (r VerifyReport) Failed() bool {
	if r.Canceled {
		return true
	}
	for _, repo := range r.Repos {
		if repo.Cache != nil {
			return true
		}
		for _, d := range repo.Destinations {
			if d.Err != nil {
				return true
			}
		}
	}
	return false
}

// Verify checks every repo the state records (record 0021): its cache copy with git fsck,
// then its copy at each destination with Verifier.Verify, at the place the state says that
// destination keeps it, or at the repo's own place when it has none yet. An optional repo
// that didn't exist upstream (StatusAbsent) has no copies and is left out. A destination
// that isn't a Verifier fails each repo. A repo whose check the context cut short is left
// out, and the report marked canceled. Repos are checked one at a time, and it writes
// nothing.
func Verify(ctx context.Context, opts VerifyOptions) VerifyReport {
	log := opts.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	var report VerifyReport
	repos := slices.SortedFunc(maps.Values(opts.State.Repos), func(a, b *RepoState) int {
		return strings.Compare(a.Label(), b.Label())
	})
	for _, rs := range repos {
		if rs.Result.Status == StatusAbsent {
			continue
		}
		if ctx.Err() != nil {
			report.Canceled = true
			break
		}
		c := verifyRepo(ctx, opts, rs)
		if ctx.Err() != nil {
			// A check cut short says nothing about the copy, so it isn't reported.
			report.Canceled = true
			break
		}
		log.Info("verified", "repo", c.Label)
		report.Repos = append(report.Repos, c)
	}
	return report
}

// verifyRepo checks one repo's cache copy and its copy at each destination.
func verifyRepo(ctx context.Context, opts VerifyOptions, rs *RepoState) RepoCheck {
	repo := rs.repo(rs.ID)
	c := RepoCheck{Label: repo.Label()}
	rel, err := repo.Path()
	if err != nil {
		c.Cache = err
		return c
	}
	cachePath := filepath.Join(opts.CacheRoot, rel)
	if _, err := os.Stat(cachePath); errors.Is(err, fs.ErrNotExist) {
		c.Cache = fmt.Errorf("the cache has no copy at %s", cachePath)
		return c
	} else if err != nil {
		c.Cache = err
		return c
	}
	if err := opts.Git.Fsck(ctx, cachePath); err != nil {
		c.Cache = err
	}
	for _, d := range opts.Destinations {
		at := repo
		if ds := rs.Destinations[d.Name()]; ds != nil {
			at = ds.repo(rs.ID)
		}
		check := DestCheck{Name: d.Name()}
		if v, ok := d.(Verifier); ok {
			check.Err = v.Verify(ctx, at, cachePath)
		} else {
			check.Err = fmt.Errorf("destination %s can't be verified", d.Name())
		}
		c.Destinations = append(c.Destinations, check)
	}
	return c
}
