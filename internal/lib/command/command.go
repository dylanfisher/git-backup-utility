// Package command runs programs other than git, such as launchctl, systemctl and crontab,
// behind an interface that tests replace with commandtest.Runner, so no test touches the real
// system. RunInGroup is the one way gbu runs a program, git included, that a cancel or timeout
// must stop along with every child it started.
package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs a program and returns what it wrote to stdout.
type Runner interface {
	// Run runs name with args, with stdin as its standard input (nil for none), and returns
	// its stdout. A program that ran and exited non-zero returns *ExitError, so a caller can
	// tell an expected exit code from a program that couldn't start.
	Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error)
}

// ExitError is a program that ran and exited with a non-zero code.
type ExitError struct {
	// Cmd is the program and its arguments, for messages.
	Cmd string
	// Code is the exit code.
	Code int
	// Stderr is what the program wrote to stderr, without surrounding spaces.
	Stderr string
}

func (e *ExitError) Error() string {
	msg := fmt.Sprintf("%s exited with code %d", e.Cmd, e.Code)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

var _ Runner = Exec{}

// Exec runs real programs.
type Exec struct{}

// Run runs name with os/exec.
func (Exec) Run(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && ctx.Err() == nil {
		return stdout.Bytes(), &ExitError{
			Cmd:    strings.Join(append([]string{name}, args...), " "),
			Code:   exit.ExitCode(),
			Stderr: strings.TrimSpace(stderr.String()),
		}
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("run %s: %w", name, err)
	}
	return stdout.Bytes(), nil
}
