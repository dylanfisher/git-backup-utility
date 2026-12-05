// Package command is the credential source of kind "command": a credential read from what a
// command prints, such as "gh auth token" or "op read" with a service account (record 0003).
package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/dylanfisher/git-backup-utility/internal/core"
)

var _ core.CredentialSource = (*CredentialSource)(nil)

const (
	// shell runs the command, so the config can hold a line as the user would type it,
	// pipes and quotes included.
	shell = "/bin/sh"
	// waitDelay is how long Read waits for the command's output to close after the command
	// exits or is canceled. A child the command left running in the background can hold the
	// output open; without this, Read would wait for it.
	waitDelay = 5 * time.Second
	// maxStderr caps how much of the command's stderr an error quotes.
	maxStderr = 200
	// defaultTimeout is how long a command may run (record 0003). A command waiting for an
	// approval no one gives, such as a locked vault at 3 a.m., fails instead of holding the
	// run, which hasn't taken the run lock yet, so hung runs would pile up.
	defaultTimeout = time.Minute
)

// CredentialSource reads a credential from a command's stdout.
type CredentialSource struct {
	command string
	timeout time.Duration
}

// New returns a source that runs command with /bin/sh -c.
func New(command string) *CredentialSource {
	return &CredentialSource{command: command, timeout: defaultTimeout}
}

// Read runs the command and returns its stdout. The command gets gbu's environment, no
// stdin, and ctx: a canceled run stops it, and so does the timeout. A command that exits
// non-zero, or prints only spaces and line breaks, is an error. The error quotes the first
// line of stderr, where commands explain a failure, and never stdout, which may hold part of
// the secret.
func (s *CredentialSource) Read(ctx context.Context) (core.Secret, error) {
	tctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, shell, "-c", s.command)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = waitDelay
	// Its own process group holds the shell and everything it starts, so a cancel or timeout
	// kills them all, not just the shell, and no child is left holding the output open.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	err := cmd.Run()
	if tctx.Err() != nil && cmd.Process != nil {
		// The shell may have exited before the cancel, leaving a child in the group that
		// Cancel never reached. ESRCH means none is left; macOS answers EPERM when the only
		// members left are zombies.
		kerr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if kerr != nil && !errors.Is(kerr, syscall.ESRCH) && !errors.Is(kerr, syscall.EPERM) {
			return core.Secret{}, fmt.Errorf("command %q: kill process group %d: %w", s.command, cmd.Process.Pid, kerr)
		}
	}
	if err != nil {
		switch {
		case ctx.Err() != nil:
			err = ctx.Err()
		case tctx.Err() != nil:
			err = fmt.Errorf("timed out after %v", s.timeout)
		}
		return core.Secret{}, fmt.Errorf("command %q failed: %w%s", s.command, err, quote(stderr.String()))
	}
	if strings.TrimSpace(stdout.String()) == "" {
		return core.Secret{}, fmt.Errorf("command %q printed nothing%s", s.command, quote(stderr.String()))
	}
	return core.NewSecret(stdout.String()), nil
}

// quote returns ": " and the first non-blank line of stderr, cut on a character boundary to at
// most maxStderr bytes, or "" when stderr is blank.
func quote(stderr string) string {
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxStderr {
			cut := maxStderr
			for cut > 0 && !utf8.RuneStart(line[cut]) {
				cut--
			}
			line = line[:cut] + "…"
		}
		return ": " + line
	}
	return ""
}
