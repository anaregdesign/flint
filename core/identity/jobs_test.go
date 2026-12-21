package identity_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

type deliveryFunc func(context.Context, identity.Message) error

func (fn deliveryFunc) Send(ctx context.Context, msg identity.Message) error {
	return fn(ctx, msg)
}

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
	return f.admit(keys[0])
}

func (f *lifecycle) admit(key string) identity.JobRef {
	f.t.Helper()
	ref, err := teststore.Admit(f.ctx, f.s, key)
	f.ok(err)
	if ref.Key != key || ref.PublicationID == "" {
		f.t.Fatal("missing publication")
	}
	return ref
}

func (f *lifecycle) failMail() []identity.JobRef {
	f.t.Helper()
	var refs []identity.JobRef
	for _, k := range f.jobKeys("mail") {
		ref := f.admit(k)
		if err := f.s.RunJob(f.ctx, ref, deliveryFunc(func(context.Context, identity.Message) error { return identity.ErrUnavailable })); !errors.Is(err, identity.ErrUnavailable) {
			f.t.Fatal("temporary failure acknowledged", err)
		}
		ref.DeliveryID = identity.Random()
		ref.Attempt++
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		f.t.Fatal("expected pending mail")
	}
	return refs
}

func TestSamePublicationRetryAndBusyClaim(t *testing.T) {
	f := newLifecycle(t)
	f.now = f.now.Add(123 * time.Nanosecond)
	ref := f.pendingMail()
	if ref.Step != 0 || !ref.AuthMail || ref.History != f.s.History || !ref.DueAt.Equal(f.now) {
		t.Fatal("bad binding")
	}
	old := ref
	old.History = "foreign"
	f.ok(f.s.RunJob(f.ctx, old, f))
	for _, mutate := range []func(*identity.JobRef){
		func(r *identity.JobRef) { r.Key = "deployment" },
		func(r *identity.JobRef) { r.Step++ },
		func(r *identity.JobRef) { r.DueAt = f.now.Add(time.Hour) },
		func(r *identity.JobRef) { r.Deadline = r.Deadline.Add(time.Second) },
		func(r *identity.JobRef) { r.PublicationID = "foreign" },
		func(r *identity.JobRef) { r.DeliveryID = "" },
		func(r *identity.JobRef) { r.Attempt = 0 },
		func(r *identity.JobRef) { r.Attempt = 33 },
		func(r *identity.JobRef) { r.AuthMail = false },
	} {
		bad := ref
		mutate(&bad)
		if err := f.s.RunJob(f.ctx, bad, f); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid ref: %v", err)
		}
	}
	short, cancel := context.WithTimeout(f.ctx, 4*time.Second)
	defer cancel()
	if err := f.s.RunJob(short, ref, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("short budget: %v", err)
	}
	release := ref.DueAt
	ref.DueAt = ref.DueAt.Truncate(time.Millisecond).Add(time.Millisecond)
	ref.Deadline = ref.Deadline.Truncate(time.Millisecond)
	f.now = ref.DueAt
	err := f.s.RunJob(f.ctx, ref, deliveryFunc(func(ctx context.Context, _ identity.Message) error {
		live, _ := f.inspectJob(ref.Key)
		if live.Claim == nil || live.Claim.DeliveryID != ref.DeliveryID || !live.Claim.Until.Equal(f.now.Add(30*time.Second)) {
			t.Fatal("missing live claim")
		}
		if until, ok := ctx.Deadline(); !ok || time.Until(until) > 30*time.Second {
			t.Fatal("missing send deadline")
		}
		if err := f.s.RunJob(f.ctx, ref, f); !errors.Is(err, identity.ErrUnavailable) {
			t.Fatal("busy claim acknowledged", err)
		}
		f.now = f.now.Add(2 * time.Second)
		return errors.New("temporary")
	}))
	if !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("temporary failure acknowledged", err)
	}
	obs, err := f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || obs.OK || !obs.At.Equal(f.now) {
		t.Fatal(obs)
	}
	next, _ := f.inspectJob(ref.Key)
	if next.Claim != nil || next.PublishState != identity.PublishAccepted || next.Publication != ref.PublicationID || !next.DueAt.Equal(release) || next.Step != ref.Step {
		t.Fatal("failure changed publication")
	}
	f.sweep()
	if len(f.mail) != 0 {
		t.Fatal("Flint scheduled a local retry")
	}
	if err := f.s.RunJob(f.ctx, ref, f); !errors.Is(err, identity.ErrUnavailable) || len(f.mail) != 0 {
		t.Fatal("replayed a released attempt", err)
	}
	ref.DeliveryID = identity.Random()
	ref.Attempt++
	f.ok(f.s.RunJob(f.ctx, ref, f))
	f.ok(f.s.RunJob(f.ctx, ref, f))
	if len(f.mail) != 1 || f.exists(ref.Key) {
		t.Fatal("completion did not release payload exactly once")
	}
	obs, err = f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || !obs.OK {
		t.Fatal(obs)
	}
}

func TestRecipientRejected(t *testing.T) {
	f := newLifecycle(t)
	ref := f.pendingMail()
	f.ok(f.s.RunJob(f.ctx, ref, deliveryFunc(func(context.Context, identity.Message) error {
		return fmt.Errorf("rcpt: %w", identity.ErrRejectedDelivery)
	})))
	obs, err := f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || obs.OK || f.exists(ref.Key) {
		t.Fatal("terminal rejection not committed")
	}
	f.ok(f.s.RunJob(f.ctx, ref, f))
	if len(f.mail) != 0 {
		t.Fatal("redelivered permanent rejection")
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
		if !job.Claim.Until.Equal(ref.Deadline) {
			t.Fatal(job)
		}
		f.now = job.Claim.Until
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
	initial := f.admit(f.jobKeys("event")[0])
	f.ok(f.s.RunJob(f.ctx, initial, nil))
	if len(f.jobKeys("event")) != 21 || len(r.received) != 0 {
		t.Fatal("fan-out exceeded 20 children")
	}
	f.ok(f.s.RunJob(f.ctx, initial, nil))
	second := f.admit(initial.Key)
	if second.Step != 1 {
		t.Fatal(second)
	}
	f.ok(f.s.RunJob(f.ctx, second, nil))
	if len(f.jobKeys("event")) != 23 {
		t.Fatal("remaining children missing")
	}
	last := f.admit(initial.Key)
	f.s.Events = &racingReceiver{receiver: r, run: func() {
		f.now = f.now.Add(30 * time.Second)
		retry := last
		retry.DeliveryID = identity.Random()
		retry.Attempt++
		r.failed = true
		f.s.Events = r
		if err := f.s.RunJob(f.ctx, retry, nil); !errors.Is(err, identity.ErrUnavailable) {
			t.Fatal("failure acknowledged", err)
		}
	}}
	if err := f.s.RunJob(f.ctx, last, nil); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("stale completion acknowledged", err)
	}
	newer, _ := f.inspectJob(last.Key)
	if len(r.received) != 2 || r.received[0].ID != r.received[1].ID ||
		r.received[0].Claim.DeliveryID == r.received[1].Claim.DeliveryID || newer.Step != last.Step ||
		newer.Publication != last.PublicationID || newer.Claim != nil {
		t.Fatal("stale result changed a retry or event identity")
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

type beforeSMTPRead struct {
	identity.Store
	run func()
}

func (db *beforeSMTPRead) Get(ctx context.Context, key string) (identity.Record, error) {
	if key == "smtp-observation" && db.run != nil {
		run := db.run
		db.run = nil
		run()
	}
	return db.Store.Get(ctx, key)
}

func TestNewerSMTPObservationSurvivesEarlierRejection(t *testing.T) {
	f := newLifecycle(t)
	first := f.pendingMail()
	f.ok(f.s.RequestLink(f.ctx, "signup", "second@example.test", "", ""))
	var second identity.JobRef
	for _, key := range f.jobKeys("mail") {
		if key != first.Key {
			second = f.admit(key)
		}
	}
	if second.Key == "" {
		t.Fatal("missing second notification")
	}
	// The rejection completes first. A concurrent success saves its newer
	// observation before the rejected job reads shared SMTP health.
	f.ok(f.s.RunJob(f.ctx, first, deliveryFunc(func(context.Context, identity.Message) error {
		f.s.Store = &beforeSMTPRead{Store: f.s.Store, run: func() {
			f.now = f.now.Add(time.Second)
			f.ok(f.s.RunJob(f.ctx, second, f))
		}}
		return identity.ErrRejectedDelivery
	})))
	if f.exists(first.Key) || f.exists(second.Key) || len(f.mail) != 1 {
		t.Fatal("expected both terminal decisions to commit once")
	}
	obs, err := f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if obs == nil || !obs.OK || !obs.At.Equal(f.now) {
		t.Fatal("older rejection replaced newer SMTP health")
	}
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
	job := identity.Job{JobHistory: init.History, DueAt: when}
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
	accepted := job
	accepted.Step, accepted.FirstPublish = 2, f.now
	accepted.PublishState, accepted.Publication = identity.PublishAccepted, "prior"
	f.ok(tx.Create(purge, cleanup{accepted, "deleted", "kept", ""}, time.Time{}))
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
	if out.Step != 0 || !out.DueAt.Equal(when) || out.JobHistory != "current" {
		t.Fatal(out)
	}
	f.now = f.now.Add(time.Second)
	due, _, err := db.DuePage(f.ctx, f.now, "", 100)
	f.ok(err)
	if slices.Contains(due, purge) || !slices.Contains(due, terms) {
		t.Fatal("expected only pending deletion work in the old due index")
	}
	restored := f.service(db, "new", f.s.PrivacyKey)
	f.ok(restored.BeginBootstrap(f.ctx, "current"))
	f.ok(restored.ReconcileJobs(f.ctx))
	due, _, err = db.DuePage(f.ctx, f.now.Add(time.Millisecond), "", 100)
	f.ok(err)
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
		if !slices.Contains(due, key) || !row.DueAt.Equal(f.now) || row.Step != 0 ||
			row.PublishState != identity.PublishPending || !row.FirstPublish.IsZero() || row.Publication != "" {
			t.Fatal("restore did not reindex a fresh publication", key, row)
		}
	}
}

func TestReconcileRejectsUnversionedJob(t *testing.T) {
	for _, name := range []string{"unversioned", "previous"} {
		t.Run(name, func(t *testing.T) {
			f := newLifecycle(t)
			db := teststore.New()
			init := f.service(db, "current", f.s.PrivacyKey)
			f.ok(init.BeginBootstrap(f.ctx, ""))
			tx := init.Begin(f.ctx)
			key := identity.Key("mail", name)
			payload := map[string]any{"Account": "owner", "History": init.History, "Deadline": f.now.Add(time.Hour)}
			if name == "previous" {
				// The old JobHistory field cannot establish the new OutboxHistory binding.
				payload["JobHistory"], payload["Generation"], payload["DueAt"] = init.History, 1, f.now
			}
			f.ok(tx.Create(key, payload, f.now))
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
		})
	}
}
