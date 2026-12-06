package git_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git/gittest"
)

// fakeGit writes a shell script that stands in for git: it answers `git version` with
// versionLine and runs body for anything else.
func fakeGit(t *testing.T, versionLine, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo '" + versionLine + "'; exit 0; fi\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// waitFor polls cond until it holds, failing the test after a generous bound.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestNewRejectsOldGit(t *testing.T) {
	t.Parallel()
	path := fakeGit(t, "git version 2.30.1 (Apple Git-130)", "exit 1")

	_, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})

	if err == nil || !strings.Contains(err.Error(), "2.30.1") || !strings.Contains(err.Error(), "2.32.0") {
		t.Fatalf("New = %v, want an error naming 2.30.1 and 2.32.0", err)
	}
}

func TestNewRejectsMissingTimeout(t *testing.T) {
	t.Parallel()
	if _, err := git.New(t.Context(), git.Options{}); err == nil {
		t.Fatal("New with no timeout succeeded, want an error")
	}
}

func TestRunTimesOut(t *testing.T) {
	t.Parallel()
	path := fakeGit(t, "git version 2.40.0", "exec sleep 600")
	// New runs `git version` under the same deadline; under a loaded test run the fake git's
	// shell can take longer than the short deadline just to start, so New gets a long one.
	r, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	git.SetTimeout(r, 200*time.Millisecond)

	_, err = r.Run(t.Context(), git.Cmd{Args: []string{"fetch"}})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want context.DeadlineExceeded", err)
	}
	var gerr *git.Error
	if !errors.As(err, &gerr) || gerr.Subcommand != "fetch" {
		t.Errorf("Run = %#v, want a *git.Error for fetch", err)
	}
}

func TestCancelKillsGitAndItsChildren(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The stand-in starts a child of its own, as git starts git-remote-https or ssh, and
	// records the child's pid once it runs.
	path := fakeGit(t, "git version 2.40.0", "sleep 600 &\necho $! > "+pidFile+".tmp\nmv "+pidFile+".tmp "+pidFile+"\nwait")
	r, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, git.Cmd{Args: []string{"fetch"}})
		done <- err
	}()

	var pid int
	waitFor(t, "the child's pid", func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	waitFor(t, "the child to exit", func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	})
}

func TestCancelKillsGitThatIgnoresSIGTERM(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The ignored SIGTERM survives exec, so the sleep that replaces the shell ignores it too.
	path := fakeGit(t, "git version 2.40.0", "trap '' TERM\necho $$ > "+pidFile+".tmp\nmv "+pidFile+".tmp "+pidFile+"\nexec sleep 600")
	r, err := git.New(t.Context(), git.Options{Path: path, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	git.SetWaitDelay(r, 50*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := r.Run(ctx, git.Cmd{Args: []string{"fetch"}})
		done <- err
	}()
	var pid int
	waitFor(t, "the stand-in's pid", func() bool {
		b, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(b)))
		return err == nil
	})

	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want context.Canceled", err)
	}
	waitFor(t, "the stand-in to exit", func() bool {
		return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
	})
}

func TestRunErrorCarriesStderrAndNotEnv(t *testing.T) {
	t.Parallel()
	r := gittest.Runner(t)
	repo := gittest.NewRepo(t, r)

	_, err := r.Run(t.Context(), git.Cmd{Dir: repo.Dir, Args: []string{"rev-parse", "--verify", "no-such-ref"}, Env: []string{"GBU_TEST_SECRET=hunter2"}})

	var gerr *git.Error
	if !errors.As(err, &gerr) {
		t.Fatalf("Run = %v, want a *git.Error", err)
	}
	if gerr.Subcommand != "rev-parse" || gerr.ExitCode != 128 || !strings.Contains(gerr.Stderr, "fatal") {
		t.Errorf("Error = %+v, want rev-parse, exit 128 and git's fatal message", gerr)
	}
	if !strings.Contains(err.Error(), "fatal") {
		t.Errorf("Error() = %q, want git's stderr in it", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("Error() = %q, leaks the environment", err)
	}
}

// TestFetchIgnoresOutsideConfig puts a url.insteadOf rule everywhere the user's git would
// read one, and checks that a plain git follows it but the runner's fetch doesn't. Not
// parallel: it sets the process environment.
func TestFetchIgnoresOutsideConfig(t *testing.T) {
	r := gittest.Runner(t)
	src := gittest.NewRepo(t, r)
	want := src.Commit("one")
	rule := "[url \"/nonexistent/gbu-test\"]\n\tinsteadOf = " + src.Dir + "\n"
	writeRule := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rule), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	key := "url./nonexistent/gbu-test.insteadOf"

	tests := []struct {
		name  string
		setup func(t *testing.T, dir string)
	}{
		{"HOME/.gitconfig", func(t *testing.T, dir string) {
			writeRule(t, filepath.Join(dir, ".gitconfig"))
			t.Setenv("HOME", dir)
		}},
		{"XDG_CONFIG_HOME/git/config", func(t *testing.T, dir string) {
			writeRule(t, filepath.Join(dir, "git", "config"))
			t.Setenv("XDG_CONFIG_HOME", dir)
		}},
		{"GIT_CONFIG_GLOBAL", func(t *testing.T, dir string) {
			writeRule(t, filepath.Join(dir, "global"))
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "global"))
		}},
		{"GIT_CONFIG_SYSTEM", func(t *testing.T, dir string) {
			writeRule(t, filepath.Join(dir, "system"))
			t.Setenv("GIT_CONFIG_SYSTEM", filepath.Join(dir, "system"))
		}},
		{"GIT_CONFIG_PARAMETERS", func(t *testing.T, _ string) {
			t.Setenv("GIT_CONFIG_PARAMETERS", "'"+key+"'='"+src.Dir+"'")
		}},
		{"GIT_CONFIG_COUNT", func(t *testing.T, _ string) {
			t.Setenv("GIT_CONFIG_COUNT", "1")
			t.Setenv("GIT_CONFIG_KEY_0", key)
			t.Setenv("GIT_CONFIG_VALUE_0", src.Dir)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t, t.TempDir())
			// The rule has to work on a plain git, or this test proves nothing.
			plain := exec.CommandContext(t.Context(), "git", "ls-remote", src.Dir)
			plain.Dir = t.TempDir()
			if out, err := plain.CombinedOutput(); err == nil {
				t.Fatalf("plain git ignored the rule; output: %s", out)
			}
			cache := filepath.Join(t.TempDir(), "cache.git")
			if err := r.Init(t.Context(), cache, git.InitOptions{}); err != nil {
				t.Fatal(err)
			}

			if err := r.Fetch(t.Context(), cache, src.Dir, []string{"+refs/heads/*:refs/staged/*"}, false); err != nil {
				t.Fatalf("Fetch: %v", err)
			}

			got, err := r.ListRefs(t.Context(), cache, "")
			if err != nil {
				t.Fatal(err)
			}
			if got["refs/staged/main"] != want {
				t.Errorf("refs = %v, want refs/staged/main at %s", got, want)
			}
		})
	}
}
