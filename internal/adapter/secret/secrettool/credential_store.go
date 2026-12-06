// Package secrettool is the credential store on a Linux desktop: the Secret Service (GNOME
// Keyring, KeePassXC and others), reached through secret-tool (record 0003).
package secrettool

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

var _ core.CredentialStore = (*CredentialStore)(nil)

const (
	// defaultTimeout bounds each call to secret-tool, as the keychain store's does: a locked
	// keyring waiting for a password no one types fails the run instead of holding it.
	defaultTimeout = time.Minute
	// serviceAttr and accountAttr are the attributes that find an item, the same pair the
	// keychain store uses.
	serviceAttr = "service"
	accountAttr = "account"
)

// CredentialStore keeps secrets in the Secret Service, as items with attributes service
// core.StoreService and account the credential's name.
type CredentialStore struct {
	run     command.Runner
	path    string
	timeout time.Duration
}

// New returns a store that runs the secret-tool at path through run.
func New(run command.Runner, path string) *CredentialStore {
	return &CredentialStore{run: run, path: path, timeout: defaultTimeout}
}

// Where names the Secret Service.
func (*CredentialStore) Where() string { return "the Secret Service (secret-tool)" }

// Set stores the secret, replacing an item with the same attributes. secret-tool store reads
// the secret from stdin when stdin isn't a terminal, so it never appears in the arguments.
func (s *CredentialStore) Set(ctx context.Context, name string, secret core.Secret) error {
	if err := core.CheckStoredName(name); err != nil {
		return err
	}
	v := secret.Reveal()
	_, err := s.tool(ctx, []byte(v), "store", "--label", core.StoreService+" "+name,
		serviceAttr, core.StoreService, accountAttr, name)
	if err != nil && strings.Contains(err.Error(), v) {
		return fmt.Errorf("secret-tool store failed; its message is left out because it quotes the secret")
	}
	return err
}

// Read returns the item's secret. secret-tool lookup exits 1 with no output when no item
// matches.
func (s *CredentialStore) Read(ctx context.Context, name string) (core.Secret, error) {
	if err := core.CheckStoredName(name); err != nil {
		return core.Secret{}, err
	}
	out, err := s.tool(ctx, nil, "lookup", serviceAttr, core.StoreService, accountAttr, name)
	if err != nil {
		var exit *command.ExitError
		if errors.As(err, &exit) && exit.Code == 1 && exit.Stderr == "" {
			return core.Secret{}, core.ErrNotStored
		}
		return core.Secret{}, err
	}
	return core.NewSecret(string(out)), nil
}

// Remove deletes the item. secret-tool clear succeeds whether or not an item matched, so a
// lookup first tells a missing item apart.
func (s *CredentialStore) Remove(ctx context.Context, name string) error {
	// Read checks the name.
	if _, err := s.Read(ctx, name); err != nil {
		return err
	}
	_, err := s.tool(ctx, nil, "clear", serviceAttr, core.StoreService, accountAttr, name)
	return err
}

// tool runs secret-tool with stdin and args, and fails after the store's timeout.
func (s *CredentialStore) tool(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	out, err := s.run.Run(tctx, stdin, s.path, args...)
	if err != nil && ctx.Err() == nil && tctx.Err() != nil {
		return out, fmt.Errorf("secret-tool %s timed out after %v; the keyring may be locked or waiting for approval",
			args[0], s.timeout)
	}
	return out, err
}
