package limiter

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSharedGrantsAreDirectionalAndFailClosed(t *testing.T) {
	var calls []bool
	outage := errors.New("offline")
	b := newAccountBudget(1, func(ctx context.Context, id int, download bool) (int, time.Duration, error) {
		calls = append(calls, download)
		if len(calls) > 2 {
			return 0, 0, outage
		}
		return 100, 0, nil
	})
	for _, download := range []bool{true, false, true} {
		if err := b.wait(context.Background(), download, 50); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || !calls[0] || calls[1] {
		t.Fatalf("unexpected grants %v", calls)
	}
	if err := b.wait(context.Background(), true, 1); !errors.Is(err, outage) {
		t.Fatal(err)
	}
	b.upload.expires = time.Now().Add(-time.Second)
	if err := b.wait(context.Background(), false, 1); !errors.Is(err, outage) {
		t.Fatal("used expired credit", err)
	}
}

func TestCanceledGrantCannotBeReused(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	b := newAccountBudget(1, func(context.Context, int, bool) (int, time.Duration, error) {
		calls++
		if calls == 1 {
			cancel()
			return 100, time.Hour, nil
		}
		return 100, 0, nil
	})
	if err := b.wait(ctx, true, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := b.wait(context.Background(), true, 1); err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}
