package command

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func TestQuoteCutsOnARuneBoundary(t *testing.T) {
	t.Parallel()
	// é is two bytes, and the cap falls between them.
	got := quote(strings.Repeat("x", maxStderr-1) + "é and more")

	if want := ": " + strings.Repeat("x", maxStderr-1) + "…"; got != want || !utf8.ValidString(got) {
		t.Errorf("quote = %q, want %q", got, want)
	}
}

func TestNewHasTheDefaultTimeout(t *testing.T) {
	t.Parallel()
	if got := New("true").timeout; got != time.Minute {
		t.Errorf("timeout = %v, want 1m", got)
	}
}

func TestHungCommandTimesOutAndLeavesNoChild(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	// The shell starts a child that would print the secret late, then waits for it.
	src := New(`(sleep 30; echo tok) & echo $! > ` + pidFile + `; wait`)
	src.timeout = 50 * time.Millisecond

	start := time.Now()
	_, err := src.Read(t.Context())

	if err == nil || !strings.Contains(err.Error(), "timed out after 50ms") {
		t.Errorf("Read error = %v, want timed out after 50ms", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Read took %v after a 50ms timeout", took)
	}
	b, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
	if perr != nil {
		t.Fatal(perr)
	}
	// The kill is sent before Read returns; the poll only waits for the OS to reap the child.
	deadline := time.Now().Add(2 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d still runs after the timeout (cleanup kill: %v)", pid, syscall.Kill(pid, syscall.SIGKILL))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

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
