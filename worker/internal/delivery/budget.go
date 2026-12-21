// Package delivery bounds an external effect inside a confirmed job lease.
package delivery

import (
	"context"
	"time"
)

// Work leaves four seconds for the closing Apply and a possible receipt
// lookup. The caller has already capped ctx at the lease and request cutoff.
func Work(ctx context.Context, end time.Time) (context.Context, context.CancelFunc, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	stop := end.Add(-4 * time.Second)
	if time.Until(stop) <= time.Second {
		return nil, nil, context.DeadlineExceeded
	}
	work, cancel := context.WithDeadline(ctx, stop)
	return work, cancel, nil
}
