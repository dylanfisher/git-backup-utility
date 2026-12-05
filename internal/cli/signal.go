package cli

import (
	"context"
	"os/signal"
	"syscall"
)

// SignalContext returns a context that SIGINT or SIGTERM cancels, so a run stops its git
// children and records what finished (record 0004). After the first signal it restores the
// default handling, so a second one kills gbu at once instead of waiting for the run to wind
// down. stop releases the handler.
func SignalContext() (ctx context.Context, stop context.CancelFunc) {
	ctx, stop = signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	return ctx, stop
}
