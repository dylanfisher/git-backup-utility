package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"

	secretcommand "github.com/dylanfisher/git-backup-utility/internal/adapter/secret/command"
	"github.com/dylanfisher/git-backup-utility/internal/core"
)

const authSynopsis = `auth set <name> --from-command "<command>" | auth remove <name>`

// set is an action of gbu auth. Its other action, remove, is declared with gbu schedule's.
const set = "set"

// runAuth stores a credential in the OS credential store, or removes it, for credentials of
// kind keychain to read (record 0003).
func runAuth(ctx context.Context, o Options, args []string) int {
	flags := flag.NewFlagSet("auth", flag.ContinueOnError)
	fromCommand := flags.String("from-command", "", "with set: the command, run by /bin/sh, that prints the secret to store, such as op read")
	var action, name string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") && slices.Contains([]string{set, remove}, action) {
		name, args = args[0], args[1:]
	}
	if code, ok := parse(o, flags, authSynopsis, args); !ok {
		return code
	}
	var problem string
	switch {
	case action == "":
		problem = "auth needs set or remove"
	case action != set && action != remove:
		problem = fmt.Sprintf("unknown auth action %q", action)
	case name == "":
		problem = fmt.Sprintf("auth %s needs a credential name", action)
	case action == set && *fromCommand == "":
		problem = "auth set needs --from-command"
	case action == remove && *fromCommand != "":
		problem = "--from-command is for auth set"
	default:
		if err := core.CheckStoredName(name); err != nil {
			problem = err.Error()
		}
	}
	if problem != "" {
		var b strings.Builder
		fmt.Fprintf(&b, "gbu: %s\nusage: gbu %s\n", problem, authSynopsis)
		flags.SetOutput(&b)
		flags.PrintDefaults()
		return write(o.Stderr, o.Stderr, b.String(), ExitUsage)
	}

	store, err := o.Store(o.Env)
	if err != nil {
		return fail(o.Stderr, err)
	}
	if action == remove {
		err := store.Remove(ctx, name)
		if errors.Is(err, core.ErrNotStored) {
			return fail(o.Stderr, fmt.Errorf("credential %q isn't stored in %s", name, store.Where()))
		}
		if err != nil {
			return fail(o.Stderr, fmt.Errorf("remove credential %q from %s: %w", name, store.Where(), err))
		}
		return write(o.Stderr, o.Stdout, fmt.Sprintf("Removed credential %q from %s.\n", name, store.Where()), ExitOK)
	}
	// Read as a credential of kind command is, with its timeout, and its trimming and empty
	// check; an error quotes the command's stderr, never its stdout.
	secret, err := core.NewCredentials(map[string]core.CredentialSource{name: secretcommand.New(*fromCommand)}).Resolve(ctx, name)
	if err != nil {
		return fail(o.Stderr, err)
	}
	if err := store.Set(ctx, name, secret); err != nil {
		return fail(o.Stderr, fmt.Errorf("store credential %q in %s: %w", name, store.Where(), err))
	}
	return write(o.Stderr, o.Stdout, fmt.Sprintf("Stored credential %q in %s.\n", name, store.Where()), ExitOK)
}
