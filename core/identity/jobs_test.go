package identity_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

func (f *lifecycle) jobKeys(kind string) []string {
	f.t.Helper()
	keys, err := f.s.Store.Expired(f.ctx, f.now.Add(time.Hour), 1000)
	f.ok(err)
	var matching []string
	for _, k := range keys {
		if strings.HasPrefix(k, kind+"-") {
			matching = append(matching, k)
		}
	}
	return matching
}

func (f *lifecycle) inspectJob(key string) (*identity.Job, identity.JobRef) {
	f.t.Helper()
	tx := f.s.Begin(f.ctx)
	job, ref, _, err := f.s.InspectJob(tx, key)
	f.ok(err)
	if job == nil {
		f.t.Fatalf("expected live job %q", key)
	}
	return job, ref
}

func (f *lifecycle) pendingMail() identity.JobRef {
	f.t.Helper()
	f.ok(f.s.RequestLink(f.ctx, "signup", address, "", ""))
	keys := f.jobKeys("mail")
	if len(keys) != 1 {
		f.t.Fatal("expected one notification")
	}
	_, ref := f.inspectJob(keys[0])
	return ref
}

func TestJobExecutionAndRetryGeneration(t *testing.T) {
	f := newLifecycle(t)
	f.now = f.now.Add(123 * time.Nanosecond)
	ref := f.pendingMail()
	if ref.Generation != 1 || ref.History != f.s.History || !ref.DueAt.Equal(f.now) {
		t.Fatal(ref)
	}
	old := ref
	old.History = "foreign"
	f.ok(f.s.RunJob(f.ctx, old, f))
	for _, bad := range []identity.JobRef{
		{Key: "deployment", History: ref.History, Generation: 1, DueAt: f.now},
		{Key: ref.Key, History: ref.History, Generation: 2, DueAt: f.now, Deadline: ref.Deadline},
		{Key: ref.Key, History: ref.History, Generation: 1, DueAt: f.now.Add(time.Hour), Deadline: ref.Deadline},
		{Key: ref.Key, History: ref.History, Generation: 1, DueAt: f.now, Deadline: ref.Deadline.Add(time.Second)},
	} {
		if err := f.s.RunJob(f.ctx, bad, f); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid ref: %v", err)
		}
	}
	short, cancel := context.WithTimeout(f.ctx, 4*time.Second)
	defer cancel()
	if err := f.s.RunJob(short, ref, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("short budget: %v", err)
	}
	ref.DueAt = ref.DueAt.Truncate(time.Millisecond).Add(time.Millisecond)
	ref.Deadline = ref.Deadline.Truncate(time.Millisecond)
	f.now = ref.DueAt
	claimed := f.now
	f.ok(f.s.RunJob(f.ctx, ref, deliveryFunc(func(ctx context.Context, _ identity.Message) error {
		live, copy := f.inspectJob(ref.Key)
		if live.Lease == "" || !live.LeaseUntil.Equal(claimed.Add(30*time.Second)) || copy.Generation != ref.Generation || copy.DueAt.Equal(live.LeaseUntil) {
			t.Fatal(live)
		}
		if until, ok := ctx.Deadline(); !ok || time.Until(until) > 30*time.Second {
			t.Fatal("missing send deadline")
		}
		f.ok(f.s.RunJob(f.ctx, ref, f)) // Another Push during this lease.
		f.now = f.now.Add(2 * time.Second)
		return identity.ErrUnavailable
	})))
	obs, err := f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || obs.OK || !obs.At.Equal(f.now) {
		t.Fatal(obs)
	}
	next, retry := f.inspectJob(ref.Key)
	if next.Generation != 2 || next.Lease != "" || !next.DueAt.Equal(claimed.Add(f.s.RetryInterval)) {
		t.Fatal(next)
	}
	if err := f.s.RunJob(f.ctx, retry, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("early retry: %v", err)
	}
	// A still scheduled or redriven request cannot win a manual retry race.
	tx := f.s.Begin(f.ctx)
	f.ok(f.s.RetryMail(tx, ref.Key))
	f.ok(tx.Commit())
	_, manual := f.inspectJob(ref.Key)
	if manual.Generation != 3 || !manual.DueAt.Equal(f.now) {
		t.Fatal(manual)
	}
	f.ok(f.s.RunJob(f.ctx, retry, f))
	f.ok(f.s.RunJob(f.ctx, ref, f))
	if len(f.mail) != 0 {
		t.Fatal("obsolete generation sent")
	}
	f.ok(f.s.RunJob(f.ctx, manual, f))
	f.ok(f.s.RunJob(f.ctx, manual, f))
	if len(f.mail) != 1 || f.exists(ref.Key) {
		t.Fatal("completion did not release payload exactly once")
	}
	obs, err = f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || !obs.OK {
		t.Fatal(obs)
	}
}

func TestClaimOutcomeAndDeadline(t *testing.T) {
	for _, mode := range []string{"lost", "confirmed", "late"} {
		t.Run(mode, func(t *testing.T) {
			f := newLifecycle(t)
			ref := f.pendingMail()
			store := &uncertain{Store: f.s.Store, mode: mode}
			if mode == "late" {
				store.after = func() { f.now = f.now.Add(30 * time.Second) }
			}
			f.s.Store = store
			err := f.s.RunJob(f.ctx, ref, f)
			switch mode {
			case "lost":
				if !errors.Is(err, identity.ErrUnknown) || len(f.mail) != 0 || store.calls != 1 {
					t.Fatal(err, store.calls)
				}
			case "confirmed":
				if err != nil || len(f.mail) != 1 || store.calls != 2 {
					t.Fatal(err, store.calls)
				}
			case "late":
				if !errors.Is(err, identity.ErrLate) || len(f.mail) != 0 || store.calls != 1 {
					t.Fatal(err, store.calls)
				}
			}
		})
	}
	f := newLifecycle(t)
	f.s.NotificationTTL = 10 * time.Second
	ref := f.pendingMail()
	err := f.s.RunJob(f.ctx, ref, deliveryFunc(func(context.Context, identity.Message) error {
		job, _ := f.inspectJob(ref.Key)
		if !job.LeaseUntil.Equal(ref.Deadline) {
			t.Fatal(job)
		}
		f.now = job.LeaseUntil
		return nil
	}))
	if !errors.Is(err, identity.ErrUnavailable) || !f.exists(ref.Key) {
		t.Fatal("accepted late completion", err)
	}
	j, _, _, err := f.s.InspectJob(f.s.Begin(f.ctx), ref.Key)
	f.ok(err)
	if j != nil || f.exists(ref.Key) {
		t.Fatal("expired job not retired")
	}
	full := identity.Job{Generation: math.MaxUint64}
	if full.Reschedule(f.now) == nil || full.Generation != math.MaxUint64 {
		t.Fatal("generation wrapped")
	}
}

func TestEventFanoutBoundAndStaleCompletion(t *testing.T) {
	f := newLifecycle(t)
	r := &receiver{routes: map[string]identity.EventRoute{}}
	f.s.Events = r
	tx := f.s.Begin(f.ctx)
	for i := range 23 {
		id := fmt.Sprintf("client-%02d", i)
		uri := "https://rp.example/" + id
		r.routes[id] = identity.EventRoute{EventsURI: uri}
		f.ok(tx.Subscribe("deleted", id, "subject", uri, ""))
	}
	f.ok(tx.AccountEvent("deleted", "account.deleted"))
	f.ok(tx.Commit())
	_, initial := f.inspectJob(f.jobKeys("event")[0])
	f.ok(f.s.RunJob(f.ctx, initial, nil))
	if len(f.jobKeys("event")) != 21 || len(r.received) != 0 {
		t.Fatal("fan-out exceeded 20 children")
	}
	f.ok(f.s.RunJob(f.ctx, initial, nil)) // Old parent cannot repeat the split.
	_, second := f.inspectJob(initial.Key)
	if second.Generation != 2 {
		t.Fatal(second)
	}
	f.ok(f.s.RunJob(f.ctx, second, nil))
	if len(f.jobKeys("event")) != 23 {
		t.Fatal("remaining children missing")
	}
	_, last := f.inspectJob(initial.Key)
	f.s.Events = &racingReceiver{receiver: r, run: func() {
		f.now = f.now.Add(f.s.RetryInterval)
		tx := f.s.Begin(f.ctx)
		job, _, save, err := f.s.InspectJob(tx, last.Key)
		f.ok(err)
		f.ok(job.Reschedule(f.now))
		f.ok(save(f.now))
		f.ok(tx.Commit())
		_, retry := f.inspectJob(last.Key)
		r.failed = true
		f.s.Events = r
		f.ok(f.s.RunJob(f.ctx, retry, nil))
	}}
	f.ok(f.s.RunJob(f.ctx, last, nil))
	_, newer := f.inspectJob(last.Key)
	if len(r.received) != 2 || r.received[0].ID != r.received[1].ID || r.received[0].Lease == r.received[1].Lease || newer.Generation != last.Generation+2 {
		t.Fatal("stale completion lost a retry or changed the event identifier")
	}
}

type racingReceiver struct {
	*receiver
	run func()
}

func (r *racingReceiver) Deliver(ctx context.Context, n identity.Notice, uri string) error {
	err := r.receiver.Deliver(ctx, n, uri)
	r.run()
	return err
}

func TestJobReconciliationFencesHistoryAndPreservesPurge(t *testing.T) {
	f := newLifecycle(t)
	if f.s.ReconcileJobs(f.ctx) == nil {
		t.Fatal("serving replica reconciled the queue")
	}
	db := teststore.New()
	init := f.service(db, "current", f.s.PrivacyKey)
	f.ok(init.BeginBootstrap(f.ctx, ""))
	tx := init.Begin(f.ctx)
	mail := identity.Key("mail", "pending")
	expired := identity.Key("mail", "expired")
	purge := identity.Key("purge", "deleted")
	terms := identity.Key("termspurge", "deleted")
	when := f.now.Add(time.Minute)
	job := identity.Job{Generation: 1, JobHistory: init.History, DueAt: when}
	type delivery struct {
		identity.Job
		identity.Message
	}
	f.ok(tx.Create(mail, delivery{job, identity.Message{Account: "owner", History: init.History, Deadline: when.Add(time.Hour)}}, when))
	job.DueAt = f.now
	f.ok(tx.Create(expired, delivery{job, identity.Message{Account: "owner", History: init.History, Deadline: f.now}}, f.now))
	type cleanup struct {
		identity.Job
		Account, Cursor, Version string
	}
	f.ok(tx.Create(purge, cleanup{job, "deleted", "kept", ""}, f.now))
	f.ok(tx.Create(terms, cleanup{job, "deleted", "", "term-1"}, f.now))
	f.ok(tx.Create(identity.AccountRef("deleted"), identity.Account{ID: "deleted", Status: "active"}, time.Time{}))
	f.ok(tx.Commit())
	if init.ReconcileJobs(f.ctx) == nil {
		t.Fatal("purge accepted a live account")
	}
	tx = init.Begin(f.ctx)
	_, err := tx.Get(identity.AccountRef("deleted"), nil)
	f.ok(err)
	f.ok(tx.Put(identity.AccountRef("deleted"), identity.Account{ID: "deleted"}, time.Time{}))
	f.ok(tx.Commit())
	f.ok(init.ReconcileJobs(f.ctx))
	first, err := db.Get(f.ctx, mail)
	f.ok(err)
	f.ok(init.ReconcileJobs(f.ctx))
	second, err := db.Get(f.ctx, mail)
	f.ok(err)
	if first.Version.IsZero() || !first.Version.Equal(second.Version) {
		t.Fatal("reconciliation rewrote a current job")
	}
	var out identity.Job
	_, err = init.Begin(f.ctx).Get(mail, &out)
	f.ok(err)
	if out.Generation != 1 || !out.DueAt.Equal(when) || out.JobHistory != "current" {
		t.Fatal(out)
	}
	restored := f.service(db, "new", f.s.PrivacyKey)
	f.ok(restored.BeginBootstrap(f.ctx, "current"))
	f.ok(restored.ReconcileJobs(f.ctx))
	for _, key := range []string{mail, expired} {
		if ok, err := restored.Begin(f.ctx).Get(key, nil); err != nil || ok {
			t.Fatal("prior notification survived restore", err)
		}
	}
	for _, key := range []string{purge, terms} {
		var row struct {
			identity.Job
			Cursor, Version string
		}
		ok, err := restored.Begin(f.ctx).Get(key, &row)
		if err != nil || !ok || row.JobHistory != "new" || key == purge && row.Cursor != "kept" || key == terms && row.Version != "term-1" {
			t.Fatal("missed purge progress", key, row, err)
		}
	}
}

func TestReconcileRejectsUnversionedJob(t *testing.T) {
	f := newLifecycle(t)
	db := teststore.New()
	init := f.service(db, "current", f.s.PrivacyKey)
	f.ok(init.BeginBootstrap(f.ctx, ""))
	tx := init.Begin(f.ctx)
	key := identity.Key("mail", "unversioned")
	f.ok(tx.Create(key, identity.Message{Account: "owner", History: init.History, Deadline: f.now.Add(time.Hour)}, f.now))
	f.ok(tx.Commit())
	before, err := db.Get(f.ctx, key)
	f.ok(err)
	if !errors.Is(init.ReconcileJobs(f.ctx), identity.ErrUnavailable) {
		t.Fatal("accepted a job without a current outbox binding")
	}
	after, err := db.Get(f.ctx, key)
	f.ok(err)
	if !before.Version.Equal(after.Version) {
		t.Fatal("rewrote an unsupported job")
	}
}
