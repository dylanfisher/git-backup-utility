package local_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

// TestInterruptedUpdateKeepsPreviousRefs cancels a real git fetch while it waits for the cache
// to send its refs and objects, by giving it an upload-pack that never answers.
func TestInterruptedUpdateKeepsPreviousRefs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	if err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, f.mustPath(t))
	before := f.refs(t, dest, "")
	f.src.Commit("three")
	f.src.Git("tag", "v3")
	f.sync(t)

	ctx, cancel := context.WithCancel(t.Context())
	started := filepath.Join(t.TempDir(), "started")
	stalled := local.New("disk", root, stallingRunner(t, started), f.clk)
	done := make(chan error, 1)
	go func() { done <- stalled.Update(ctx, f.repo, f.cache) }()
	waitFor(t, "the fetch to start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	cancel()

	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Update = %v, want context.Canceled", err)
	}
	if got := f.refs(t, dest, ""); !maps.Equal(got, before) {
		t.Errorf("after the interrupted fetch, refs = %v, want them unchanged at %v", got, before)
	}
	err := filepath.WalkDir(dest, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".lock") {
			t.Errorf("the interrupted fetch left %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatalf("the Update after the interrupted one failed: %v", err)
	}
	if got, want := f.refs(t, dest, ""), f.wantRefs(t); !maps.Equal(got, want) {
		t.Errorf("after the next Update, refs = %v, want %v", got, want)
	}
}

// stallingRunner returns a runner whose git is the real one, except that a fetch runs with an
// upload-pack that creates the file started and then waits forever.
func stallingRunner(t *testing.T, started string) *git.Runner {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stall := filepath.Join(dir, "stall")
	writeScript(t, stall, "touch '"+started+"'\nexec sleep 600")
	// The runner puts --git-dir=... first and the subcommand second.
	writeScript(t, filepath.Join(dir, "git"), `if [ "$2" = fetch ]; then
	gitdir=$1; shift 2
	exec '`+gitPath+`' "$gitdir" fetch --upload-pack='`+stall+`' "$@"
fi
exec '`+gitPath+`' "$@"`)
	r, err := git.New(t.Context(), git.Options{Path: filepath.Join(dir, "git"), Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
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
