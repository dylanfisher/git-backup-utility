package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

const restoreSynopsis = "restore <host>/<owner>/<name>.git (--to <path> | --before <date>) [--from <destination>] [--config <path>]"

// beforeDay is the date-only form of --before, read as midnight UTC, the zone archive refs are
// named in.
const beforeDay = "2006-01-02"

// runRestore makes a working copy of one repo from a destination, or with --before lists the
// repo's archive refs made before a date (record 0020). It only reads the destination.
func runRestore(ctx context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	cfgFlag := configFlag(flags)
	to := flags.String("to", "", "the folder to restore into; it must be missing or empty")
	from := flags.String("from", "", "the destination to restore from (default: the one that last backed the repo up)")
	before := flags.String("before", "", "list the archive refs made before this date, YYYY-MM-DD (UTC) or RFC 3339, instead of restoring")
	var name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	}
	if code, ok := parse(o, flags, restoreSynopsis, args); !ok {
		return code
	}
	repo, err := parseRepo(name)
	var until time.Time
	switch {
	case name == "":
		err = errors.New("restore needs a repo, named by its folder as gbu status names it")
	case err != nil:
	case *to == "" && *before == "":
		err = errors.New("restore needs --to, or --before to list archive refs")
	case *to != "" && *before != "":
		err = errors.New("--to and --before can't be used together")
	case *before != "":
		until, err = parseBefore(*before)
	}
	if err != nil {
		var b strings.Builder
		fmt.Fprintf(&b, "gbu: %s\nusage: gbu %s\n", err, restoreSynopsis)
		flags.SetOutput(&b)
		flags.PrintDefaults()
		return write(o.Stderr, o.Stderr, b.String(), ExitUsage)
	}

	path, err := configPath(*cfgFlag, o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	cfg, code, ok := loadConfig(o, path, "nothing was restored")
	if !ok {
		return code
	}
	st, err := restoreState(o)
	if err != nil {
		return fail(o.Stderr, err)
	}
	entry := findRepo(st, repo)
	g, err := git.New(ctx, git.Options{Timeout: gitTimeout})
	if err != nil {
		return fail(o.Stderr, err)
	}
	log := slog.New(slog.NewTextHandler(o.Stderr, nil))
	_, dests := o.Build(cfg, g, o.Credentials(cfg, o.Env), log)
	dest, err := pickDestination(dests, *from, entry, repo)
	if err != nil {
		return fail(o.Stderr, err)
	}
	// A rename that failed at this destination leaves its copy under the old name.
	at := repo
	if entry != nil && entry.Destinations[dest.Name()] != nil {
		p := entry.Destinations[dest.Name()].Place
		at = core.Repo{ID: entry.ID, Host: p.Host, Owner: p.Owner, Name: p.Name}
	}

	if *before != "" {
		return listArchived(ctx, o, dest, at, until, *before)
	}
	dir, err := filepath.Abs(*to)
	if err != nil {
		return fail(o.Stderr, err)
	}
	branch, err := cacheBranch(ctx, o, g, entry, repo)
	if err != nil {
		return fail(o.Stderr, err)
	}
	res, err := core.Restore(ctx, core.RestoreOptions{Git: g, From: dest, Repo: at, To: dir, Branch: branch})
	if err != nil {
		// A checkout that failed after the copy still reports LFS objects that are missing.
		if res.LFS != nil {
			fail(o.Stderr, res.LFS)
		}
		return fail(o.Stderr, err)
	}
	return write(o.Stderr, o.Stdout, restoredText(res, at, dest.Name(), dir), restoredCode(o, res))
}

// restoredText says what a restore made.
func restoredText(res core.Restored, repo core.Repo, dest, dir string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Restored %s from %s into %s.\n", repo.Label(), dest, dir)
	if res.Branch != "" {
		fmt.Fprintf(&b, "Checked out %s.\n", strings.TrimPrefix(res.Branch, "refs/heads/"))
	} else {
		short := make([]string, len(res.Branches))
		for i, br := range res.Branches {
			short[i] = strings.TrimPrefix(br, "refs/heads/")
		}
		fmt.Fprintf(&b, "Checked out nothing: the copy's HEAD names no branch it has. Its branches: %s.\n", strings.Join(short, ", "))
	}
	b.WriteString("Archived refs are under refs/gbu/archive/; list them with \"gbu restore --before\" or git for-each-ref.\n")
	return b.String()
}

// restoredCode reports LFS objects a restore lacks, which fail it although the history is in
// place.
func restoredCode(o Options, res core.Restored) int {
	if res.LFS != nil {
		return fail(o.Stderr, fmt.Errorf("the history is restored, but %w", res.LFS))
	}
	return ExitOK
}

// listArchived prints the archive refs of repo at dest made before until, oldest first.
func listArchived(ctx context.Context, o Options, dest core.Restorer, repo core.Repo, until time.Time, shown string) int {
	refs, err := dest.Refs(ctx, repo)
	if err != nil {
		return fail(o.Stderr, err)
	}
	archived, err := core.ArchivedBefore(refs, until)
	if err != nil {
		return fail(o.Stderr, err)
	}
	var b strings.Builder
	for _, a := range archived {
		fmt.Fprintf(&b, "%s %s\n", a.Object, a.Archive)
	}
	fmt.Fprintf(&b, "%d archived %s before %s in %s at %s.", len(archived), plural(len(archived), "ref"), shown, repo.Label(), dest.Name())
	if len(archived) > 0 {
		b.WriteString(" In a restored repo, git branch <name> <archived ref> brings one back.")
	}
	b.WriteString("\n")
	return write(o.Stderr, o.Stdout, b.String(), ExitOK)
}

// parseRepo reads a repo named by its folder, <host>/<owner>/<name>.git, as the run summary
// and gbu status print it. The .git is optional.
func parseRepo(s string) (core.Repo, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 3 {
		return core.Repo{}, fmt.Errorf("repo %q: name it by its folder, <host>/<owner>/<name>.git, as gbu status does", s)
	}
	repo := core.Repo{Host: parts[0], Owner: parts[1], Name: strings.TrimSuffix(parts[2], ".git")}
	if _, err := repo.Path(); err != nil {
		return core.Repo{}, err
	}
	return repo, nil
}

// parseBefore reads --before: a day, read as midnight UTC, or an RFC 3339 time.
func parseBefore(s string) (time.Time, error) {
	if t, err := time.Parse(beforeDay, s); err == nil {
		return t, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("--before %q: want YYYY-MM-DD or an RFC 3339 time such as 2026-12-05T09:00:00Z", s)
	}
	return t, nil
}

// restoreState reads the run state, for where each destination keeps a repo and which last
// backed it up. A machine with no state, or one a run would discard, restores without it.
func restoreState(o Options) (*core.State, error) {
	dir, err := config.StateDir(o.Env)
	if err != nil {
		return nil, err
	}
	st, err := core.ReadState(filepath.Join(dir, StateFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &core.State{}, nil
	case errors.Is(err, core.ErrStateMismatch):
		write(o.Stderr, o.Stderr, fmt.Sprintf("gbu: %s; restoring without it\n", indent(err)), ExitOK)
		return &core.State{}, nil
	case err != nil:
		return nil, fmt.Errorf("read the run state: %w", err)
	}
	return st, nil
}

// findRepo returns the state's entry for the repo named repo: the one whose cache folder it
// is, else one that a destination keeps there, as after a rename the destination couldn't
// follow. It returns nil when the state has none.
func findRepo(st *core.State, repo core.Repo) *core.RepoState {
	want := core.Place{Host: repo.Host, Owner: repo.Owner, Name: repo.Name}
	var atDest *core.RepoState
	for _, key := range slices.Sorted(maps.Keys(st.Repos)) {
		r := st.Repos[key]
		if r.Place == want {
			return r
		}
		for _, d := range r.Destinations {
			if d.Place == want && atDest == nil {
				atDest = r
			}
		}
	}
	return atDest
}

// pickDestination returns the destination called from, or with from empty the config's only
// destination, or else the one that most recently backed the repo up, the first in config
// order on a tie (record 0020).
func pickDestination(dests []core.Destination, from string, entry *core.RepoState, repo core.Repo) (core.Restorer, error) {
	names := make([]string, len(dests))
	for i, d := range dests {
		names[i] = d.Name()
	}
	var pick core.Destination
	switch {
	case from != "":
		i := slices.Index(names, from)
		if i < 0 {
			return nil, fmt.Errorf("the config has no destination %q; it has %s", from, strings.Join(names, ", "))
		}
		pick = dests[i]
	case len(dests) == 1:
		pick = dests[0]
	case entry != nil:
		var last time.Time
		for _, d := range dests {
			ds := entry.Destinations[d.Name()]
			if ds != nil && ds.Result.Status == core.StatusOK && (pick == nil || ds.Result.At.After(last)) {
				pick, last = d, ds.Result.At
			}
		}
	}
	if pick == nil {
		return nil, fmt.Errorf("the run state shows no destination that backed up %s; name one with --from: %s",
			repo.Label(), strings.Join(names, ", "))
	}
	r, ok := pick.(core.Restorer)
	if !ok {
		return nil, fmt.Errorf("destination %s can't restore", pick.Name())
	}
	return r, nil
}

// cacheBranch returns the branch the repo's cache HEAD names, the default branch the last run
// recorded, or "" when this machine has no cache of the repo or its HEAD names no branch.
func cacheBranch(ctx context.Context, o Options, g *git.Runner, entry *core.RepoState, repo core.Repo) (string, error) {
	data, err := config.DataDir(o.Env)
	if err != nil {
		return "", err
	}
	place := cmp.Or(entryPlace(entry), core.Place{Host: repo.Host, Owner: repo.Owner, Name: repo.Name})
	rel, err := core.Repo{Host: place.Host, Owner: place.Owner, Name: place.Name}.Path()
	if err != nil {
		return "", err
	}
	cache := filepath.Join(data, "mirrors", rel)
	if _, err := os.Stat(filepath.Join(cache, "HEAD")); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	head, err := g.DefaultBranch(ctx, cache)
	if errors.Is(err, git.ErrNoHEAD) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the default branch from the cache at %s: %w", cache, err)
	}
	return head, nil
}

// entryPlace returns entry's cache folder, or the zero Place for no entry.
func entryPlace(entry *core.RepoState) core.Place {
	if entry == nil {
		return core.Place{}
	}
	return entry.Place
}
