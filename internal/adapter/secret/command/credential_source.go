// Package command is the credential source of kind "command": a credential read from what a
// command prints, such as "gh auth token" or "op read" with a service account (record 0003).
package command

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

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
)

// CredentialSource reads a credential from a command's stdout.
type CredentialSource struct{ command string }

// New returns a source that runs command with /bin/sh -c.
func New(command string) *CredentialSource { return &CredentialSource{command: command} }

// Read runs the command and returns its stdout. The command gets gbu's environment, no
// stdin, and ctx: a canceled run stops it. A command that exits non-zero, or prints only
// spaces and line breaks, is an error. The error quotes the first line of stderr, where
// commands explain a failure, and never stdout, which may hold part of the secret.
func (s *CredentialSource) Read(ctx context.Context) (core.Secret, error) {
	cmd := exec.CommandContext(ctx, shell, "-c", s.command)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return core.Secret{}, fmt.Errorf("command %q failed: %w%s", s.command, err, quote(stderr.String()))
	}
	if strings.TrimSpace(stdout.String()) == "" {
		return core.Secret{}, fmt.Errorf("command %q printed nothing%s", s.command, quote(stderr.String()))
	}
	return core.NewSecret(stdout.String()), nil
}

// quote returns ": " and the first non-blank line of stderr, cut to maxStderr bytes, or ""
// when stderr is blank.
func quote(stderr string) string {
	for line := range strings.Lines(stderr) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > maxStderr {
			line = line[:maxStderr] + "…"
		}
		return ": " + line
	}
	return ""
}
