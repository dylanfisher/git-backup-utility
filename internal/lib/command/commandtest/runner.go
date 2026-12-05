// Package commandtest holds a fake command.Runner that records each call and answers from a
// function the test supplies, so no test runs launchctl, systemctl or crontab for real.
package commandtest

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

var _ command.Runner = (*Runner)(nil)

// Call is one recorded Run.
type Call struct {
	// Line is the program and its arguments joined by spaces, which is what most tests
	// compare.
	Line  string
	Args  []string // the program and its arguments
	Stdin string
}

// Runner is a fake command.Runner. It is safe for concurrent use.
type Runner struct {
	// Respond answers a call. Nil answers every call with no output and no error.
	Respond func(c Call) ([]byte, error)

	mu    sync.Mutex
	calls []Call
}

// Run records the call and returns Respond's answer.
func (r *Runner) Run(_ context.Context, stdin []byte, name string, args ...string) ([]byte, error) {
	all := append([]string{name}, args...)
	c := Call{Line: strings.Join(all, " "), Args: all, Stdin: string(stdin)}
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
	if r.Respond == nil {
		return nil, nil
	}
	return r.Respond(c)
}

// Calls returns every call so far, in order.
func (r *Runner) Calls() []Call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// Lines returns the Line of every call so far, in order.
func (r *Runner) Lines() []string {
	var out []string
	for _, c := range r.Calls() {
		out = append(out, c.Line)
	}
	return out
}

// Exit returns the error a program gives when it exits with code and writes stderr.
func Exit(c Call, code int, stderr string) error {
	return &command.ExitError{Cmd: c.Line, Code: code, Stderr: stderr}
}
