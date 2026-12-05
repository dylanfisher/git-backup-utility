package core_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/core"
	"github.com/dylanfisher/git-backup-utility/internal/core/coretest"
)

func TestResolveDropsTrailingLineBreaks(t *testing.T) {
	t.Parallel()
	creds := core.NewCredentials(map[string]core.CredentialSource{
		"gh": coretest.NewCredential("tok en\r\n\n"),
	})

	got, err := creds.Resolve(t.Context(), "gh")
	if err != nil {
		t.Fatal(err)
	}
	if got.Reveal() != "tok en" {
		t.Errorf("Resolve = %q, want %q", got.Reveal(), "tok en")
	}
}

func TestResolveReadsEachSourceOnce(t *testing.T) {
	t.Parallel()
	src := coretest.NewCredential("tok")
	creds := core.NewCredentials(map[string]core.CredentialSource{"gh": src})

	for range 3 {
		if _, err := creds.Resolve(t.Context(), "gh"); err != nil {
			t.Fatal(err)
		}
	}

	if n := src.Reads(); n != 1 {
		t.Errorf("source read %d times, want 1", n)
	}
}

func TestResolveFailures(t *testing.T) {
	t.Parallel()
	failing := coretest.NewCredential("")
	failing.Fail(errors.New("boom"))
	creds := core.NewCredentials(map[string]core.CredentialSource{
		"empty":   coretest.NewCredential("\n"),
		"failing": failing,
	})
	tests := []struct{ name, want string }{
		{"missing", `no credential is called "missing"`},
		{"empty", `credential "empty": the value is empty`},
		{"failing", `credential "failing": boom`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := creds.Resolve(t.Context(), tt.name)
			if err == nil || err.Error() != tt.want {
				t.Errorf("Resolve error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestResolveRetriesAfterAFailure(t *testing.T) {
	t.Parallel()
	src := coretest.NewCredential("tok")
	src.Fail(errors.New("locked"))
	creds := core.NewCredentials(map[string]core.CredentialSource{"gh": src})
	if _, err := creds.Resolve(t.Context(), "gh"); err == nil {
		t.Fatal("Resolve of a failing source succeeded")
	}
	src.Fail(nil)

	got, err := creds.Resolve(t.Context(), "gh")

	if err != nil || got.Reveal() != "tok" {
		t.Errorf("Resolve = %q, %v; want the value once the source works", got.Reveal(), err)
	}
}

func TestSecretDoesNotPrint(t *testing.T) {
	t.Parallel()
	s := core.NewSecret("hunter2")
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		if got := fmt.Sprintf(format, s); strings.Contains(got, "hunter2") || strings.Contains(got, fmt.Sprintf("%x", "hunter2")) {
			t.Errorf("Sprintf(%q) = %q, shows the secret", format, got)
		}
	}
}

func TestResolvedCredentialsDoNotPrint(t *testing.T) {
	t.Parallel()
	creds := core.NewCredentials(map[string]core.CredentialSource{"gh": coretest.NewCredential("hunter2")})
	if _, err := creds.Resolve(t.Context(), "gh"); err != nil {
		t.Fatal(err)
	}
	// fmt prints a struct's unexported fields without calling their methods, as with an adapter
	// that keeps a Secret in a field.
	holder := struct{ token core.Secret }{core.NewSecret("hunter2")}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		for _, v := range []any{creds, holder} {
			if got := fmt.Sprintf(format, v); strings.Contains(got, "hunter2") {
				t.Errorf("Sprintf(%q, %T) = %q, shows the secret", format, v, got)
			}
		}
	}
}
