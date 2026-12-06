package s3_test

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

// newPrefix is where fixture.repo lives once renamed to proj2.
const newPrefix = "backups/example.com/me/proj2.git/"

// contents returns the objects under prefix, by key relative to it.
func contents(fake *fakeS3, prefix string) map[string]string {
	out := map[string]string{}
	for _, key := range fake.keys(prefix) {
		b, _ := fake.object(key)
		out[strings.TrimPrefix(key, prefix)] = string(b)
	}
	return out
}

// A rename copies every object to the new prefix, refs last, and only then deletes the old
// prefix, refs first.
func TestRenameCopiesThenDeletes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := contents(fake, repoPrefix)
	to := f.repo
	to.Name = "proj2"
	left, err := d.Rename(t.Context(), f.repo, to)
	if err != nil || left != "" {
		t.Fatalf("rename = %q, %v; want \"\", nil", left, err)
	}
	if got := contents(fake, newPrefix); !maps.Equal(got, before) {
		t.Errorf("new prefix holds %v\nwant %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(before)))
	}
	if left := fake.keys(repoPrefix); len(left) != 0 {
		t.Errorf("old prefix still holds %v", left)
	}

	var copies, deletes []string
	for _, op := range fake.ops() {
		if key, ok := strings.CutPrefix(op, "CopyObject "+newPrefix); ok {
			if len(deletes) > 0 {
				t.Errorf("copied %s after a delete", key)
			}
			copies = append(copies, key)
		}
		if key, ok := strings.CutPrefix(op, "DeleteObject "+repoPrefix); ok {
			deletes = append(deletes, key)
		}
	}
	if n := len(copies); n < 2 || copies[n-2] != "packed-refs" || copies[n-1] != "HEAD" {
		t.Errorf("copies = %v, want packed-refs then HEAD last", copies)
	}
	if len(deletes) < 2 || !slices.Contains(deletes[:2], "HEAD") || !slices.Contains(deletes[:2], "packed-refs") {
		t.Errorf("deletes = %v, want HEAD and packed-refs first", deletes)
	}
	f.download(t, fake, newPrefix)
}

// A repo with nothing at its old prefix is fs.ErrNotExist, and nothing changes.
func TestRenameWithNothingToMove(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	to := f.repo
	to.Name = "proj2"
	_, err := newDest(t, f, fake).Rename(t.Context(), f.repo, to)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("rename = %v, want fs.ErrNotExist", err)
	}
	checkNoWrites(t, fake)
}

// A rename to the prefix the copy is at already is fs.ErrNotExist: from has no copy of its
// own, and nothing changes.
func TestRenameToTheSamePrefix(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := len(fake.ops())
	if _, err := d.Rename(t.Context(), f.repo, f.repo); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("rename = %v, want fs.ErrNotExist", err)
	}
	for _, op := range fake.ops()[before:] {
		if !strings.HasPrefix(op, "ListObjectsV2") {
			t.Errorf("a rename to the same prefix made %s", op)
		}
	}
}

// A new prefix that already holds a repo is fs.ErrExist, and nothing changes at either.
func TestRenameOntoAnotherRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	to := f.repo
	to.Name = "proj2"
	for _, repo := range []core.Repo{f.repo, to} {
		if err := d.Update(t.Context(), repo, f.cache); err != nil {
			t.Fatal(err)
		}
	}
	before := len(fake.ops())
	_, err := d.Rename(t.Context(), f.repo, to)
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("rename = %v, want fs.ErrExist", err)
	}
	for _, op := range fake.ops()[before:] {
		if !strings.HasPrefix(op, "ListObjectsV2") {
			t.Errorf("a refused rename made %s", op)
		}
	}
}

// A rename stopped partway through the copy leaves the old prefix whole, and the next one
// finishes the move over the partial copy.
func TestRenameInterruptedMidCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := contents(fake, repoPrefix)
	to := f.repo
	to.Name = "proj2"
	copied := 0
	fake.setFail(func(op, _ string) bool {
		if op != "CopyObject" {
			return false
		}
		copied++
		return copied == 2
	})
	if _, err := d.Rename(t.Context(), f.repo, to); err == nil {
		t.Fatal("rename with a failing copy succeeded")
	}
	if got := contents(fake, repoPrefix); !maps.Equal(got, before) {
		t.Errorf("old prefix changed: %v", slices.Sorted(maps.Keys(got)))
	}
	if _, ok := fake.object(newPrefix + "packed-refs"); ok {
		t.Error("the partial copy has packed-refs")
	}

	fake.setFail(nil)
	if _, err := d.Rename(t.Context(), f.repo, to); err != nil {
		t.Fatalf("rename after the interrupted one = %v", err)
	}
	if got := contents(fake, newPrefix); !maps.Equal(got, before) {
		t.Errorf("new prefix holds %v", slices.Sorted(maps.Keys(got)))
	}
	if left := fake.keys(repoPrefix); len(left) != 0 {
		t.Errorf("old prefix still holds %v", left)
	}
}

// A rename stopped while deleting the old prefix is finished by the next one: the new copy is
// whole and the old prefix has no refs.
func TestRenameInterruptedMidDelete(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	fake := newFakeS3(t)
	d := newDest(t, f, fake)
	if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
		t.Fatal(err)
	}
	before := contents(fake, repoPrefix)
	to := f.repo
	to.Name = "proj2"
	fake.setFail(func(op, key string) bool {
		return op == "DeleteObject" && isPackFile(strings.TrimPrefix(key, repoPrefix))
	})
	if _, err := d.Rename(t.Context(), f.repo, to); err == nil {
		t.Fatal("rename with a failing delete succeeded")
	}
	fake.setFail(nil)
	if left, err := d.Rename(t.Context(), f.repo, to); err != nil || left != "" {
		t.Fatalf("rename after the interrupted one = %q, %v", left, err)
	}
	if got := contents(fake, newPrefix); !maps.Equal(got, before) {
		t.Errorf("new prefix holds %v", slices.Sorted(maps.Keys(got)))
	}
	if left := fake.keys(repoPrefix); len(left) != 0 {
		t.Errorf("old prefix still holds %v", left)
	}
}

// A rename stopped between packed-refs and HEAD, in its copy or in its delete, is finished by
// the next one.
func TestRenameInterruptedBetweenRefs(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, op, key string }{
		{"copy stopped before HEAD", "CopyObject", newPrefix + "HEAD"},
		{"delete stopped before packed-refs", "DeleteObject", repoPrefix + "packed-refs"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			fake := newFakeS3(t)
			d := newDest(t, f, fake)
			if err := d.Update(t.Context(), f.repo, f.cache); err != nil {
				t.Fatal(err)
			}
			before := contents(fake, repoPrefix)
			to := f.repo
			to.Name = "proj2"
			fake.setFail(func(op, key string) bool { return op == tt.op && key == tt.key })
			if _, err := d.Rename(t.Context(), f.repo, to); err == nil {
				t.Fatal("rename with a failing request succeeded")
			}
			fake.setFail(nil)
			if left, err := d.Rename(t.Context(), f.repo, to); err != nil || left != "" {
				t.Fatalf("rename after the interrupted one = %q, %v", left, err)
			}
			if got := contents(fake, newPrefix); !maps.Equal(got, before) {
				t.Errorf("new prefix holds %v", slices.Sorted(maps.Keys(got)))
			}
			if left := fake.keys(repoPrefix); len(left) != 0 {
				t.Errorf("old prefix still holds %v", left)
			}
		})
	}
}

func checkNoWrites(t *testing.T, fake *fakeS3) {
	t.Helper()
	for _, op := range fake.ops() {
		if !strings.HasPrefix(op, "ListObjectsV2") && !strings.HasPrefix(op, "GetObject") {
			t.Errorf("made %s", op)
		}
	}
}
