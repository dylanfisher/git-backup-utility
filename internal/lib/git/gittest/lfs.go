package gittest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// FakeOID is the LFS object a FakeLFS fetch writes into the repository's lfs/objects.
const FakeOID = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"

// fakeLFS is a stand-in git-lfs. It appends each call's arguments to $log as one line. For an
// http(s) remote, the last argument, it asks git for that remote's credential, as git-lfs does,
// and appends the username git's helper gave, or "no credential". A fetch writes FakeOID into
// $GIT_DIR/lfs/objects, as a real fetch stores an object. While $fail exists it fails instead.
// It writes the lfs.* and remote.* settings git gives it to $config, replacing the last call's.
const fakeLFS = `#!/bin/sh
log=%LOG%
fail=%FAIL%
config=%CONFIG%
printf '%s\n' "$*" >>"$log"
git config --get-regexp '^(lfs|remote)\.' >"$config"
if [ -e "$fail" ]; then echo "fake git-lfs: transfer failed" >&2; exit 2; fi
for remote; do :; done
case $remote in
http://*|https://*)
	user=$(printf 'url=%s\n\n' "$remote" | git credential fill 2>/dev/null | sed -n 's/^username=//p')
	printf 'credential %s\n' "${user:-no credential}" >>"$log" ;;
esac
if [ "$1" = fetch ]; then
	d="$GIT_DIR/lfs/objects/ab/cd"
	mkdir -p "$d" && printf 'lfs content' >"$d/` + FakeOID + `"
fi
`

// FakeLFS is a stand-in git-lfs first on PATH, which git runs for `git lfs`. It records its
// calls instead of transferring anything.
type FakeLFS struct {
	t      testing.TB
	log    string
	fail   string
	config string
}

// NewFakeLFS puts a FakeLFS first on PATH until the test ends. It sets PATH, so the test can't
// be parallel.
func NewFakeLFS(t *testing.T) *FakeLFS {
	t.Helper()
	dir := t.TempDir()
	f := &FakeLFS{t: t, log: filepath.Join(dir, "calls"), fail: filepath.Join(dir, "fail"), config: filepath.Join(dir, "config")}
	script := strings.NewReplacer("%LOG%", shellQuote(f.log), "%FAIL%", shellQuote(f.fail), "%CONFIG%", shellQuote(f.config)).Replace(fakeLFS)
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "git-lfs"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return f
}

// Fail makes every later call fail.
func (f *FakeLFS) Fail() {
	f.t.Helper()
	if err := os.WriteFile(f.fail, nil, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// Calls returns the lines the fake logged so far: each call's arguments, and after a call to
// an http(s) remote, "credential <username>".
func (f *FakeLFS) Calls() []string {
	f.t.Helper()
	return f.lines(f.log)
}

// Config returns the lfs.* and remote.* settings the last call saw, as git config
// --get-regexp prints them: "<key> <value>", keys lowercased but for a subsection.
func (f *FakeLFS) Config() []string {
	f.t.Helper()
	return f.lines(f.config)
}

func (f *FakeLFS) lines(path string) []string {
	f.t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) || err == nil && len(b) == 0 {
		return nil
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// HideLFS takes everything off PATH until the test ends, so git finds no git-lfs. A runner
// made before keeps working, since it runs git by its full path. It sets PATH, so the test
// can't be parallel.
func HideLFS(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

// RequireLFS skips the test unless git-lfs is on PATH: tests that move real LFS objects need
// it, and gbu works without it.
func RequireLFS(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs isn't on PATH, so the real LFS transfer isn't tested here")
	}
}

// shellQuote returns s in single quotes for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
