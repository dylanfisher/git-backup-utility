package local_test

import (
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/adapter/dest/local"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/git"
)

var _ core.Repacker = (*local.Destination)(nil)

// copyPacks returns how many pack files the copy at dest holds.
func copyPacks(t *testing.T, dest string) int {
	t.Helper()
	packs, err := filepath.Glob(filepath.Join(dest, "objects", "pack", "pack-*.pack"))
	if err != nil {
		t.Fatal(err)
	}
	return len(packs)
}

// A copy gains a pack with every update, since git never repacks it on its own, and Repack
// combines them, keeping every ref and object.
func TestRepackCombinesTheCopysPacks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	d := local.New("disk", root, f.r, f.clk)
	for i := range 4 {
		if i > 0 {
			f.src.Commit("more")
			f.sync(t)
		}
		if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(root, f.mustPath(t))
	before := copyPacks(t, dest)
	refs := f.refs(t, dest, "")
	if before < 4 {
		t.Fatalf("the copy holds %d packs after 4 updates, want at least 4", before)
	}

	if err := d.Repack(t.Context(), f.repo); err != nil {
		t.Fatal(err)
	}

	if got := copyPacks(t, dest); got >= before {
		t.Errorf("the copy holds %d packs after Repack, want fewer than %d", got, before)
	}
	if got := f.refs(t, dest, ""); !maps.Equal(got, refs) {
		t.Errorf("refs after Repack = %v, want %v", got, refs)
	}
	if err := d.Verify(t.Context(), f.repo, f.cache); err != nil {
		t.Errorf("Verify after Repack: %v", err)
	}
}

// A copy made by an earlier gbu, without maintenance.auto, gets it on the next update.
func TestUpdateTurnsOffMaintenanceInAnOlderCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := t.TempDir()
	dest := filepath.Join(root, f.mustPath(t))
	old := git.InitOptions{RefFormat: "files", Config: []git.Setting{{Key: "gc.auto", Value: "0"}, {Key: "fetch.unpackLimit", Value: "1"}}}
	if err := f.r.Init(t.Context(), dest, old); err != nil {
		t.Fatal(err)
	}

	if err := local.New("disk", root, f.r, f.clk).Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}

	out, err := f.r.Run(t.Context(), git.Cmd{GitDir: dest, Args: []string{"config", "--get", "maintenance.auto"}})
	if err != nil || strings.TrimSpace(string(out)) != "false" {
		t.Errorf("maintenance.auto = %q, %v; want false", out, err)
	}
}

// Repack of a repo with no copy fails rather than creating one.
func TestRepackWithoutACopyFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	err := local.New("disk", t.TempDir(), f.r, f.clk).Repack(t.Context(), f.repo)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Repack with no copy = %v, want fs.ErrNotExist", err)
	}
}
