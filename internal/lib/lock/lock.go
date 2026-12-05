// Package lock holds an exclusive OS file lock (flock) on a file, so two processes can't run
// the same job at once. The OS drops the lock when the process ends, however it ends, so a
// crash can't leave a lock behind; the file itself stays on disk and means nothing.
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrLocked means another open file description, usually another process, holds the lock.
var ErrLocked = errors.New("lock is held by another process")

// Lock is a held lock. Release drops it.
type Lock struct {
	f *os.File
}

// Acquire takes the lock on the file at path without waiting, creating the file and its
// directory if they are missing. It returns an error wrapping ErrLocked when the lock is held.
func Acquire(path string) (*Lock, error) {
	// 0700, as the XDG spec asks for a directory it creates; the state directory is private.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		cerr := f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("lock %s: %w", path, ErrLocked)
		}
		return nil, errors.Join(fmt.Errorf("lock %s: %w", path, err), cerr)
	}
	return &Lock{f: f}, nil
}

// Release drops the lock and closes the file. The file stays on disk: removing it would let a
// process that opened it just before the removal lock a file no one else can find. A second
// call does nothing and returns nil. Release is not safe to call from two goroutines at once.
func (l *Lock) Release() error {
	if l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	// Closing alone isn't enough: a child forked by another goroutine holds a copy of the
	// descriptor until it execs, and the lock lasts while any copy is open. LOCK_UN drops it
	// for every copy at once.
	uerr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	cerr := f.Close()
	if err := errors.Join(uerr, cerr); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	return nil
}
