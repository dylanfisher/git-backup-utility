package clocktest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dylanfisher/git-backup-utility/internal/lib/clock/clocktest"
)

var start = time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)

func TestNowAndAdvance(t *testing.T) {
	f := clocktest.New(start)
	if got := f.Now(); !got.Equal(start) {
		t.Errorf("Now() = %v, want %v", got, start)
	}
	f.Advance(90 * time.Minute)
	if want := start.Add(90 * time.Minute); !f.Now().Equal(want) {
		t.Errorf("Now() after Advance = %v, want %v", f.Now(), want)
	}
	later := start.Add(48 * time.Hour)
	f.Set(later)
	if !f.Now().Equal(later) {
		t.Errorf("Now() after Set = %v, want %v", f.Now(), later)
	}
}

func TestSleepWaitsForAdvance(t *testing.T) {
	f := clocktest.New(start)
	done := make(chan error, 1)
	go func() { done <- f.Sleep(t.Context(), time.Minute) }()
	f.BlockUntil(1)

	f.Advance(59 * time.Second)
	select {
	case err := <-done:
		t.Fatalf("Sleep returned %v before its duration passed", err)
	default:
	}
	if f.Sleepers() != 1 {
		t.Errorf("Sleepers() = %d, want 1 while the sleep is not due", f.Sleepers())
	}

	f.Advance(time.Second)
	if err := <-done; err != nil {
		t.Errorf("Sleep() error = %v", err)
	}
	if f.Sleepers() != 0 {
		t.Errorf("Sleepers() = %d, want 0 after the sleep returned", f.Sleepers())
	}
}

func TestSleepReturnsWhenCanceled(t *testing.T) {
	f := clocktest.New(start)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.Sleep(ctx, time.Hour) }()
	f.BlockUntil(1)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("Sleep() error = %v, want context.Canceled", err)
	}
	if f.Sleepers() != 0 {
		t.Errorf("Sleepers() = %d, want 0 after a canceled sleep", f.Sleepers())
	}
}

func TestSleepNonPositiveReturnsAtOnce(t *testing.T) {
	f := clocktest.New(start)
	if err := f.Sleep(t.Context(), 0); err != nil {
		t.Errorf("Sleep(0) error = %v", err)
	}
	if err := f.Sleep(t.Context(), -time.Second); err != nil {
		t.Errorf("Sleep(-1s) error = %v", err)
	}
}
