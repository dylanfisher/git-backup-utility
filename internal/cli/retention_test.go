package cli

import (
	"errors"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

const (
	archiveOld   = "refs/gbu/archive/20260101T000000Z/refs/heads/old"
	archiveOlder = "refs/gbu/archive/20250101T000000Z/refs/tags/v0"
)

var cutoff = t0.AddDate(0, 0, -90)

// A run with a retention says the cutoff, how many archive refs each place lost, and the
// total.
func TestSummaryOfARunThatRemovedArchives(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0, ArchiveCutoff: cutoff,
		Sources: []core.SourceResult{{Name: "gh", Listed: 2}},
		Repos: []core.RepoResult{
			{
				Repo: repo("a"), Status: core.StatusOK,
				ArchivesRemoved: []core.ArchivedRef{{Archive: archiveOld}, {Archive: archiveOlder}},
				Destinations: []core.DestResult{
					{Name: "disk", Status: core.StatusOK, ArchivesRemoved: []core.ArchivedRef{{Archive: archiveOld}}},
					{Name: "nas", Status: core.StatusOK},
				},
			},
			{Repo: repo("b"), Status: core.StatusOK, Destinations: []core.DestResult{{Name: "disk", Status: core.StatusOK}}},
		},
	}

	want := `gbu run started 2026-12-05T09:00:00Z
archive refs dated before 2026-09-06T09:00:00Z are removed
source gh: 2 repos
github.com/me/a.git: ok, 0 refs changed
  removed 2 archive refs from the cache
  destination disk: removed 1 archive ref
github.com/me/b.git: ok, 0 refs changed
run ok: 2 repos, 2 ok, 0 refs archived, 3 archive refs removed, in 0s
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}

// A dry run with a retention lists every archive ref it would remove, per place, and a
// destination it couldn't read.
func TestSummaryOfADryRunThatWouldRemoveArchives(t *testing.T) {
	t.Parallel()
	s := core.Summary{
		Started: t0, Finished: t0, DryRun: true, ArchiveCutoff: cutoff,
		Sources: []core.SourceResult{{Name: "gh", Listed: 1}},
		Repos: []core.RepoResult{{
			Repo: repo("a"), Status: core.StatusPlanned,
			ArchivesRemoved: []core.ArchivedRef{{Archive: archiveOlder}},
			Destinations: []core.DestResult{
				{Name: "disk", Status: core.StatusPlanned, ArchivesRemoved: []core.ArchivedRef{{Archive: archiveOlder}, {Archive: archiveOld}}},
				{Name: "nas", Status: core.StatusFailed, Err: errors.New("list archive refs: no route to host")},
			},
		}},
	}

	want := `gbu dry run started 2026-12-05T09:00:00Z
archive refs dated before 2026-09-06T09:00:00Z are removed
source gh: 1 repo
would back up github.com/me/a.git to disk, nas
  would remove ` + archiveOlder + ` from the cache
  would remove ` + archiveOlder + ` from destination disk
  would remove ` + archiveOld + ` from destination disk
  destination nas: failed: list archive refs: no route to host
dry run failed: 1 of 1 repo would be backed up; 3 archive refs would be removed; nothing was written
`
	if got := summary(s); got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}
