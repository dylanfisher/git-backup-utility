package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// write puts a file holding "s3cret\n" with mode perm in a temporary folder and returns its path.
func write(t *testing.T, perm os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Chmod, because WriteFile's mode is filtered by the umask.
	if err := os.Chmod(p, perm); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadsAPrivateFile(t *testing.T) {
	t.Parallel()
	for _, perm := range []os.FileMode{0o600, 0o400, 0o700} {
		got, err := New(write(t, perm)).Read(t.Context())
		if err != nil || got.Reveal() != "s3cret\n" {
			t.Errorf("mode %04o: Read = %q, %v; want the contents", perm, got.Reveal(), err)
		}
	}
}

func TestRefusesAFileOthersCanRead(t *testing.T) {
	t.Parallel()
	for _, perm := range []os.FileMode{0o644, 0o640, 0o604} {
		p := write(t, perm)

		got, err := New(p).Read(t.Context())

		if err == nil {
			t.Errorf("mode %04o: Read = %q, want an error", perm, got.Reveal())
			continue
		}
		if !strings.Contains(err.Error(), "readable by group or others") || !strings.Contains(err.Error(), "chmod 600") {
			t.Errorf("mode %04o: error = %q, want it to say why and how to fix it", perm, err)
		}
		if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("mode %04o: error = %q, shows the contents", perm, err)
		}
	}
}

func TestMissingFileFails(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "none")

	_, err := New(p).Read(t.Context())

	if err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("Read error = %v, want one naming %s", err, p)
	}
}

func TestRefusesAFolder(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	_, err := New(dir).Read(t.Context())

	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("Read error = %v, want not a regular file", err)
	}
}
