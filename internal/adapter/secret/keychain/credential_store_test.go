package keychain

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command/commandtest"
)

// secret is a value that shows up in a message only if gbu leaks it.
const secret = "ghp_s3cret value"

func TestSetSendsTheSecretOnStdinOnly(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	if err := New(r).Set(t.Context(), "gh", core.NewSecret(secret)); err != nil {
		t.Fatal(err)
	}

	calls := r.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %q, want one", r.Lines())
	}
	if want := []string{"/usr/bin/security", "-i"}; !slices.Equal(calls[0].Args, want) {
		t.Errorf("args = %q, want %q", calls[0].Args, want)
	}
	want := "add-generic-password -U -s gbu -a gh -X " + hex.EncodeToString([]byte(secret)) + "\n"
	if calls[0].Stdin != want {
		t.Errorf("stdin = %q, want %q", calls[0].Stdin, want)
	}
	if strings.Contains(calls[0].Stdin, "s3cret") {
		t.Errorf("stdin holds the secret unencoded, where a space would split it: %q", calls[0].Stdin)
	}
}

func TestSetErrorNeverQuotesTheSecret(t *testing.T) {
	t.Parallel()
	// A security that echoes the line it read, in either form, in its error.
	for _, echo := range []func(c commandtest.Call) string{
		func(c commandtest.Call) string { return "bad line: " + c.Stdin },
		func(commandtest.Call) string { return "bad password " + secret },
	} {
		r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
			return nil, commandtest.Exit(c, 1, echo(c))
		}}

		err := New(r).Set(t.Context(), "gh", core.NewSecret(secret))

		if err == nil {
			t.Fatal("Set succeeded")
		}
		if strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), hex.EncodeToString([]byte("s3cret"))) {
			t.Errorf("error = %q, quotes the secret", err)
		}
		if !strings.Contains(err.Error(), "exited with code 1") {
			t.Errorf("error = %q, want the exit code", err)
		}
	}
}

func TestSetErrorKeepsAMessageWithoutTheSecret(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 51, "User interaction is not allowed.")
	}}

	err := New(r).Set(t.Context(), "gh", core.NewSecret(secret))

	if err == nil || !strings.Contains(err.Error(), "User interaction is not allowed.") {
		t.Errorf("Set error = %v, want security's message", err)
	}
}

func TestSetRefusesALongSecretWithoutRunningSecurity(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	err := New(r).Set(t.Context(), "gh", core.NewSecret(strings.Repeat("x", maxSecret+1)))

	if err == nil || !strings.Contains(err.Error(), "at most 1024") {
		t.Errorf("Set error = %v, want the length refused", err)
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q", r.Lines())
	}
}

func TestSetRefusesANameThatWouldAddToTheLine(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	err := New(r).Set(t.Context(), "gh\ndelete-generic-password -s x", core.NewSecret(secret))

	if err == nil || len(r.Calls()) != 0 {
		t.Errorf("Set = %v with calls %q, want the name refused before security runs", err, r.Lines())
	}
}

func TestSetRefusesASecretThatWouldNotComeBackAsIs(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"tok\x00en", "tok\ten", "line\nbreak", "\xff\xfe"} {
		r := &commandtest.Runner{}

		err := New(r).Set(t.Context(), "gh", core.NewSecret(v))

		if err == nil || !strings.Contains(err.Error(), "as hex") || len(r.Calls()) != 0 {
			t.Errorf("Set(%q) = %v with calls %q; want it refused before security runs", v, err, r.Lines())
		}
		if err != nil && strings.Contains(err.Error(), v) {
			t.Errorf("Set(%q) error quotes the secret: %v", v, err)
		}
	}
}

func TestSetRefusesALineSecurityWouldSplit(t *testing.T) {
	t.Parallel()
	if err := checkLine(strings.Repeat("x", maxLine-1)); err != nil {
		t.Errorf("checkLine of %d bytes = %v, want nil", maxLine-1, err)
	}
	if err := checkLine(strings.Repeat("x", maxLine)); err == nil {
		t.Errorf("checkLine of %d bytes = nil, want an error", maxLine)
	}
}

func TestEveryMethodChecksTheName(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	st := New(r)
	bad := "a b"

	_, rerr := st.Read(t.Context(), bad)
	errs := []error{st.Set(t.Context(), bad, core.NewSecret(secret)), rerr, st.Remove(t.Context(), bad)}

	for i, err := range errs {
		if err == nil {
			t.Errorf("method %d accepted %q", i, bad)
		}
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q", r.Lines())
	}
}

func TestReadReturnsWhatSecurityPrints(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(commandtest.Call) ([]byte, error) { return []byte("tok\n"), nil }}

	got, err := New(r).Read(t.Context(), "gh")

	if err != nil || got.Reveal() != "tok\n" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
	if want := []string{"/usr/bin/security find-generic-password -s gbu -a gh -w"}; !slices.Equal(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
}

func TestMissingItemIsNotStored(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, notFound, "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.")
	}}
	st := New(r)

	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read error = %v, want ErrNotStored", err)
	}
	if err := st.Remove(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Remove error = %v, want ErrNotStored", err)
	}
}

func TestRemoveDeletesTheItem(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	if err := New(r).Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	if want := []string{"/usr/bin/security delete-generic-password -s gbu -a gh"}; !slices.Equal(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
}

func TestOtherFailuresPassThrough(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 36, "keychain is locked")
	}}

	_, err := New(r).Read(t.Context(), "gh")

	if err == nil || errors.Is(err, core.ErrNotStored) || !strings.Contains(err.Error(), "keychain is locked") {
		t.Errorf("Read error = %v, want security's message", err)
	}
}

// hangingRunner is a security that waits for approval until its context ends.
type hangingRunner struct{}

func (hangingRunner) Run(ctx context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

var _ command.Runner = hangingRunner{}

func TestASecurityThatHangsTimesOut(t *testing.T) {
	t.Parallel()
	st := New(hangingRunner{})
	st.timeout = time.Millisecond

	_, err := st.Read(t.Context(), "gh")

	if err == nil || !strings.Contains(err.Error(), "timed out after 1ms") {
		t.Errorf("Read error = %v, want timed out", err)
	}
}

func TestNewHasTheDefaultTimeout(t *testing.T) {
	t.Parallel()
	if got := New(&commandtest.Runner{}).timeout; got != time.Minute {
		t.Errorf("timeout = %v, want 1m", got)
	}
}
