package command_test

import (
	"errors"
	"testing"

	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// sh is on every macOS and Linux machine, and running it touches nothing.
const sh = "/bin/sh"

func TestExecReturnsStdoutAndReadsStdin(t *testing.T) {
	t.Parallel()
	out, err := command.Exec{}.Run(t.Context(), []byte("hello"), sh, "-c", "cat")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "hello" {
		t.Errorf("stdout = %q, want %q", out, "hello")
	}
}

func TestExecReturnsExitErrorWithCodeAndStderr(t *testing.T) {
	t.Parallel()
	_, err := command.Exec{}.Run(t.Context(), nil, sh, "-c", "echo ' no such thing ' >&2; exit 3")

	var exit *command.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("err = %v, want *ExitError", err)
	}
	if exit.Code != 3 || exit.Stderr != "no such thing" {
		t.Errorf("ExitError = %+v, want code 3 and the trimmed stderr", exit)
	}
}

func TestExecFailsForAMissingProgram(t *testing.T) {
	t.Parallel()
	_, err := command.Exec{}.Run(t.Context(), nil, "/nonexistent/program")

	var exit *command.ExitError
	if err == nil || errors.As(err, &exit) {
		t.Errorf("err = %v, want an error that isn't *ExitError", err)
	}
}
