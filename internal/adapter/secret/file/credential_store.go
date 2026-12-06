package file

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialStore = (*CredentialStore)(nil)

// CredentialStore keeps each secret in its own file, which only its owner can read, in one
// folder. It is the credential store on a Linux machine without a Secret Service, such as a
// server (record 0003).
type CredentialStore struct {
	dir string
	uid int // the user the folder and files must belong to
}

// NewStore returns a store that keeps its files in dir, an absolute path. The folder is made
// on the first Set.
func NewStore(dir string) *CredentialStore { return &CredentialStore{dir: dir, uid: os.Getuid()} }

// Where names the folder.
func (s *CredentialStore) Where() string { return s.dir }

// Set writes the secret to a new file with mode 0600 and renames it over the old one, so a
// reader sees the old secret or the new one, never part of either.
func (s *CredentialStore) Set(_ context.Context, name string, secret core.Secret) error {
	path, exists, err := s.path(name)
	if err != nil {
		return err
	}
	if !exists {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return err
		}
		if _, err := s.checkDir(); err != nil {
			return err
		}
	}
	// CreateTemp makes the file with mode 0600, whatever the umask.
	f, err := os.CreateTemp(s.dir, "."+name+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.WriteString(secret.Reveal())
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		if rerr := os.Remove(tmp); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return fmt.Errorf("%w; removing %s also failed: %w", err, tmp, rerr)
		}
		return err
	}
	return nil
}

// Read returns the secret in name's file, checked as the file credential source checks a
// file, and refused too when group or others can write it or someone else owns it.
func (s *CredentialStore) Read(ctx context.Context, name string) (core.Secret, error) {
	path, exists, err := s.path(name)
	if err != nil {
		return core.Secret{}, err
	}
	if !exists {
		return core.Secret{}, core.ErrNotStored
	}
	v, err := (&CredentialSource{path: path, strict: true, uid: s.uid}).Read(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return core.Secret{}, core.ErrNotStored
	}
	return v, err
}

// Remove deletes name's file.
func (s *CredentialStore) Remove(_ context.Context, name string) error {
	path, exists, err := s.path(name)
	if err != nil {
		return err
	}
	if !exists {
		return core.ErrNotStored
	}
	err = os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return core.ErrNotStored
	}
	return err
}

// path returns the file for name, refusing a name that would leave the folder, and whether
// the folder exists, refusing one that isn't safe.
func (s *CredentialStore) path(name string) (string, bool, error) {
	if err := core.CheckStoredName(name); err != nil {
		return "", false, err
	}
	exists, err := s.checkDir()
	if err != nil {
		return "", false, err
	}
	return filepath.Join(s.dir, name), exists, nil
}

// checkDir reports whether the folder exists, and refuses one that isn't a real folder, that
// someone else owns, or that group or others can write: any of those would let another user
// swap a secret file.
func (s *CredentialStore) checkDir() (bool, error) {
	info, err := os.Lstat(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return false, fmt.Errorf("%s is a symlink; gbu keeps secrets only in a real folder", s.dir)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s is not a folder", s.dir)
	}
	return true, checkOwned(s.dir, info, s.uid, "700")
}

// checkOwned refuses path, whose info is given, when user uid doesn't own it or when group or
// others can write it, saying the chmod mode that fixes it.
func checkOwned(path string, info fs.FileInfo, uid int, fix string) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%s: can't tell who owns it", path)
	}
	if int(st.Uid) != uid {
		return fmt.Errorf("%s is owned by uid %d, not by this user (uid %d)", path, st.Uid, uid)
	}
	if perm := info.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%s is writable by group or others (mode %04o); run chmod %s %s", path, perm, fix, path)
	}
	return nil
}
