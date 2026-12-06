package file

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

func TestRefusesAFIFOWithoutWaitingForAWriter(t *testing.T) {
	t.Parallel()
	fifo := filepath.Join(t.TempDir(), "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)

	go func() {
		_, err := New(fifo).Read(t.Context())
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("Read error = %v, want not a regular file", err)
		}
	case <-time.After(5 * time.Second):
		// Open the write end, which lets a blocked open return, so the goroutine ends.
		w, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err == nil {
			err = w.Close()
		}
		t.Fatalf("Read of a FIFO with no writer still blocks (unblocking it: %v)", err)
	}
}

func TestFollowsASymlinkAndChecksTheTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		perm    os.FileMode
		refused bool
	}{{0o644, true}, {0o600, false}} {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(write(t, tc.perm), link); err != nil {
			t.Fatal(err)
		}

		got, err := New(link).Read(t.Context())

		switch {
		case tc.refused && (err == nil || !strings.Contains(err.Error(), "readable by group or others")):
			t.Errorf("link to mode %04o: Read = %q, %v; want it refused", tc.perm, got.Reveal(), err)
		case !tc.refused && (err != nil || got.Reveal() != "s3cret\n"):
			t.Errorf("link to mode %04o: Read = %q, %v; want the contents", tc.perm, got.Reveal(), err)
		}
	}
}
