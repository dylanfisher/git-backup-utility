package coretest

import (
	"context"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialSource = (*Credential)(nil)

// Credential is a fake core.CredentialSource that returns the value it was made with, or the
// error set by Fail, and counts its reads.
type Credential struct {
	value string

	mu    sync.Mutex
	err   error
	reads int
}

// NewCredential returns a fake credential source that reads value.
func NewCredential(value string) *Credential { return &Credential{value: value} }

// Fail makes every later Read return err, or the value again when err is nil.
func (c *Credential) Fail(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.err = err
}

// Read returns the value, or the error set by Fail.
func (c *Credential) Read(context.Context) (core.Secret, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reads++
	if c.err != nil {
		return core.Secret{}, c.err
	}
	return core.NewSecret(c.value), nil
}

// Reads returns how many times Read was called.
func (c *Credential) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}
