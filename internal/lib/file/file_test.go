package file_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/file"
)

type doc struct {
	A string `json:"a"`
}

func TestWriteJSONThenReadJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "gbu", "state.json")
	if err := file.WriteJSON(path, doc{A: "one"}); err != nil {
		t.Fatalf("WriteJSON() error: %v", err)
	}
	if err := file.WriteJSON(path, doc{A: "two"}); err != nil {
		t.Fatalf("second WriteJSON() error: %v", err)
	}
	var got doc
	if err := file.ReadJSON(path, &got); err != nil {
		t.Fatalf("ReadJSON() error: %v", err)
	}
	if got.A != "two" {
		t.Errorf("read %+v, want the second write", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %v, want 0600", perm)
	}
	if left := entries(t, filepath.Dir(path)); len(left) != 1 {
		t.Errorf("folder holds %v, want only the file, no temp file", left)
	}
}

func TestReadJSONMissingFile(t *testing.T) {
	var got doc
	err := file.ReadJSON(filepath.Join(t.TempDir(), "none.json"), &got)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadJSON() error = %v, want fs.ErrNotExist", err)
	}
}

func TestReadJSONRefusesWhatDoesNotMatch(t *testing.T) {
	for name, body := range map[string]string{
		"unknown key":   `{"a": "x", "b": 1}`,
		"wrong type":    `{"a": 1}`,
		"trailing data": `{"a": "x"} {}`,
		"trailing }":    `{"a": "x"}}`,
		"trailing ]":    `{"a": "x"}]`,
		"truncated":     `{"a": "x"`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "s.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			var got doc
			err := file.ReadJSON(path, &got)
			if err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Errorf("ReadJSON(%s) error = %v, want a decode error", body, err)
			}
		})
	}
}

func TestMove(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "a", "x.git")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "HEAD"), []byte("ref"), 0o600); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "b", "c", "y.git")

	if err := file.Move(old, moved); err != nil {
		t.Fatalf("Move() error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(moved, "HEAD")); err != nil {
		t.Errorf("moved folder: %v", err)
	}
	if _, err := os.Lstat(old); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("old folder still there: %v", err)
	}
}

// A rename that changes only letter case finds the old folder at the new path on a
// case-insensitive disk (the macOS default); it is the same folder, so the move goes ahead.
func TestMoveChangesLetterCase(t *testing.T) {
	dir := t.TempDir()
	old, moved := filepath.Join(dir, "proj.git"), filepath.Join(dir, "Proj.git")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := file.Move(old, moved); err != nil {
		t.Fatalf("Move() error: %v", err)
	}
	if got := entries(t, dir); len(got) != 1 || got[0] != "Proj.git" {
		t.Errorf("folder holds %v, want [Proj.git]", got)
	}
}

func TestMoveMissingSource(t *testing.T) {
	dir := t.TempDir()
	err := file.Move(filepath.Join(dir, "none"), filepath.Join(dir, "new"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Move() error = %v, want fs.ErrNotExist", err)
	}
}

// os.Rename replaces an empty folder at the target on Linux; Move refuses any target that
// exists, empty or not, and leaves both alone.
func TestMoveRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	old, taken := filepath.Join(dir, "old"), filepath.Join(dir, "taken")
	for _, d := range []string{old, taken} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Move(old, taken); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("Move() error = %v, want fs.ErrExist", err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Errorf("old folder: %v", err)
	}
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	return names
}
