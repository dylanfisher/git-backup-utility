package git

// Error is a git invocation that failed. It names the subcommand and carries git's standard
// error, never the arguments or the environment, which may hold a URL or a credential.
type Error struct {
	// Subcommand is the git command that failed, such as "fetch".
	Subcommand string
	// ExitCode is git's exit status, or -1 when git didn't exit on its own.
	ExitCode int
	// Stderr is git's standard error, trimmed.
	Stderr string
	// Err is the underlying error: the exit status, or ctx.Err() when the call was canceled or
	// ran out of time.
	Err error
	// notFound is set by an operation that read Stderr as "the remote has no repository".
	notFound bool
}

func (e *Error) Error() string {
	msg := "git " + e.Subcommand + ": " + e.Err.Error()
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

// Is reports whether target is ErrNotFound and the operation that failed found no
// repository at the remote.
func (e *Error) Is(target error) bool { return target == ErrNotFound && e.notFound }
