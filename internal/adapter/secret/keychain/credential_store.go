// Package keychain is the credential store on macOS: the login keychain, reached through
// /usr/bin/security (record 0003).
package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

var _ core.CredentialStore = (*CredentialStore)(nil)

const (
	// security is the program that reads and writes the keychain. Running it, not linking
	// Keychain, means the item's access list trusts security, so a rebuilt or upgraded gbu
	// reads the item without a new prompt (record 0003).
	security = "/usr/bin/security"
	// notFound is security's exit code for an item that doesn't exist, errSecItemNotFound
	// (-25300) cut to 8 bits.
	notFound = 44
	// maxSecret caps a secret's length. security's interactive mode reads lines of at most
	// 4095 bytes and runs the rest of a longer line as a command of its own, whose error
	// would quote part of the secret. Hex doubles the length; the rest of the line is short.
	maxSecret = 1024
	// maxLine is the longest line Set sends, newline included, below security's 4095 with
	// room to spare. The name and secret caps keep a line far shorter; this check holds if
	// either cap changes.
	maxLine = 4000
	// defaultTimeout bounds each call to security, as the command source's timeout bounds a
	// command (record 0003): a keychain asking for approval no one gives at 3 a.m. fails the
	// run instead of holding it.
	defaultTimeout = time.Minute
)

// CredentialStore keeps secrets in the default keychain as generic passwords, with service
// core.StoreService and the credential's name as the account.
type CredentialStore struct {
	run     command.Runner
	timeout time.Duration
}

// New returns a store that runs security through run.
func New(run command.Runner) *CredentialStore {
	return &CredentialStore{run: run, timeout: defaultTimeout}
}

// Where names the keychain.
func (*CredentialStore) Where() string { return "the macOS keychain" }

// Set adds or replaces the item. security add-generic-password takes the password only as an
// argument, which ps shows, or from a prompt on the terminal, so the command goes to
// "security -i" on stdin instead: interactive mode reads commands from stdin, and the line
// never reaches the process list. The secret is hex, with -X, so no byte of it needs quoting
// on that line. No -T or -A: the item trusts security, which created it, and nothing else,
// so a scheduled gbu reads it with no prompt and other apps still need approval.
func (s *CredentialStore) Set(ctx context.Context, name string, secret core.Secret) error {
	// The name goes on the line too, where a space or line break would add words or commands.
	if err := core.CheckStoredName(name); err != nil {
		return err
	}
	v := secret.Reveal()
	if len(v) > maxSecret {
		return fmt.Errorf("the secret is %d bytes; the keychain store takes at most %d", len(v), maxSecret)
	}
	// security -w prints a password holding such bytes as hex, so it wouldn't read back as
	// stored.
	if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return errors.New("the secret holds a control character or isn't valid UTF-8; security would print it back as hex, so the keychain store refuses it")
	}
	hexed := hex.EncodeToString([]byte(v))
	line := fmt.Sprintf("add-generic-password -U -s %s -a %s -X %s\n", core.StoreService, name, hexed)
	if err := checkLine(line); err != nil {
		return err
	}
	if _, err := s.security(ctx, []byte(line), "-i"); err != nil {
		return scrub(err, v, hexed)
	}
	return nil
}

// checkLine refuses a line too long for security to read whole: it would run the rest as a
// command of its own and quote it in its error.
func checkLine(line string) error {
	if len(line) >= maxLine {
		return fmt.Errorf("the command for security is %d bytes; it must be under %d", len(line), maxLine)
	}
	return nil
}

// Read returns the item's password, which security -w prints with a line break after it.
func (s *CredentialStore) Read(ctx context.Context, name string) (core.Secret, error) {
	if err := core.CheckStoredName(name); err != nil {
		return core.Secret{}, err
	}
	out, err := s.security(ctx, nil, "find-generic-password", "-s", core.StoreService, "-a", name, "-w")
	if err != nil {
		return core.Secret{}, notStored(err)
	}
	return core.NewSecret(string(out)), nil
}

// Remove deletes the item.
func (s *CredentialStore) Remove(ctx context.Context, name string) error {
	if err := core.CheckStoredName(name); err != nil {
		return err
	}
	_, err := s.security(ctx, nil, "delete-generic-password", "-s", core.StoreService, "-a", name)
	return notStored(err)
}

// security runs security with stdin and args, and fails after the store's timeout.
func (s *CredentialStore) security(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	tctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	out, err := s.run.Run(tctx, stdin, security, args...)
	if err != nil && ctx.Err() == nil && tctx.Err() != nil {
		return out, fmt.Errorf("%s %s timed out after %v; the keychain may be locked or waiting for approval",
			security, args[0], s.timeout)
	}
	return out, err
}

// notStored turns security's exit code for a missing item into core.ErrNotStored.
func notStored(err error) error {
	var exit *command.ExitError
	if errors.As(err, &exit) && exit.Code == notFound {
		return core.ErrNotStored
	}
	return err
}

// scrub returns err, or, when its message holds the secret in either form, an error with the
// exit code alone. security's errors don't quote the line it ran, but nothing guarantees it.
func scrub(err error, secret, hexed string) error {
	msg := err.Error()
	if !strings.Contains(msg, secret) && !strings.Contains(msg, hexed) {
		return err
	}
	var exit *command.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("%s exited with code %d; its message is left out because it quotes the secret", exit.Cmd, exit.Code)
	}
	return errors.New("security failed; its message is left out because it quotes the secret")
}
