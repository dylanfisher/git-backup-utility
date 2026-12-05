package command

import (
	"strings"
	"testing"
)

func TestReadsStdout(t *testing.T) {
	t.Parallel()
	got, err := New(`printf 'tok\n'; echo note >&2`).Read(t.Context())

	if err != nil || got.Reveal() != "tok\n" {
		t.Errorf("Read = %q, %v; want stdout", got.Reveal(), err)
	}
}

func TestCommandThatExitsNonZeroFails(t *testing.T) {
	t.Parallel()
	_, err := New(`echo $((6*7)); echo 'vault is locked' >&2; exit 3`).Read(t.Context())

	if err == nil {
		t.Fatal("Read succeeded")
	}
	for _, want := range []string{"exit status 3", "vault is locked"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to hold %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "42") {
		t.Errorf("error = %q, shows stdout", err)
	}
}

func TestCommandWithNoOutputFails(t *testing.T) {
	t.Parallel()
	_, err := New(`echo; echo ' ' >&2`).Read(t.Context())

	if err == nil || !strings.Contains(err.Error(), "printed nothing") {
		t.Errorf("Read error = %v, want printed nothing", err)
	}
}

func TestErrorQuotesStderrsFirstLine(t *testing.T) {
	t.Parallel()
	_, err := New(`echo first >&2; echo $((6*7)) >&2; exit 1`).Read(t.Context())

	if err == nil || !strings.HasSuffix(err.Error(), ": first") {
		t.Errorf("Read error = %v, want it to end with stderr's first line", err)
	}
}

func TestLongStderrIsCut(t *testing.T) {
	t.Parallel()
	_, err := New(`printf %0300d 0 >&2; exit 1`).Read(t.Context())

	want := ": " + strings.Repeat("0", maxStderr) + "…"
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("Read error = %v, want stderr cut to %d bytes", err, maxStderr)
	}
}
