package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

// StoreService is the service every secret gbu stores is filed under in the OS credential
// store; the credential's name is the account (record 0003).
const StoreService = "gbu"

// ErrNotStored is the error a CredentialStore returns for a name it holds no secret for.
var ErrNotStored = errors.New("not stored")

// CredentialStore keeps secrets by credential name in the OS credential store: the macOS
// keychain, the Secret Service, or a file only the owner can read (record 0003). gbu auth set
// writes to it, and credentials of kind keychain read from it.
type CredentialStore interface {
	// Set stores secret under name, replacing any secret already there. The secret never
	// appears in a program's arguments, and errors never quote it.
	Set(ctx context.Context, name string, secret Secret) error
	// Read returns the secret stored under name, or ErrNotStored.
	Read(ctx context.Context, name string) (Secret, error)
	// Remove deletes the secret stored under name, or returns ErrNotStored.
	Remove(ctx context.Context, name string) error
	// Where names the store for messages, such as "the macOS keychain".
	Where() string
}

// storedName is what CheckStoredName allows. It keeps a name safe as a file name and as a word
// on a line that security reads in interactive mode, and stops a name passing as a flag.
var storedName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// CheckStoredName returns an error for a name a credential store can't hold.
func CheckStoredName(name string) error {
	if !storedName.MatchString(name) {
		return fmt.Errorf("%q can't name a stored credential: use letters, digits, '.', '_' and '-', starting with a letter or digit", name)
	}
	return nil
}

// CredentialSourceFunc is a function that reads a credential, as a CredentialSource.
type CredentialSourceFunc func(ctx context.Context) (Secret, error)

// Read calls f.
func (f CredentialSourceFunc) Read(ctx context.Context) (Secret, error) { return f(ctx) }

// StoredCredential returns the source for a credential of kind keychain: the secret store
// holds under name. A secret that isn't there is an error that says how to store it.
func StoredCredential(store CredentialStore, name string) CredentialSource {
	return CredentialSourceFunc(func(ctx context.Context) (Secret, error) {
		if err := CheckStoredName(name); err != nil {
			return Secret{}, err
		}
		s, err := store.Read(ctx, name)
		if errors.Is(err, ErrNotStored) {
			return Secret{}, fmt.Errorf("%w in %s; store it with: gbu auth set %s --from-command \"<command>\"",
				err, store.Where(), name)
		}
		return s, err
	})
}

var _ CredentialStore = (*LayeredStore)(nil)

// LayeredStore is several stores used as one: Set writes to one of them, and Read and Remove
// use the first that holds the name. Linux uses it for a file and the Secret Service, so a
// secret stored in either is found (record 0003).
type LayeredStore struct {
	write  CredentialStore
	stores []CredentialStore
}

// NewLayeredStore returns a store that writes to write and reads stores in order. write must
// be one of stores.
func NewLayeredStore(write CredentialStore, stores ...CredentialStore) *LayeredStore {
	return &LayeredStore{write: write, stores: stores}
}

// Set stores secret in the write store, then removes the name from the stores read before it,
// since a copy left there would hide the new secret. Stores read after it are left alone: a
// copy there is never read, and such a store may not be reachable at all, as the Secret
// Service isn't without a session bus.
func (l *LayeredStore) Set(ctx context.Context, name string, secret Secret) error {
	if err := l.write.Set(ctx, name, secret); err != nil {
		return err
	}
	for _, s := range l.stores {
		if s == l.write {
			break
		}
		if err := s.Remove(ctx, name); err != nil && !errors.Is(err, ErrNotStored) {
			return fmt.Errorf("stored in %s, but removing the old copy from %s failed: %w", l.write.Where(), s.Where(), err)
		}
	}
	return nil
}

// Read returns the secret from the first store that holds name.
func (l *LayeredStore) Read(ctx context.Context, name string) (Secret, error) {
	for _, s := range l.stores {
		v, err := s.Read(ctx, name)
		if !errors.Is(err, ErrNotStored) {
			return v, err
		}
	}
	return Secret{}, ErrNotStored
}

// Remove deletes name from the first store that holds it.
func (l *LayeredStore) Remove(ctx context.Context, name string) error {
	for _, s := range l.stores {
		if err := s.Remove(ctx, name); !errors.Is(err, ErrNotStored) {
			return err
		}
	}
	return ErrNotStored
}

// Where names the store Set writes to.
func (l *LayeredStore) Where() string { return l.write.Where() }
