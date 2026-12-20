package identity_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

type broker struct {
	calls            []identity.JobRef
	lookup, statuses int
	recovered        string
	state            identity.DeliveryStatus
	send             func(identity.JobRef) (string, error)
}

func (b *broker) Publish(_ context.Context, r identity.JobRef) (string, error) {
	b.calls = append(b.calls, r)
	if b.send != nil {
		return b.send(r)
	}
	return "admitted", nil
}
func (b *broker) Lookup(_ context.Context, r identity.JobRef) (string, error) {
	b.lookup++
	if len(b.calls) > 0 && r != b.calls[0] {
		return "", identity.ErrInvalid
	}
	return b.recovered, nil
}
func (b *broker) Status(_ context.Context, _ identity.JobRef, id string) (identity.DeliveryStatus, error) {
	b.statuses++
	if id != "admitted" {
		return 0, identity.ErrInvalid
	}
	return b.state, nil
}
func pendingMail(t *testing.T) *lifecycle {
	t.Helper()
	f := newLifecycle(t)
	f.ok(f.s.RequestLink(f.ctx, "signup", "user@example.test", "", ""))
	f.now = f.now.Add(time.Second)
	return f
}
func TestReconcileUncertainPublishAndDLQ(t *testing.T) {
	f := pendingMail(t)
	b := &broker{send: func(identity.JobRef) (string, error) { return "", identity.ErrUnknown }}
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnknown) {
		t.Fatal(err)
	}
	b.recovered = "admitted"
	f.now = f.now.Add(time.Second)
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	for _, state := range []identity.DeliveryStatus{identity.DeliveryPending, identity.DeliveryDead, identity.DeliveryGone, identity.DeliveryDone} {
		b.state = state
		f.now = f.now.Add(31 * time.Second)
		_, err = f.s.Reconcile(f.ctx, b)
		f.ok(err)
	}
	if len(b.calls) != 1 || b.lookup != 1 || b.statuses != 4 {
		t.Fatalf("unexpected publication history %+v", b)
	}
}
func TestPushWinsPublishReply(t *testing.T) {
	f := pendingMail(t)
	b := &broker{send: func(r identity.JobRef) (string, error) {
		f.ok(f.s.RunJob(f.ctx, r, f))
		return "admitted", nil
	}}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 1 || len(f.mail) != 1 {
		t.Fatal("Push not processed")
	}
	f.ok(f.s.RunJob(f.ctx, b.calls[0], f))
	row, err := f.s.Store.Get(f.ctx, b.calls[0].Key)
	f.ok(err)
	if !row.Version.IsZero() || len(f.mail) != 1 {
		t.Fatal("late reply restored completed job")
	}
}
func TestReconcileLostLease(t *testing.T) {
	f := pendingMail(t)
	b := &broker{}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 1 {
		t.Fatal("missing job")
	}
	old := b.calls[0]
	tx := f.s.Begin(f.ctx)
	j, _, save, err := f.s.InspectJob(tx, old.Key)
	f.ok(err)
	j.ClaimedAt, j.LeaseUntil, j.Lease = f.now, f.now.Add(30*time.Second), identity.Random()
	f.ok(save(j.LeaseUntil))
	f.ok(tx.Commit())
	f.now = f.now.Add(31 * time.Second)
	b.state = identity.DeliveryDead
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	held, _ := f.inspectJob(old.Key)
	if held.Lease != j.Lease {
		t.Fatal("recovery bypassed DLQ")
	}
	b.state = identity.DeliveryDone
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	f.now = f.now.Add(time.Second)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 2 || b.calls[1].Generation != old.Generation+1 || !b.calls[1].DueAt.Equal(j.ClaimedAt.Add(f.s.RetryInterval)) {
		t.Fatal("missing recovery fence")
	}
	f.ok(f.s.RunJob(f.ctx, old, f))
	if len(f.mail) != 0 {
		t.Fatal("old lease authorized delivery")
	}
}
func TestReconcileAdmissionWindow(t *testing.T) {
	for _, offset := range []time.Duration{7 * 24 * time.Hour, -time.Second, time.Hour} {
		f := pendingMail(t)
		b := &broker{send: func(identity.JobRef) (string, error) { return "", identity.ErrUnknown }}
		_, _ = f.s.Reconcile(f.ctx, b)
		if len(b.calls) != 1 {
			t.Fatal("no publish")
		}
		tx := f.s.Begin(f.ctx)
		j, _, save, err := f.s.InspectJob(tx, b.calls[0].Key)
		f.ok(err)
		j.FirstPublish = f.now.Add(-offset)
		f.ok(save(f.now.Add(-time.Second)))
		f.ok(tx.Commit())
		b.send = nil
		_, err = f.s.Reconcile(f.ctx, b)
		if b.lookup != 1 {
			t.Fatal("skipped lookup")
		}
		if offset == time.Hour {
			f.ok(err)
			if len(b.calls) != 2 || b.calls[0] != b.calls[1] {
				t.Fatal("retry changed inputs")
			}
		} else if len(b.calls) != 1 || !errors.Is(err, identity.ErrUnavailable) {
			t.Fatal("unsafe publish")
		} else {
			f.now = f.now.Add(time.Minute)
			if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) || len(b.calls) != 1 || b.lookup != 2 {
				t.Fatal("admission fence reopened")
			}
		}
	}
}

type pages struct {
	identity.Store
	page func(time.Time, string) ([]string, string, error)
}

func (p pages) DuePage(_ context.Context, cutoff time.Time, token string, n int) ([]string, string, error) {
	if n != 100 {
		return nil, "", identity.ErrInvalid
	}
	return p.page(cutoff, token)
}
func TestReconcileCheckpointAndInvalidToken(t *testing.T) {
	f := newLifecycle(t)
	b := &broker{}
	key := identity.Key("receipt", "temporary")
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create(key, "dead", f.now.Add(-time.Second)))
	f.ok(tx.Commit())
	start := f.now
	n := 0
	f.s.Store = pages{f.s.Store, func(cutoff time.Time, token string) ([]string, string, error) {
		n++
		if n < 4 && !cutoff.Equal(start) {
			t.Fatal("changed cutoff")
		}
		switch n {
		case 1:
			return nil, "empty", nil
		case 2:
			if token != "empty" {
				t.Fatal("lost empty continuation")
			}
			return []string{key}, "gone", nil
		case 3:
			if token != "gone" {
				t.Fatal("unvisited suffix lost")
			}
			return nil, "", identity.ErrContinuation
		case 4:
			if token != "" || !cutoff.After(start) {
				t.Fatal("did not restart")
			}
			return nil, "", nil
		}
		t.Fatal("extra query")
		return nil, "", nil
	}}
	for i := range 5 {
		ctx := f.ctx
		if i == 1 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Second)
			defer cancel()
		}
		more, err := f.s.Reconcile(ctx, b)
		f.ok(err)
		if i == 1 {
			for range 2 {
				if again, err := f.s.Reconcile(ctx, b); again || !errors.Is(err, identity.ErrUnavailable) {
					t.Fatal("short budget triggered another continuation")
				}
			}
		}
		if more != (i < 4) {
			t.Fatal("continuation", i)
		}
		record, err := f.s.Store.Get(f.ctx, key)
		f.ok(err)
		if (i >= 2) != record.Version.IsZero() {
			t.Fatal("checkpoint skipped or prematurely visited key", i)
		}
		f.now = f.now.Add(time.Second)
	}
}
func TestReconcileLargeBacklog(t *testing.T) {
	f := newLifecycle(t)
	for i := range 230 {
		key := identity.Key("challenge", fmt.Sprint(i))
		tx := f.s.Begin(f.ctx)
		f.ok(tx.Create(key, true, f.now.Add(-time.Minute)))
		f.ok(tx.Commit())
	}
	held := identity.Key("reserved", "test")
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create(held, true, f.now.Add(-time.Minute)))
	f.ok(tx.Commit())
	for i := range 3 {
		more, err := f.s.Reconcile(f.ctx, &broker{})
		f.ok(err)
		if more != (i < 2) {
			t.Fatal("incorrect continuation", i)
		}
	}
	due, err := f.s.Store.Expired(f.ctx, f.now, 1000)
	f.ok(err)
	if len(due) != 1 || due[0] != held {
		t.Fatal("missed due items or deleted reservation")
	}
}

func TestConflictQuarantinesPublication(t *testing.T) {
	f := pendingMail(t)
	b := &broker{send: func(identity.JobRef) (string, error) { return "", identity.ErrInvalid }}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 1 {
		t.Fatal("missing publication")
	}
	f.now = f.now.Add(time.Minute)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if err = f.s.RunJob(f.ctx, b.calls[0], f); err == nil || len(f.mail) > 0 || b.lookup != 0 || len(b.calls) != 1 {
		t.Fatal("quarantine was bypassed")
	}
}

func TestManualRetryCannotBypassReleasedTransport(t *testing.T) {
	f := pendingMail(t)
	b := &broker{}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	f.outage = true
	f.ok(f.s.RunJob(f.ctx, b.calls[0], f))
	f.now = f.now.Add(time.Second)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 2 {
		t.Fatal("missing scheduled publication")
	}
	next := b.calls[1]
	early := f.s.Begin(f.ctx)
	f.ok(f.s.RetryMail(early, next.Key))
	f.now = next.DueAt
	if early.Commit() == nil {
		t.Fatal("late manual transaction")
	}
	b.state = identity.DeliveryDead
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if b.statuses != 1 {
		t.Fatal("missed dead letter")
	}
	f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), next.Key))
}
