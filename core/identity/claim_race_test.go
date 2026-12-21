package identity_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// Commit the first claim but lose its reply and receipt read. Later,
// synchronize two deliveries immediately before the same guarded write.
type claimRace struct {
	identity.Store
	writes                   atomic.Int32
	committed, resume, ready chan struct{}
}

func (r *claimRace) Apply(ctx context.Context, ops []identity.Change) error {
	switch r.writes.Add(1) {
	case 1:
		if err := r.Store.Apply(ctx, ops); err != nil {
			return err
		}
		close(r.committed)
		select {
		case <-r.resume:
			return identity.ErrUnknown
		case <-ctx.Done():
			return ctx.Err()
		}
	case 2:
		select {
		case <-r.ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	case 3:
		close(r.ready)
	}
	return r.Store.Apply(ctx, ops)
}

func (r *claimRace) Get(ctx context.Context, key string) (identity.Record, error) {
	if strings.HasPrefix(key, "receipt-") {
		return identity.Record{}, identity.ErrUnavailable
	}
	return r.Store.Get(ctx, key)
}

func TestCompetingPushAfterLostClaim(t *testing.T) {
	f := newLifecycle(t)
	ref := f.pendingMail()
	r := &claimRace{Store: f.s.Store, committed: make(chan struct{}), resume: make(chan struct{}), ready: make(chan struct{})}
	f.s.Store = r
	ctx, cancel := context.WithTimeout(f.ctx, 15*time.Second)
	defer cancel()
	var calls atomic.Int32
	sender := deliveryFunc(func(context.Context, identity.Message) error { calls.Add(1); return nil })
	results := make(chan error, 2)
	go func() { results <- f.s.RunJob(ctx, ref, sender) }()
	select {
	case <-r.committed:
	case err := <-results:
		t.Fatal("claim failed", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := f.s.RunJob(ctx, ref, sender); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("acknowledged busy claim", err)
	}
	close(r.resume)
	if err := <-results; !errors.Is(err, identity.ErrUnknown) || calls.Load() != 0 {
		t.Fatal("uncertain claim authorized delivery", err)
	}
	f.now = f.now.Add(31 * time.Second)
	if err := f.s.RunJob(ctx, ref, sender); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("expired attempt replayed", err)
	}
	ref.Attempt++
	ref.DeliveryID = identity.Random()
	for range 2 {
		go func() { results <- f.s.RunJob(ctx, ref, sender) }()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, identity.ErrConflict) || b != nil || calls.Load() != 1 || f.exists(ref.Key) {
		t.Fatalf("unexpected recovery outcomes %v and %v, sends %d", a, b, calls.Load())
	}
}
