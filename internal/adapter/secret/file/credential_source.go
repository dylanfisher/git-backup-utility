// Package file is the credential source of kind "file": a credential read from a file that
// only its owner can read. It is also the credential store that keeps such files, for a Linux
// machine without a Secret Service (record 0003).
package file

import (
	"context"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialSource = (*CredentialSource)(nil)

// CredentialSource reads a credential from a file.
type CredentialSource struct {
	path string
	// strict also refuses a file group or others can write, or that user uid doesn't own. The
	// store's files are held to it: gbu wrote them, so neither is ever right.
	strict bool
	uid    int
}

// New returns a source that reads the file at path, an absolute path.
func New(path string) *CredentialSource { return &CredentialSource{path: path} }

// Read returns the file's contents. A file that group or others can read is refused before
// it is read: a secret others can already see should be replaced, not used. The mode is
// checked on the opened file, so a file swapped in between the check and the read can't slip
// past it. A symlink is followed, and its target's mode is the one checked.
func (s *CredentialSource) Read(context.Context) (core.Secret, error) {
	// O_NONBLOCK, because opening a FIFO waits for a writer that may never come; the check
	// below then refuses it.
	f, err := os.OpenFile(s.path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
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
	if s.strict {
		if err := checkOwned(s.path, info, s.uid, "600"); err != nil {
			return core.Secret{}, err
		}
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return core.Secret{}, fmt.Errorf("read %s: %w", s.path, err)
	}
	return core.NewSecret(string(b)), nil
}
