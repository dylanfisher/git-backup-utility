package secrettool

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/lib/command/commandtest"
)

const (
	tool   = "/usr/bin/secret-tool"
	secret = "ghp_s3cret"
)

func TestSetSendsTheSecretOnStdinOnly(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}

	if err := New(r, tool).Set(t.Context(), "gh", core.NewSecret(secret)); err != nil {
		t.Fatal(err)
	}

	calls := r.Calls()
	if len(calls) != 1 {
		t.Fatalf("calls = %q, want one", r.Lines())
	}
	want := []string{tool, "store", "--label", "gbu gh", "service", "gbu", "account", "gh"}
	if !slices.Equal(calls[0].Args, want) {
		t.Errorf("args = %q, want %q", calls[0].Args, want)
	}
	if calls[0].Stdin != secret {
		t.Errorf("stdin = %q, want the secret", calls[0].Stdin)
	}
}

func TestSetErrorNeverQuotesTheSecret(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 1, "bad secret "+c.Stdin)
	}}

	err := New(r, tool).Set(t.Context(), "gh", core.NewSecret(secret))

	if err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("Set error = %v, want one without the secret", err)
	}
}

func TestReadReturnsWhatLookupPrints(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(commandtest.Call) ([]byte, error) { return []byte("tok"), nil }}

	got, err := New(r, tool).Read(t.Context(), "gh")

	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Read = %q, %v; want tok", got.Reveal(), err)
	}
	if want := []string{tool + " lookup service gbu account gh"}; !slices.Equal(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
}

func TestMissingItemIsNotStored(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) { return nil, commandtest.Exit(c, 1, "") }}
	st := New(r, tool)

	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Read error = %v, want ErrNotStored", err)
	}
	if err := st.Remove(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("Remove error = %v, want ErrNotStored", err)
	}
	for _, l := range r.Lines() {
		if strings.Contains(l, " clear ") {
			t.Errorf("ran %q for a missing item", l)
		}
	}
}

func TestAFailureWithAMessageIsNotNotStored(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(c commandtest.Call) ([]byte, error) {
		return nil, commandtest.Exit(c, 1, "secret-tool: Cannot autolaunch D-Bus without X11 $DISPLAY")
	}}

	_, err := New(r, tool).Read(t.Context(), "gh")

	if err == nil || errors.Is(err, core.ErrNotStored) || !strings.Contains(err.Error(), "D-Bus") {
		t.Errorf("Read error = %v, want secret-tool's message", err)
	}
}

func TestRemoveClearsTheItem(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{Respond: func(commandtest.Call) ([]byte, error) { return []byte("tok"), nil }}

	if err := New(r, tool).Remove(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}

	want := []string{tool + " lookup service gbu account gh", tool + " clear service gbu account gh"}
	if !slices.Equal(r.Lines(), want) {
		t.Errorf("calls = %q, want %q", r.Lines(), want)
	}
}

func TestEveryMethodChecksTheName(t *testing.T) {
	t.Parallel()
	r := &commandtest.Runner{}
	st := New(r, tool)
	bad := "-x"

	_, rerr := st.Read(t.Context(), bad)
	for i, err := range []error{st.Set(t.Context(), bad, core.NewSecret(secret)), rerr, st.Remove(t.Context(), bad)} {
		if err == nil {
			t.Errorf("method %d accepted %q", i, bad)
		}
	}
	if len(r.Calls()) != 0 {
		t.Errorf("ran %q", r.Lines())
	}
}

type hangingRunner struct{}

func (hangingRunner) Run(ctx context.Context, _ []byte, _ string, _ ...string) ([]byte, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestASecretToolThatHangsTimesOut(t *testing.T) {
	t.Parallel()
	st := New(hangingRunner{}, tool)
	st.timeout = time.Millisecond

	_, err := st.Read(t.Context(), "gh")

	if err == nil || !strings.Contains(err.Error(), "timed out after 1ms") {
		t.Errorf("Read error = %v, want timed out", err)
	}
	if New(hangingRunner{}, tool).timeout != time.Minute {
		t.Errorf("default timeout isn't 1m")
	}
}
