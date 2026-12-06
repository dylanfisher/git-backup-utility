package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var t0 = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func repo(name string) core.Repo {
	return core.Repo{Host: "github.com", Owner: "me", Name: name, CloneURL: "https://me:secret@github.com/me/" + name}
}

func TestSummaryOfAFailedRun(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started:  t0,
		Finished: t0.Add(1234 * time.Millisecond),
		Sources: []core.SourceResult{
			{Name: "mine", Listed: 3},
			{Name: "gh", Listed: 0, Err: errors.New("list: 503")},
		},
		Repos: []core.RepoResult{
			{
				Repo: repo("a"), Status: core.StatusOK, Changed: 1,
				Archived: []core.ArchivedRef{{
					Ref: "refs/heads/main", Object: "abc", Archive: "refs/gbu/archive/20261205T090000Z/refs/heads/main",
				}},
				Destinations: []core.DestResult{
					{Name: "disk", Status: core.StatusOK},
					{Name: "nas", Status: core.StatusFailed, Err: errors.New("git fetch: exit status 1\nfatal: one\n\nfatal: two")},
				},
			},
			{
				Repo: repo("b"), Status: core.StatusFailed, Err: errors.New("git fetch: exit status 128"),
				Destinations: []core.DestResult{{Name: "disk", Status: core.StatusSkipped}, {Name: "nas", Status: core.StatusSkipped}},
			},
			{Repo: core.Repo{Host: "h", Owner: "o/x", Name: "c"}, Status: core.StatusFailed, Err: errors.New("bad path")},
		},
	}

	want := `gbu run started 2026-12-05T09:00:00Z
source mine: 3 repos
source gh: failed after 0 repos: list: 503
github.com/me/a.git: ok, 1 ref changed
  archived refs/heads/main at abc as refs/gbu/archive/20261205T090000Z/refs/heads/main
  destination nas: failed: git fetch: exit status 1
    fatal: one

    fatal: two
github.com/me/b.git: failed: git fetch: exit status 128
"h/o/x/c": failed: bad path
run failed: 3 repos, 1 ok, 2 failed, 1 destination update failed, 1 source failed to list, 1 ref archived, in 1.2s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryOfRenamesAndUnlistedRepos(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0,
		Sources: []core.SourceResult{{Name: "mine", Listed: 2}},
		Repos: []core.RepoResult{
			{
				Repo: repo("new"), Status: core.StatusOK, MovedFrom: "github.com/me/old.git",
				Destinations: []core.DestResult{
					{Name: "disk", Status: core.StatusOK, MovedFrom: "github.com/me/old.git"},
					{Name: "nas", Status: core.StatusOK, Left: "ssh://nas/me/old.git"},
				},
			},
			{
				Repo: repo("b"), Status: core.StatusFailed, Err: errors.New("renamed upstream from github.com/me/a.git, but its cache folder can't move there"),
				Destinations: []core.DestResult{{Name: "disk", Status: core.StatusSkipped}, {Name: "nas", Status: core.StatusSkipped}},
			},
		},
		Unlisted: []string{"github.com/me/gone.git"},
		StateErr: errors.New("save the run state: disk full"),
	}

	want := `gbu run started 2026-12-05T09:00:00Z
source mine: 2 repos
github.com/me/new.git: ok, 0 refs changed
  renamed upstream from github.com/me/old.git; moved the cache
  destination disk: moved from github.com/me/old.git
  destination nas: the old copy stays at ssh://nas/me/old.git
github.com/me/b.git: failed: renamed upstream from github.com/me/a.git, but its cache folder can't move there
no longer listed by its sources, backup kept: github.com/me/gone.git
state: save the run state: disk full
run failed: 2 repos, 1 ok, 1 failed, 0 refs archived, in 0s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryOfACanceledRun(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0, Canceled: true,
		Sources: []core.SourceResult{{Name: "mine", Listed: 2}},
		Repos: []core.RepoResult{
			{Repo: repo("a"), Status: core.StatusOK, Destinations: []core.DestResult{{Name: "disk", Status: core.StatusSkipped}}},
			{Repo: repo("b"), Status: core.StatusSkipped, Destinations: []core.DestResult{{Name: "disk", Status: core.StatusSkipped}}},
		},
	}

	want := `gbu run started 2026-12-05T09:00:00Z
source mine: 2 repos
github.com/me/a.git: ok, 0 refs changed
  destination disk: skipped, the run was canceled first
github.com/me/b.git: skipped, the run was canceled first
run canceled: 2 repos, 1 ok, 1 skipped, 0 refs archived, in 0s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryOfADryRun(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0, DryRun: true,
		Sources: []core.SourceResult{{Name: "mine", Listed: 1}},
		Repos: []core.RepoResult{{
			Repo: repo("a"), Status: core.StatusPlanned,
			Destinations: []core.DestResult{{Name: "disk", Status: core.StatusPlanned}, {Name: "nas", Status: core.StatusPlanned}},
		}},
	}

	want := `gbu dry run started 2026-12-05T09:00:00Z
source mine: 1 repo
would back up github.com/me/a.git to disk, nas
dry run ok: 1 of 1 repo would be backed up; nothing was written
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

// A repo that failed only in its LFS fetch still had its destinations updated, so a
// destination that failed is shown under it.
func TestSummaryShowsDestinationsOfARepoThatFailedItsLFSFetch(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0,
		Sources: []core.SourceResult{{Name: "mine", Listed: 1}},
		Repos: []core.RepoResult{{
			Repo: repo("a"), Status: core.StatusFailed, Err: errors.New("fetch LFS objects: git lfs: exit status 2"),
			Destinations: []core.DestResult{
				{Name: "disk", Status: core.StatusOK},
				{Name: "nas", Status: core.StatusFailed, Err: errors.New("disk full")},
			},
		}},
	}

	want := `gbu run started 2026-12-05T09:00:00Z
source mine: 1 repo
github.com/me/a.git: failed: fetch LFS objects: git lfs: exit status 2
  destination nas: failed: disk full
run failed: 1 repo, 0 ok, 1 failed, 1 destination update failed, 0 refs archived, in 0s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

func TestSummaryOfAnAbsentRepo(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0,
		Sources: []core.SourceResult{{Name: "gh", Listed: 2}},
		Repos: []core.RepoResult{
			{Repo: repo("a"), Status: core.StatusOK, Destinations: []core.DestResult{{Name: "disk", Status: core.StatusOK}}},
			{
				Repo: repo("a.wiki"), Status: core.StatusAbsent, Err: errors.New("git ls-remote: exit status 128"),
				Destinations: []core.DestResult{{Name: "disk", Status: core.StatusSkipped}},
			},
		},
	}

	want := `gbu run started 2026-12-05T09:00:00Z
source gh: 2 repos
github.com/me/a.git: ok, 0 refs changed
github.com/me/a.wiki.git: skipped, not found upstream, as for a wiki with no pages yet
run ok: 2 repos, 1 ok, 1 skipped, 0 refs archived, in 0s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}
