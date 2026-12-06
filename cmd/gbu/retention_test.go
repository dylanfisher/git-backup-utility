package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
)

// archive_days reaches the run: a dry run lists an archive ref dated years ago at the
// destination and keeps it, and the next run removes it and says so. The ref is dated in
// 2020, so the real clock gbu runs with puts it past any retention.
func TestRunRemovesArchivesPastArchiveDays(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	h.writeFile(h.config, fmt.Appendf(nil, `{
  "archive_days": 30,
  "sources": [{"kind": "list", "name": "mine", "repos": [%q]}],
  "destinations": [{"kind": "local", "name": "disk", "path": %q}],
}`, src.Dir, h.dest))
	if res := h.gbu("run"); res.code != cli.ExitOK {
		t.Fatalf("first run = %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	copyDir := filepath.Join(h.dest, h.relPath(src.Dir))
	old := "refs/gbu/archive/20200101T000000Z/refs/heads/gone"
	h.gitOut(copyDir, "update-ref", old, "refs/heads/trunk")

	res := h.gbu("run", "--dry-run")

	if want := "would remove " + old + " from destination disk"; res.code != cli.ExitOK || !strings.Contains(res.stdout, want) {
		t.Errorf("dry run = %d, want stdout with %q:\n%s\nstderr:\n%s", res.code, want, res.stdout, res.stderr)
	}
	if h.gitOut(copyDir, "for-each-ref", old) == "" {
		t.Fatalf("the dry run removed %s", old)
	}

	res = h.gbu("run")

	if want := "destination disk: removed 1 archive ref"; res.code != cli.ExitOK || !strings.Contains(res.stdout, want) {
		t.Errorf("run = %d, want stdout with %q:\n%s\nstderr:\n%s", res.code, want, res.stdout, res.stderr)
	}
	if got := h.gitOut(copyDir, "for-each-ref", old); got != "" {
		t.Errorf("%s is still at the destination: %s", old, got)
	}
}
