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
	calls  []identity.JobRef
	lookup int
	send   func(identity.JobRef) (string, error)
	find   func(identity.JobRef) (string, error)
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
	if b.find != nil {
		return b.find(r)
	}
	return "", nil
}

func pendingMail(t *testing.T) *lifecycle {
	t.Helper()
	f := newLifecycle(t)
	f.ok(f.s.RequestLink(f.ctx, "signup", "user@example.test", "", ""))
	f.now = f.now.Add(time.Second)
	return f
}

func pushRef(r identity.JobRef) identity.JobRef {
	r.PublicationID, r.DeliveryID, r.Attempt = "admitted", "attempt", 1
	return r
}

func uncertainBroker(f *lifecycle) *broker {
	f.t.Helper()
	b := &broker{send: func(r identity.JobRef) (string, error) {
		job, ref := f.inspectJob(r.Key)
		if job.FirstPublish.IsZero() || job.PublishState != identity.PublishPending || ref != r {
			f.t.Fatal("missing first-send fence")
		}
		return "", identity.ErrUnknown
	}}
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnknown) || len(b.calls) != 1 {
		f.t.Fatal("expected an ambiguous publication", err)
	}
	b.send = nil
	return b
}

func TestReconcileUncertainPublish(t *testing.T) {
	f := pendingMail(t)
	b := uncertainBroker(f)
	b.find = func(identity.JobRef) (string, error) { return "", identity.ErrUnavailable }
	f.now = f.now.Add(time.Second)
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) || len(b.calls) != 1 {
		t.Fatal("unavailable lookup authorized a retry", err)
	}
	b.find = func(identity.JobRef) (string, error) { return "admitted", nil }
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	ref := b.calls[0]
	row, err := f.s.Store.Get(f.ctx, ref.Key)
	f.ok(err)
	j, _ := f.inspectJob(ref.Key)
	if !row.Expires.Equal(ref.Deadline) || j.PublishState != identity.PublishAccepted || j.Publication != "admitted" {
		t.Fatal("receipt not persisted through expiry")
	}
	f.now = f.now.Add(time.Minute)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	unchanged, err := f.s.Store.Get(f.ctx, ref.Key)
	f.ok(err)
	if !unchanged.Version.Equal(row.Version) || len(b.calls) != 1 || b.lookup != 2 {
		t.Fatal("reconciler polled accepted publication")
	}
	// DuePage uses an exclusive Unix-millisecond cutoff.
	f.now = ref.Deadline.Add(time.Millisecond)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if f.exists(ref.Key) || len(b.calls) != 1 || b.lookup != 2 {
		t.Fatal("expired notification was not cleaned up locally")
	}
}

func TestReconcilePurgeLeavesDueIndex(t *testing.T) {
	for _, state := range []identity.PublishState{identity.PublishAccepted, identity.PublishQuarantined} {
		t.Run(string(state), func(t *testing.T) {
			f := newLifecycle(t)
			key := identity.Key("purge", "deleted")
			tx := f.s.Begin(f.ctx)
			f.ok(tx.Create(identity.AccountRef("deleted"), identity.Account{ID: "deleted"}, time.Time{}))
			row := struct {
				identity.Job
				Account string
			}{identity.Job{DueAt: f.now, JobHistory: f.s.History}, "deleted"}
			f.ok(tx.Create(key, row, f.now))
			f.ok(tx.Commit())
			b := &broker{}
			if state == identity.PublishQuarantined {
				b.send = func(identity.JobRef) (string, error) { return "", identity.ErrInvalid }
			}
			for range 2 {
				f.now = f.now.Add(time.Hour)
				_, err := f.s.Reconcile(f.ctx, b)
				f.ok(err)
			}
			job, _ := f.inspectJob(key)
			saved, err := f.s.Store.Get(f.ctx, key)
			f.ok(err)
			if !saved.Expires.IsZero() || job.PublishState != state || len(b.calls) != 1 || b.lookup != 0 {
				t.Fatal("purge obligation lost or polled")
			}
		})
	}
}

func TestPushWinsPublishReply(t *testing.T) {
	f := pendingMail(t)
	b := &broker{send: func(r identity.JobRef) (string, error) {
		f.ok(f.s.RunJob(f.ctx, pushRef(r), f))
		return "admitted", nil
	}}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if len(b.calls) != 1 || len(f.mail) != 1 {
		t.Fatal("Push not processed")
	}
	f.ok(f.s.RunJob(f.ctx, pushRef(b.calls[0]), f))
	if f.exists(b.calls[0].Key) || len(f.mail) != 1 {
		t.Fatal("late reply restored completed job")
	}
}

func TestEarlyPushOutranksLateConflict(t *testing.T) {
	f := pendingMail(t)
	f.outage = true
	var held identity.Record
	b := &broker{send: func(r identity.JobRef) (string, error) {
		if err := f.s.RunJob(f.ctx, pushRef(r), f); err == nil {
			t.Fatal("temporary failure acknowledged")
		}
		var err error
		held, err = f.s.Store.Get(f.ctx, r.Key)
		f.ok(err)
		return "", identity.ErrInvalid
	}}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	ref := b.calls[0]
	j, _ := f.inspectJob(ref.Key)
	row, err := f.s.Store.Get(f.ctx, ref.Key)
	f.ok(err)
	if j.PublishState != identity.PublishAccepted || j.Publication != "admitted" ||
		!row.Version.Equal(held.Version) || !row.Expires.Equal(ref.Deadline) {
		t.Fatal("late conflict modified early Push")
	}
}

func TestLookupMissLosesToPush(t *testing.T) {
	f := pendingMail(t)
	b := uncertainBroker(f)
	f.outage = true
	f.now = f.now.Add(time.Second)
	b.find = func(r identity.JobRef) (string, error) {
		if err := f.s.RunJob(f.ctx, pushRef(r), f); err == nil {
			t.Fatal("temporary failure acknowledged")
		}
		return "", nil
	}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	j, _ := f.inspectJob(b.calls[0].Key)
	if len(b.calls) != 1 || b.lookup != 1 || j.Publication != "admitted" {
		t.Fatal("stale Lookup result authorized another publication")
	}
}

func TestLateReceiptCannotCleanAnAcceptedJob(t *testing.T) {
	f := pendingMail(t)
	f.outage = true
	b := &broker{send: func(r identity.JobRef) (string, error) {
		if err := f.s.RunJob(f.ctx, pushRef(r), f); err == nil {
			t.Fatal("temporary failure acknowledged")
		}
		f.now = r.Deadline.Add(time.Second)
		return "admitted", nil
	}}
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if !f.exists(b.calls[0].Key) {
		t.Fatal("late receipt removed a job owned by Push")
	}
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if f.exists(b.calls[0].Key) {
		t.Fatal("expiry cleanup failed")
	}
}

func TestReconcileLateConflictAfterSplit(t *testing.T) {
	f := newLifecycle(t)
	r := &receiver{routes: map[string]identity.EventRoute{}}
	f.s.Events = r
	tx := f.s.Begin(f.ctx)
	for _, client := range []string{"one", "two"} {
		uri := "https://rp.example/" + client
		r.routes[client] = identity.EventRoute{EventsURI: uri}
		f.ok(tx.Subscribe("deleted", client, "subject", uri, ""))
	}
	f.ok(tx.AccountEvent("deleted", "account.deleted"))
	f.ok(tx.Commit())
	key := f.jobKeys("event")[0]
	tx = f.s.Begin(f.ctx)
	job, _, save, err := f.s.InspectJob(tx, key)
	f.ok(err)
	job.FirstPublish, job.PublishState = f.now, identity.PublishLookupOnly
	f.ok(save(f.now))
	f.ok(tx.Commit())
	f.now = f.now.Add(time.Second)
	b := &broker{find: func(ref identity.JobRef) (string, error) {
		f.ok(f.s.RunJob(f.ctx, pushRef(ref), nil))
		return "", identity.ErrInvalid
	}}
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	next, _ := f.inspectJob(key)
	if b.lookup != 1 || len(b.calls) != 0 || next.Step != 1 || next.PublishState != identity.PublishPending ||
		!next.FirstPublish.IsZero() || next.Publication != "" {
		t.Fatal("previous admission leaked into the new split step")
	}
}

func TestReconcileAdmissionWindow(t *testing.T) {
	const limit = 7*24*time.Hour - 4*time.Second
	for _, offset := range []time.Duration{limit - time.Nanosecond, limit, limit + time.Nanosecond, 7 * 24 * time.Hour, -time.Second} {
		t.Run(offset.String(), func(t *testing.T) {
			f := pendingMail(t)
			b := uncertainBroker(f)
			tx := f.s.Begin(f.ctx)
			j, _, save, err := f.s.InspectJob(tx, b.calls[0].Key)
			f.ok(err)
			j.FirstPublish = f.now.Add(-offset)
			f.ok(save(f.now.Add(-time.Second)))
			f.ok(tx.Commit())
			_, err = f.s.Reconcile(f.ctx, b)
			if b.lookup != 1 {
				t.Fatal("skipped lookup")
			}
			if offset == limit-time.Nanosecond {
				f.ok(err)
				if len(b.calls) != 2 || b.calls[0] != b.calls[1] {
					t.Fatal("retry changed inputs")
				}
				return
			}
			if len(b.calls) != 1 || !errors.Is(err, identity.ErrUnavailable) {
				t.Fatal("unsafe publish", err)
			}
			latched, _ := f.inspectJob(b.calls[0].Key)
			if latched.PublishState != identity.PublishLookupOnly {
				t.Fatal("missing durable lookup-only latch")
			}
			f.now = f.now.Add(time.Minute)
			if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) || len(b.calls) != 1 || b.lookup != 2 {
				t.Fatal("admission fence reopened")
			}
			b.find = func(identity.JobRef) (string, error) { return "admitted", nil }
			f.now = f.now.Add(time.Minute)
			_, err = f.s.Reconcile(f.ctx, b)
			f.ok(err)
			resolved, _ := f.inspectJob(b.calls[0].Key)
			if resolved.PublishState != identity.PublishAccepted || len(b.calls) != 1 {
				t.Fatal("receipt did not resolve lookup-only")
			}
		})
	}
}

func TestRollbackAfterLookup(t *testing.T) {
	f := pendingMail(t)
	b := uncertainBroker(f)
	f.now = f.now.Add(time.Second)
	b.find = func(identity.JobRef) (string, error) {
		f.now = f.now.Add(-2 * time.Second)
		return "", nil
	}
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal(err)
	}
	b.find = nil
	f.now = f.now.Add(time.Minute)
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) || len(b.calls) != 1 || b.lookup != 2 {
		t.Fatal("clock restoration reopened admission")
	}
}

func TestRollbackAfterFirstWrite(t *testing.T) {
	f := pendingMail(t)
	key := f.jobKeys("mail")[0]
	db := &uncertain{Store: f.s.Store, mode: "confirmed"}
	db.after = func() {
		db.after = nil
		f.now = f.now.Add(-time.Second)
	}
	f.s.Store = pages{db, func(time.Time, string) ([]string, string, error) {
		return []string{key}, "", nil
	}}
	b := &broker{}
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.s.Reconcile(f.ctx, b); !errors.Is(err, identity.ErrUnavailable) || len(b.calls) != 0 || b.lookup != 1 {
		t.Fatal("rollback during first write reopened admission")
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
	b := uncertainBroker(f)
	b.find = func(identity.JobRef) (string, error) { return "", identity.ErrInvalid }
	f.now = f.now.Add(time.Second)
	_, err := f.s.Reconcile(f.ctx, b)
	f.ok(err)
	ref := b.calls[0]
	j, _ := f.inspectJob(ref.Key)
	row, err := f.s.Store.Get(f.ctx, ref.Key)
	f.ok(err)
	if j.PublishState != identity.PublishQuarantined || !row.Expires.Equal(ref.Deadline) {
		t.Fatal("missing quarantine")
	}
	f.now = f.now.Add(time.Minute)
	_, err = f.s.Reconcile(f.ctx, b)
	f.ok(err)
	if err = f.s.RunJob(f.ctx, pushRef(ref), f); err == nil || len(f.mail) > 0 || b.lookup != 1 || len(b.calls) != 1 {
		t.Fatal("quarantine was bypassed")
	}
}

func TestWakeAfterOldCheckpoint(t *testing.T) {
	f := newLifecycle(t)
	b := &broker{}
	original := f.now
	n := 0
	f.s.Store = pages{f.s.Store, func(cutoff time.Time, token string) ([]string, string, error) {
		n++
		switch n {
		case 1, 3:
			if token != "" || !cutoff.Equal(f.now) {
				t.Fatal("expected current walk")
			}
			return nil, "more", nil
		case 2, 4:
			if token != "more" || (n == 2) != cutoff.Equal(original) {
				t.Fatal("wrong resumed cutoff")
			}
			return nil, "", nil
		}
		t.Fatal("unbounded scan")
		return nil, "", nil
	}}
	more, err := f.s.Reconcile(f.ctx, b)
	if err != nil || !more {
		t.Fatal("expected checkpoint")
	}
	f.now = f.now.Add(time.Second)
	since := f.now
	for i := 0; i < 3; i++ {
		more, err = f.s.ReconcileSince(f.ctx, b, since)
		if err != nil || more != (i < 2) {
			t.Fatalf("page %d: %t %v", i, more, err)
		}
		f.now = f.now.Add(time.Second)
	}
	if n != 4 {
		t.Fatal("missing fresh walk")
	}
}
