package command_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/command"
)

// A canceled program's group is killed, so a child it started in the background doesn't
// outlive it.
func TestRunInGroupKillsTheChildrenOnCancel(t *testing.T) {
	t.Parallel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, sh, "-c", `sleep 30 & echo $! > `+pidFile+`; wait`)
	go func() {
		// Cancel once the child has started, which the pid file shows.
		for {
			if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	err := command.RunInGroup(ctx, cmd, command.Group{Signal: syscall.SIGKILL, WaitDelay: time.Second})

	var kerr *command.KillError
	if err == nil || errors.As(err, &kerr) {
		t.Errorf("err = %v, want the canceled program's error", err)
	}
	b, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatal(rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(b)))
	if perr != nil {
		t.Fatal(perr)
	}
	// The kill is sent before RunInGroup returns; the poll only waits for the OS to reap it.
	deadline := time.Now().Add(2 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d still runs after the cancel (cleanup kill: %v)", pid, syscall.Kill(pid, syscall.SIGKILL))
		}
		time.Sleep(10 * time.Millisecond)
	}
}
