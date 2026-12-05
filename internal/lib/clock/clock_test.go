package clock_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock"
)

func TestRealSleepReturnsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// An hour-long sleep returns at once, so the test does not wait on real time.
	if err := (clock.Real{}).Sleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("Sleep() error = %v, want context.Canceled", err)
	}
}

func TestRealSleepZeroReturnsAtOnce(t *testing.T) {
	if err := (clock.Real{}).Sleep(t.Context(), 0); err != nil {
		t.Errorf("Sleep(0) error = %v", err)
	}
}
