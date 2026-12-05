// Package file is the credential source of kind "file": a credential read from a file that
// only its owner can read (record 0003).
package file

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialSource = (*CredentialSource)(nil)

// CredentialSource reads a credential from a file.
type CredentialSource struct{ path string }

// New returns a source that reads the file at path, an absolute path.
func New(path string) *CredentialSource { return &CredentialSource{path: path} }

// Read returns the file's contents. A file that group or others can read is refused before
// it is read: a secret others can already see should be replaced, not used. The mode is
// checked on the opened file, so a file swapped in between the check and the read can't slip
// past it.
func (s *CredentialSource) Read(context.Context) (core.Secret, error) {
	f, err := os.Open(s.path)
	if err != nil {
		return core.Secret{}, err
	}
	secret, err := s.read(f)
	if cerr := f.Close(); err == nil && cerr != nil {
		return core.Secret{}, cerr
	}
	return secret, err
}

// read checks the opened file f and returns its contents.
func (s *CredentialSource) read(f *os.File) (core.Secret, error) {
	info, err := f.Stat()
	if err != nil {
		return core.Secret{}, err
	}
	if !info.Mode().IsRegular() {
		return core.Secret{}, fmt.Errorf("%s is not a regular file", s.path)
	}
	if perm := info.Mode().Perm(); perm&0o044 != 0 {
		return core.Secret{}, fmt.Errorf("%s is readable by group or others (mode %04o); run chmod 600 %s",
			s.path, perm, s.path)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return core.Secret{}, fmt.Errorf("read %s: %w", s.path, err)
	}
	return core.NewSecret(string(b)), nil
}
