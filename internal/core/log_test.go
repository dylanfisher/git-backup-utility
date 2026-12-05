package core_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// The log names a repo by its folder, as the summary does, and keeps each failure to one line:
// one line of the error. The summary carries the rest.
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

// git fetch writes "From <url>" before the line that says what went wrong, so a git error's log
// line carries its last fatal: or error: line instead of its first.
func TestLogLineCarriesGitsCause(t *testing.T) {
	t.Parallel()
	exit := errors.New("exit status 1")
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{
			"fetch",
			&git.Error{Subcommand: "fetch", Err: exit, Stderr: "From /srv/a\nerror: cannot lock ref 'refs/x': is at 1 but expected 2\n ! [new branch] main -> x  (unable to update local ref)"},
			"git fetch: exit status 1: error: cannot lock ref 'refs/x': is at 1 but expected 2",
		},
		{
			"last of several, wrapped",
			fmt.Errorf("stage: %w", &git.Error{Subcommand: "fetch", Err: exit, Stderr: "From h:a\nerror: one\nfatal: two\nhint: three"}),
			"stage: git fetch: exit status 1: fatal: two",
		},
		{
			"cause without userinfo",
			&git.Error{Subcommand: "fetch", Err: exit, Stderr: "fatal: unable to access 'https://me:secret@host/r/': 403"},
			"git fetch: exit status 1: fatal: unable to access 'https://host/r/': 403",
		},
		{
			"no cause line",
			&git.Error{Subcommand: "fetch", Err: exit, Stderr: "From /srv/a\nsomething else"},
			"git fetch: exit status 1: From /srv/a",
		},
		{"not git", errors.New("disk full\nsecond line"), "disk full"},
	} {
		if got := core.LogLine(tt.err); got != tt.want {
			t.Errorf("%s: LogLine() = %q, want %q", tt.name, got, tt.want)
		}
	}
}
