package lock_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/lock"
)

func TestAcquireCreatesFileAndDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "gbu", "run.lock")
	l, err := lock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire() error: %v", err)
	}
	defer release(t, l)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("lock file: %v", err)
	}
}

func TestAcquireWhileHeldFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.lock")
	first, err := lock.Acquire(path)
	if err != nil {
		t.Fatalf("first Acquire() error: %v", err)
	}
	// flock locks belong to an open file description, so a second open in the same process
	// conflicts with the first just as another process would.
	if second, err := lock.Acquire(path); !errors.Is(err, lock.ErrLocked) {
		if err == nil {
			release(t, second)
		}
		t.Fatalf("second Acquire() error = %v, want ErrLocked", err)
	}
	release(t, first)

	again, err := lock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire() after Release error: %v", err)
	}
	release(t, again)
}

func TestReleaseTwiceIsANoOp(t *testing.T) {
	l, err := lock.Acquire(filepath.Join(t.TempDir(), "run.lock"))
	if err != nil {
		t.Fatal(err)
	}
	release(t, l)
	release(t, l)
}

// A copy of the descriptor, such as a child forked by another goroutine holds until it execs,
// doesn't keep the lock after Release.
func TestReleaseDropsLockHeldByCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.lock")
	l, err := lock.Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := syscall.Dup(lock.Fd(l))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Close(dup); err != nil {
			t.Error(err)
		}
	}()
	release(t, l)

	again, err := lock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire() after Release error: %v", err)
	}
	release(t, again)
}

// A file left by a process that died is not a lock: the OS dropped the flock with the process.
func TestAcquireIgnoresLeftoverFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run.lock")
	if err := os.WriteFile(path, []byte("left by a crashed run\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := lock.Acquire(path)
	if err != nil {
		t.Fatalf("Acquire() error: %v", err)
	}
	release(t, l)
}

func TestAcquireFailsWhenDirectoryCannotBeMade(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Acquire(filepath.Join(parent, "run.lock")); err == nil || errors.Is(err, lock.ErrLocked) {
		t.Errorf("Acquire() under a file error = %v, want a non-ErrLocked error", err)
	}
}

func release(t *testing.T, l *lock.Lock) {
	t.Helper()
	if err := l.Release(); err != nil {
		t.Errorf("Release() error: %v", err)
	}
}
