// Package list is the source of kind "list": a fixed list of git URLs and local repo paths. It
// names each repo from its URL or path and asks no host anything.
package list

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Source = (*Source)(nil)

// Source lists the repos in a fixed list of git URLs and local paths.
type Source struct {
	name    string
	entries []string
}

// New returns a source called name that lists repos, each a git URL as git accepts it or an
// absolute local path. The config has already refused entries that start with "-".
func New(name string, repos []string) *Source {
	return &Source{name: name, entries: slices.Clone(repos)}
}

// Name returns the source's name from the config.
func (s *Source) Name() string { return s.name }

// List returns one repo per entry, in order, named by the rule in record 0004. The repos have
// no ID, since a plain URL has none, and no DefaultBranch: the cache reads that from the
// remote's HEAD when it fetches, so one unreachable repo fails only itself. List touches no
// network or disk. An entry that can't be named, or that names the same path as an earlier
// entry, ignoring case so that a case-insensitive disk can't merge them either, is an error;
// the other entries are still returned beside it, the earlier of a clashing pair included, as
// a run keeps the first of two listings of one cache folder.
func (s *Source) List(context.Context) ([]core.Repo, error) {
	repos := make([]core.Repo, 0, len(s.entries))
	var errs []error
	seen := map[string]string{} // lowercased path to the entry that took it
	for _, entry := range s.entries {
		r, err := repoFor(entry)
		if err != nil {
			errs = append(errs, fmt.Errorf("list source %s: entry %q: %w", s.name, git.WithoutUserinfo(entry), err))
			continue
		}
		path, err := r.Path()
		if err != nil {
			errs = append(errs, fmt.Errorf("list source %s: entry %q: %w", s.name, git.WithoutUserinfo(entry), err))
			continue
		}
		key := strings.ToLower(path)
		if prev, ok := seen[key]; ok {
			errs = append(errs, fmt.Errorf("list source %s: entries %q and %q are both backed up as %s",
				s.name, git.WithoutUserinfo(prev), git.WithoutUserinfo(entry), path))
			continue
		}
		seen[key] = entry
		repos = append(repos, r)
	}
	return repos, errors.Join(errs...)
}
