package cli

import (
	"syscall"
	"testing"
)

// The test sends one signal to its own process. SignalContext's handler is installed before
// the signal is sent, so the signal can't take the default action and end the test binary. A
// context that is never canceled fails the test at the suite's timeout.
func TestSignalContextCancelsOnSIGTERM(t *testing.T) {
	ctx, stop := SignalContext()
	defer stop()

	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	<-ctx.Done()
}
