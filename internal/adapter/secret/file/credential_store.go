package file

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialStore = (*CredentialStore)(nil)

// CredentialStore keeps each secret in its own file, which only its owner can read, in one
// folder. It is the credential store on a Linux machine without a Secret Service, such as a
// server (record 0003).
type CredentialStore struct{ dir string }

// NewStore returns a store that keeps its files in dir, an absolute path. The folder is made
// on the first Set.
func NewStore(dir string) *CredentialStore { return &CredentialStore{dir: dir} }

// Where names the folder.
func (s *CredentialStore) Where() string { return s.dir }

// Set writes the secret to a new file with mode 0600 and renames it over the old one, so a
// reader sees the old secret or the new one, never part of either.
func (s *CredentialStore) Set(_ context.Context, name string, secret core.Secret) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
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
// file.
func (s *CredentialStore) Read(ctx context.Context, name string) (core.Secret, error) {
	path, err := s.path(name)
	if err != nil {
		return core.Secret{}, err
	}
	v, err := New(path).Read(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		return core.Secret{}, core.ErrNotStored
	}
	return v, err
}

// Remove deletes name's file.
func (s *CredentialStore) Remove(_ context.Context, name string) error {
	path, err := s.path(name)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return core.ErrNotStored
	}
	return err
}

// path returns the file for name, refusing a name that would leave the folder.
func (s *CredentialStore) path(name string) (string, error) {
	if err := core.CheckStoredName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, name), nil
}
