package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

// Group says how RunInGroup starts a program in a process group of its own and stops it.
type Group struct {
	// Session starts the program in a new session, which also leaves it with no controlling
	// terminal, so a child such as ssh can't stop to ask for input. Otherwise the program gets
	// a new process group in gbu's session.
	Session bool
	// Signal is sent to the whole group when ctx is done.
	Signal syscall.Signal
	// WaitDelay is how long Run waits, after the signal or after the program exits, for the
	// program to exit and for a child that still holds its output to let go, before the
	// program is killed and its output closed.
	WaitDelay time.Duration
}

// KillError is a process group that RunInGroup couldn't kill after ctx was done.
type KillError struct {
	// PID is the group's ID, the program's process ID.
	PID int
	Err error
}

func (e *KillError) Error() string { return fmt.Sprintf("kill process group %d: %v", e.PID, e.Err) }

func (e *KillError) Unwrap() error { return e.Err }

// RunInGroup runs cmd, which exec.CommandContext made with ctx, in a process group of its own
// that holds the program and everything it starts. When ctx is done the group gets g.Signal,
// and after cmd exits every member left gets SIGKILL, so no child outlives a cancel or a
// timeout. It returns cmd.Run's error, or a *KillError when the final kill fails.
func RunInGroup(ctx context.Context, cmd *exec.Cmd, g Group) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: g.Session, Setpgid: !g.Session}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, g.Signal) }
	cmd.WaitDelay = g.WaitDelay
	err := cmd.Run()
	if ctx.Err() != nil && cmd.Process != nil {
		// A child that outlived the program still has the group ID, which the OS doesn't
		// reuse while any member lives. ESRCH means none is left; macOS answers EPERM when the
		// only members left are zombies waiting for init to reap them.
		kerr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if kerr != nil && !errors.Is(kerr, syscall.ESRCH) && !errors.Is(kerr, syscall.EPERM) {
			return &KillError{PID: cmd.Process.Pid, Err: kerr}
		}
	}
	return err
}
