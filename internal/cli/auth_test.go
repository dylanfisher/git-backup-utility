package cli

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/config"
	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

// gbuAuth runs gbu auth with args against store.
func gbuAuth(t *testing.T, store core.CredentialStore, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Main(t.Context(), Options{
		Args:   append([]string{"auth"}, args...),
		Env:    config.Env{Getenv: func(string) string { return "" }},
		Stdout: &out, Stderr: &errOut,
		Store: func(config.Env) (core.CredentialStore, error) { return store, nil },
	})
	return code, out.String(), errOut.String()
}

func TestAuthSetStoresWhatTheCommandPrints(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()

	code, stdout, stderr := gbuAuth(t, st, "set", "gh", "--from-command", "printf 'tok\\n'")

	if code != ExitOK {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	got, err := st.Read(t.Context(), "gh")
	if err != nil || got.Reveal() != "tok" {
		t.Errorf("stored %q, %v; want tok without its line break", got.Reveal(), err)
	}
	if want := `Stored credential "gh" in ` + st.Where() + ".\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if strings.Contains(stdout+stderr, "tok") {
		t.Errorf("output shows the secret:\n%s%s", stdout, stderr)
	}
}

func TestAuthSetFailingCommandStoresNothing(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()

	code, stdout, stderr := gbuAuth(t, st, "set", "gh", "--from-command", "echo $((6*7)); echo 'vault locked' >&2; exit 1")

	if code != ExitFailed {
		t.Errorf("exit = %d, want %d", code, ExitFailed)
	}
	if !strings.Contains(stderr, `credential "gh"`) || !strings.Contains(stderr, "vault locked") {
		t.Errorf("stderr = %q, want the credential and the command's stderr", stderr)
	}
	if strings.Contains(stdout+stderr, "42") {
		t.Errorf("output shows the command's stdout:\n%s%s", stdout, stderr)
	}
	if calls := st.Calls(); len(calls) != 0 {
		t.Errorf("store calls = %q, want none", calls)
	}
}

func TestAuthSetEmptyOutputStoresNothing(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()

	code, _, stderr := gbuAuth(t, st, "set", "gh", "--from-command", "printf '\\n'")

	if code != ExitFailed || !strings.Contains(stderr, "printed nothing") {
		t.Errorf("exit = %d, stderr = %q; want 1 and printed nothing", code, stderr)
	}
	if calls := st.Calls(); len(calls) != 0 {
		t.Errorf("store calls = %q, want none", calls)
	}
}

func TestAuthSetStoreErrorNamesTheStore(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()
	st.Fail(errors.New("keychain is locked"))

	code, _, stderr := gbuAuth(t, st, "set", "gh", "--from-command", "echo tok")

	if code != ExitFailed {
		t.Errorf("exit = %d, want %d", code, ExitFailed)
	}
	if want := `gbu: store credential "gh" in ` + st.Where() + ": keychain is locked\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestAuthRemove(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()
	if err := st.Set(t.Context(), "gh", core.NewSecret("tok")); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := gbuAuth(t, st, "remove", "gh")

	if code != ExitOK {
		t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	if want := `Removed credential "gh" from ` + st.Where() + ".\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if _, err := st.Read(t.Context(), "gh"); !errors.Is(err, core.ErrNotStored) {
		t.Errorf("gh still stored: %v", err)
	}
}

func TestAuthRemoveOfAMissingCredentialFails(t *testing.T) {
	t.Parallel()
	st := coretest.NewCredentialStore()

	code, _, stderr := gbuAuth(t, st, "remove", "gh")

	if code != ExitFailed {
		t.Errorf("exit = %d, want %d", code, ExitFailed)
	}
	if want := `gbu: credential "gh" isn't stored in ` + st.Where() + "\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestAuthUsageErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "auth needs set or remove"},
		{[]string{"list"}, `unknown auth action "list"`},
		{[]string{"set"}, "auth set needs a credential name"},
		{[]string{"set", "gh"}, "auth set needs --from-command"},
		{[]string{"set", "--from-command", "echo tok"}, "auth set needs a credential name"},
		{[]string{"set", "a b", "--from-command", "echo tok"}, `"a b" can't name a stored credential`},
		{[]string{"remove"}, "auth remove needs a credential name"},
		{[]string{"remove", "gh", "--from-command", "echo tok"}, "--from-command is for auth set"},
		{[]string{"remove", "gh", "extra"}, `unexpected argument "extra"`},
	} {
		st := coretest.NewCredentialStore()

		code, stdout, stderr := gbuAuth(t, st, tc.args...)

		if code != ExitUsage {
			t.Errorf("%q: exit = %d, want %d", tc.args, code, ExitUsage)
		}
		if !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "usage: gbu auth") {
			t.Errorf("%q: stderr = %q, want %q and the usage", tc.args, stderr, tc.want)
		}
		if stdout != "" || len(st.Calls()) != 0 {
			t.Errorf("%q: stdout = %q, store calls = %q; want neither", tc.args, stdout, st.Calls())
		}
	}
}

func TestAuthIsInTheUsage(t *testing.T) {
	t.Parallel()
	if !slices.ContainsFunc(strings.Split(usage(), "\n"), func(l string) bool { return strings.HasPrefix(l, "  auth ") }) {
		t.Errorf("usage lacks auth:\n%s", usage())
	}
}
