package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/cli"
	"github.com/dylanfisher/git-backup-utility/internal/config"
)

// noEnv is an environment with no home folder and no XDG variables, as when HOME is unset.
var noEnv = config.Env{Getenv: func(string) string { return "" }}

func TestCommandsWithoutPathsNeedNoHome(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"version"}, {"-h"}, {"run", "-h"}, nil, {"backup"}} {
		h := newHome(t)
		h.env = noEnv

		res := h.gbu(args...)

		if res.code == cli.ExitFailed || strings.Contains(res.stderr, "home") {
			t.Errorf("gbu %v: exit %d, stderr %q; want it to work without a home folder", args, res.code, res.stderr)
		}
	}
}

func TestRunWithoutHomeUsesXDGAndConfigFlag(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	src := h.newSource()
	h.writeConfig([]string{src.Dir}, h.dest)
	h.env.Home = ""

	res := h.gbu("run", "--config", h.config)

	if res.code != cli.ExitOK {
		t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", res.code, res.stdout, res.stderr)
	}
	if !exists(filepath.Join(h.dest, h.relPath(src.Dir))) {
		t.Error("the repo wasn't backed up")
	}
}

func TestInitWithoutHomeOrXDGSaysWhatToSet(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	h.env = noEnv

	res := h.gbu("init")

	if res.code != cli.ExitFailed || !strings.Contains(res.stderr, "set HOME or XDG_CONFIG_HOME") {
		t.Errorf("exit %d, stderr %q; want the failure and what to set", res.code, res.stderr)
	}
}

func TestInitIntoAFolderSaysItIsAFolder(t *testing.T) {
	t.Parallel()
	h := newHome(t)
	dir := t.TempDir()

	res := h.gbu("init", "--config", dir)

	if res.code != cli.ExitFailed || !strings.Contains(res.stderr, dir+" is a folder") {
		t.Errorf("exit %d, stderr %q; want it to say the path is a folder", res.code, res.stderr)
	}
}

// The tests below change the process's PATH or working folder, so they can't run in parallel.
// Go runs them before any parallel test resumes.

func TestRunWithoutGitOnPathNamesTheRequirement(t *testing.T) {
	h := newHome(t)
	h.writeConfig([]string{filepath.Join(t.TempDir(), "repo")}, h.dest)
	t.Setenv("PATH", t.TempDir())

	res := h.gbu("run")

	if res.code != cli.ExitFailed || !strings.Contains(res.stderr, "no git binary on PATH") ||
		!strings.Contains(res.stderr, "2.32.0 or later") {
		t.Errorf("exit %d, stderr %q; want the missing git and the version gbu needs", res.code, res.stderr)
	}
}

func TestRunWithOldGitNamesTheRequirement(t *testing.T) {
	h := newHome(t)
	h.writeConfig([]string{filepath.Join(t.TempDir(), "repo")}, h.dest)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho 'git version 2.1.0'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	res := h.gbu("run")

	if res.code != cli.ExitFailed || !strings.Contains(res.stderr, "version 2.1.0; gbu needs 2.32.0 or later") {
		t.Errorf("exit %d, stderr %q; want both versions", res.code, res.stderr)
	}
	if exists(h.state) || exists(h.data) {
		t.Error("a run that couldn't start git created its folders")
	}
}

func TestRelativeConfigFlagIsFromTheWorkingFolder(t *testing.T) {
	h := newHome(t)
	dir := t.TempDir()
	t.Chdir(dir)

	res := h.gbu("init", "--config", "mine.json")

	if res.code != cli.ExitOK {
		t.Fatalf("init: exit %d, stderr %q", res.code, res.stderr)
	}
	abs := filepath.Join(dir, "mine.json")
	if !exists(abs) || !strings.Contains(res.stdout, abs) {
		t.Errorf("init stdout %q; want %s written and named", res.stdout, abs)
	}

	res = h.gbu("run", "--dry-run", "--config", "mine.json")

	if res.code != cli.ExitFailed || !strings.Contains(res.stderr, abs+":") {
		t.Errorf("run: exit %d, stderr %q; want the config's errors at %s", res.code, res.stderr, abs)
	}
}
