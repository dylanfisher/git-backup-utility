package coretest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialStore = (*CredentialStore)(nil)

// CredentialStore is a fake core.CredentialStore that keeps secrets in memory and records the
// calls made to it. It is safe for concurrent use.
type CredentialStore struct {
	mu      sync.Mutex
	secrets map[string]string
	err     error
	calls   []string
}

// NewCredentialStore returns an empty fake store.
func NewCredentialStore() *CredentialStore {
	return &CredentialStore{secrets: map[string]string{}}
}

// Fail makes every later call return err, or work again when err is nil.
func (s *CredentialStore) Fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// Set keeps secret under name.
func (s *CredentialStore) Set(_ context.Context, name string, secret core.Secret) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "set "+name)
	if s.err != nil {
		return s.err
	}
	s.secrets[name] = secret.Reveal()
	return nil
}

// Read returns the secret kept under name, or core.ErrNotStored.
func (s *CredentialStore) Read(_ context.Context, name string) (core.Secret, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "read "+name)
	if s.err != nil {
		return core.Secret{}, s.err
	}
	v, ok := s.secrets[name]
	if !ok {
		return core.Secret{}, core.ErrNotStored
	}
	return core.NewSecret(v), nil
}

// Remove drops the secret kept under name, or returns core.ErrNotStored.
func (s *CredentialStore) Remove(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "remove "+name)
	if s.err != nil {
		return s.err
	}
	if _, ok := s.secrets[name]; !ok {
		return core.ErrNotStored
	}
	delete(s.secrets, name)
	return nil
}

// Where names the fake store by its address, so two fakes differ.
func (s *CredentialStore) Where() string { return fmt.Sprintf("fake store %p", s) }

// Calls returns every call so far, such as "set gh", in order.
func (s *CredentialStore) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}
