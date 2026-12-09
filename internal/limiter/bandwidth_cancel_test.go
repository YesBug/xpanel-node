package limiter

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestCanceledBandwidthWaiterLeavesBusyDirection(t *testing.T) {
	var uploads, downloads atomic.Int32
	release := make(chan struct{})
	entered := make(chan struct{})
	budget := newAccountBudget(1, func(_ context.Context, _ int, download bool) (int, time.Duration, error) {
		if download {
			downloads.Add(1)
		} else if uploads.Add(1) == 1 {
			close(entered)
			<-release
		}
		return 100, 0, nil
	})
	first := make(chan error, 1)
	go func() { first <- budget.wait(t.Context(), false, 80) }()
	<-entered

	canceled, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- budget.wait(canceled, false, 20) }()
	if err := budget.wait(t.Context(), true, 100); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting upload returned %v", err)
		}
	case <-time.After(time.Second):
		t.Error("canceled upload still waiting for the other upload's reservation")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := budget.wait(t.Context(), false, 20); err != nil {
		t.Fatal(err)
	}
	if uploads.Load() != 1 || downloads.Load() != 1 {
		t.Fatalf("unexpected grants: %d upload, %d download", uploads.Load(), downloads.Load())
	}
}

func TestCanceledImmediateGrantIsDiscarded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	budget := newAccountBudget(1, func(context.Context, int, bool) (int, time.Duration, error) {
		calls++
		if calls == 1 {
			cancel()
		}
		return 100, 0, nil
	})
	if err := budget.wait(ctx, false, 20); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled transfer returned %v", err)
	}
	if err := budget.wait(t.Context(), false, 20); err != nil || calls != 2 {
		t.Fatalf("next transfer returned %v after %d grants", err, calls)
	}
}
