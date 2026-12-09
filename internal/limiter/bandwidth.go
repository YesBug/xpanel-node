package limiter

import (
	"context"
	"errors"
	"time"
)

type ReserveFunc func(context.Context, int, bool) (int, time.Duration, error)

type directionBudget struct {
	busy    chan struct{}
	bytes   int
	expires time.Time
}
type accountBudget struct {
	id               int
	reserve          ReserveFunc
	upload, download directionBudget
}

func newAccountBudget(id int, reserve ReserveFunc) *accountBudget {
	return &accountBudget{
		id: id, reserve: reserve,
		upload:   directionBudget{busy: make(chan struct{}, 1)},
		download: directionBudget{busy: make(chan struct{}, 1)},
	}
}

func (b *accountBudget) wait(ctx context.Context, download bool, n int) error {
	if b.reserve == nil {
		return errors.New("shared bandwidth coordinator missing")
	}
	d := &b.upload
	if download {
		d = &b.download
	}
	select {
	case d.busy <- struct{}{}:
		defer func() { <-d.busy }()
	case <-ctx.Done():
		return ctx.Err()
	}
	for n > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.bytes == 0 || !time.Now().Before(d.expires) {
			count, delay, err := b.reserve(ctx, b.id, download)
			if err != nil {
				return err
			}
			if delay > 0 {
				timer := time.NewTimer(delay)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			// Unused bytes expire. An idle node cannot stockpile grants.
			d.bytes, d.expires = count, time.Now().Add(200*time.Millisecond)
		}
		used := min(n, d.bytes)
		d.bytes -= used
		n -= used
	}
	return nil
}
