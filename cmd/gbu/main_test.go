package main

import (
	"bytes"
	"testing"
)

func TestRunVersionPrintsVersion(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer

	code := run([]string{"version"}, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr: %s", code, stderr.String())
	}
	if got, want := stdout.String(), version+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunWithoutCommandPrintsUsage(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer

	code := run(nil, &stdout, &stderr)

	if code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !bytes.HasPrefix(stderr.Bytes(), []byte("usage: gbu")) {
		t.Errorf("stderr = %q, want usage", stderr.String())
	}
}
