package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
)

// A write that fails partway leaves no file behind (record 0009), so the next init isn't
// refused. Not parallel: it replaces writeConfig for the package.
func TestInitRemovesAHalfWrittenFile(t *testing.T) {
	writeConfig = func(f *os.File, b []byte) (int, error) {
		n, err := f.Write(b[:len(b)/2])
		if err != nil {
			t.Fatal(err)
		}
		return n, errors.New("disk full")
	}
	t.Cleanup(func() { writeConfig = (*os.File).Write })
	path := filepath.Join(t.TempDir(), "config.json")
	var stdout, stderr bytes.Buffer
	o := Options{Env: config.Env{Getenv: func(string) string { return "" }}, Stdout: &stdout, Stderr: &stderr}

	code := runInit(t.Context(), o, []string{"--config", path})

	if code != ExitFailed {
		t.Errorf("exit = %d, want %d", code, ExitFailed)
	}
	if !strings.Contains(stderr.String(), "disk full") {
		t.Errorf("stderr = %q, want the write's error", stderr.String())
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(%s) = %v, want the half-written file gone", path, err)
	}
}
