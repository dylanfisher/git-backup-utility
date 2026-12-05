package core_test

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// The log names a repo by its folder, as the summary does, and keeps each failure to one line:
// the first line of the error. The summary carries the rest.
func TestRunLogNamesReposByFolderOnOneLine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.up.Commit("one")
	bad := core.Repo{Host: "example.com", Owner: "o", Name: "bad", CloneURL: filepath.Join(t.TempDir(), "missing")}
	sent := f.repo()
	sent.DefaultBranch = "main"
	f.dst.FailFor(sent, errors.New("disk full\nsecond line"))
	var log bytes.Buffer
	opts := f.options(coretest.NewSource("src", f.repo(), bad))
	opts.Log = slog.New(slog.NewTextHandler(&log, nil))

	f.runWith(opts)

	out := log.String()
	for _, want := range []string{
		"msg=fetched repo=example.com/o/up.git",
		"repo=example.com/o/bad.git err=\"git ls-remote: exit status 128: fatal: ",
		"repo=example.com/o/up.git destination=dst err=\"disk full\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `\n`) || strings.Contains(out, f.root) {
		t.Errorf("log holds an escaped newline or the cache root:\n%s", out)
	}
}
