package cli

import (
	"fmt"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// summary returns a run's summary as plain text for stdout, which reads the same in a terminal
// and in a scheduler's log: a line per source, a line per repo with what it archived, moved
// and any destination that failed, a line per repo its sources no longer list, and a last line with the
// totals that starts with the outcome. It never prints a clone URL, which may hold a
// password; a repo is named by its folder.
func summary(s core.Summary) string {
	var b strings.Builder
	what := "run"
	if s.DryRun {
		what = "dry run"
	}
	fmt.Fprintf(&b, "gbu %s started %s\n", what, s.Started.Format(time.RFC3339))
	if !s.ArchiveCutoff.IsZero() {
		fmt.Fprintf(&b, "archive refs dated before %s are removed\n", s.ArchiveCutoff.UTC().Format(time.RFC3339))
	}
	for _, src := range s.Sources {
		if src.Err != nil {
			fmt.Fprintf(&b, "source %s: failed after %d %s: %s\n", src.Name, src.Listed, plural(src.Listed, "repo"), indent(src.Err))
			continue
		}
		fmt.Fprintf(&b, "source %s: %d %s\n", src.Name, src.Listed, plural(src.Listed, "repo"))
	}
	var t totals
	for _, r := range s.Repos {
		t.add(r)
		writeRepo(&b, r)
	}
	for _, u := range s.Unlisted {
		fmt.Fprintf(&b, "no longer listed by its sources, backup kept: %s\n", u)
	}
	if s.StateErr != nil {
		fmt.Fprintf(&b, "state: %s\n", indent(s.StateErr))
	}
	b.WriteString(t.line(s))
	return b.String()
}

// writeRepo writes one repo's lines.
func writeRepo(b *strings.Builder, r core.RepoResult) {
	name := r.Repo.Label()
	switch r.Status {
	case core.StatusPlanned:
		dests := make([]string, len(r.Destinations))
		for i, d := range r.Destinations {
			dests[i] = d.Name
		}
		fmt.Fprintf(b, "would back up %s to %s\n", name, strings.Join(dests, ", "))
		for _, a := range r.ArchivesRemoved {
			fmt.Fprintf(b, "  would remove %s from the cache\n", a.Archive)
		}
		for _, d := range r.Destinations {
			for _, a := range d.ArchivesRemoved {
				fmt.Fprintf(b, "  would remove %s from destination %s\n", a.Archive, d.Name)
			}
		}
		for _, d := range r.Destinations {
			if d.Status == core.StatusFailed {
				fmt.Fprintf(b, "  destination %s: failed: %s\n", d.Name, indent(d.Err))
			}
		}
		return
	case core.StatusFailed:
		fmt.Fprintf(b, "%s: failed: %s\n", name, indent(r.Err))
	case core.StatusSkipped:
		fmt.Fprintf(b, "%s: skipped, the run was canceled first\n", name)
	case core.StatusAbsent:
		fmt.Fprintf(b, "%s: skipped, not found upstream, as for a wiki with no pages yet\n", name)
	default:
		fmt.Fprintf(b, "%s: %s, %d %s changed\n", name, r.Status, r.Changed, plural(r.Changed, "ref"))
	}
	for _, a := range r.Archived {
		fmt.Fprintf(b, "  archived %s at %s as %s\n", a.Ref, a.Object, a.Archive)
	}
	if r.MovedFrom != "" {
		fmt.Fprintf(b, "  renamed upstream from %s; moved the cache\n", r.MovedFrom)
	}
	if n := len(r.ArchivesRemoved); n > 0 {
		fmt.Fprintf(b, "  removed %d archive %s from the cache\n", n, plural(n, "ref"))
	}
	for _, d := range r.Destinations {
		if n := len(d.ArchivesRemoved); n > 0 {
			fmt.Fprintf(b, "  destination %s: removed %d archive %s\n", d.Name, n, plural(n, "ref"))
		}
	}
	// Moves happen before the fetch, so they are reported even for a repo that failed.
	for _, d := range r.Destinations {
		switch {
		case d.MovedFrom != "":
			fmt.Fprintf(b, "  destination %s: moved from %s\n", d.Name, d.MovedFrom)
		case d.Left != "":
			fmt.Fprintf(b, "  destination %s: the old copy stays at %s\n", d.Name, d.Left)
		}
	}
	for _, d := range r.Destinations {
		switch {
		case d.Status == core.StatusFailed:
			// A repo that failed only in its LFS fetch still updates its destinations.
			fmt.Fprintf(b, "  destination %s: failed: %s\n", d.Name, indent(d.Err))
		case d.Status == core.StatusSkipped && r.Status == core.StatusOK:
			// A failed repo's destinations are skipped by design, so only an ok repo's are
			// skipped by a cancel.
			fmt.Fprintf(b, "  destination %s: skipped, the run was canceled first\n", d.Name)
		}
	}
}

// totals counts a run's outcomes for the summary's last line.
type totals struct {
	repos, ok, failed, skipped, planned, archived, destFailed int
	// removed counts the archive refs removed, or a dry run would remove, in every place.
	removed int
}

func (t *totals) add(r core.RepoResult) {
	t.repos++
	t.archived += len(r.Archived)
	t.removed += len(r.ArchivesRemoved)
	for _, d := range r.Destinations {
		t.removed += len(d.ArchivesRemoved)
	}
	switch r.Status {
	case core.StatusOK:
		t.ok++
	case core.StatusFailed:
		t.failed++
	case core.StatusSkipped, core.StatusAbsent:
		t.skipped++
	case core.StatusPlanned:
		t.planned++
	}
	for _, d := range r.Destinations {
		if d.Status == core.StatusFailed {
			t.destFailed++
		}
	}
}

// The outcomes of a run, as the summary's last line and gbu status name them.
const (
	outcomeOK       = "ok"
	outcomeFailed   = "failed"
	outcomeCanceled = "canceled"
)

// runOutcome returns a run's outcome. A canceled run also failed; canceled is the more specific.
func runOutcome(canceled, failed bool) string {
	switch {
	case canceled:
		return outcomeCanceled
	case failed:
		return outcomeFailed
	}
	return outcomeOK
}

// line returns the summary's last line. It starts with the outcome, so a reader or a grep of
// a log finds it first: "ok", "failed" or "canceled".
func (t totals) line(s core.Summary) string {
	outcome := runOutcome(s.Canceled, s.Failed())
	took := s.Finished.Sub(s.Started).Round(100 * time.Millisecond)
	if s.DryRun {
		removal := ""
		if !s.ArchiveCutoff.IsZero() {
			removal = fmt.Sprintf("%d archive %s would be removed; ", t.removed, plural(t.removed, "ref"))
		}
		return fmt.Sprintf("dry run %s: %d of %d %s would be backed up; %snothing was written\n",
			outcome, t.planned, t.repos, plural(t.repos, "repo"), removal)
	}
	parts := []string{fmt.Sprintf("%d %s", t.repos, plural(t.repos, "repo")), fmt.Sprintf("%d ok", t.ok)}
	if t.failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", t.failed))
	}
	if t.skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", t.skipped))
	}
	if t.destFailed > 0 {
		parts = append(parts, fmt.Sprintf("%d destination %s failed", t.destFailed, plural(t.destFailed, "update")))
	}
	if failed := countFailedSources(s); failed > 0 {
		parts = append(parts, fmt.Sprintf("%d %s failed to list", failed, plural(failed, "source")))
	}
	parts = append(parts, fmt.Sprintf("%d %s archived", t.archived, plural(t.archived, "ref")))
	if !s.ArchiveCutoff.IsZero() {
		parts = append(parts, fmt.Sprintf("%d archive %s removed", t.removed, plural(t.removed, "ref")))
	}
	return fmt.Sprintf("run %s: %s, in %v\n", outcome, strings.Join(parts, ", "), took)
}

func countFailedSources(s core.Summary) int {
	n := 0
	for _, src := range s.Sources {
		if src.Err != nil {
			n++
		}
	}
	return n
}

// plural returns noun, with an "s" unless n is 1.
func plural(n int, noun string) string {
	if n == 1 {
		return noun
	}
	return noun + "s"
}

// indent returns err's message with every line after the first indented, so git's multi-line
// stderr stays under the line it belongs to.
func indent(err error) string { return indentText(err.Error()) }

// indentText returns s with every line after the first indented, as indent does for an error.
func indentText(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i] != "" { // an empty line stays empty, with no trailing spaces in a log
			lines[i] = "    " + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}
