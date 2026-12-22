package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func (f *lifecycle) effectJob() identity.Job {
	return identity.Job{JobHistory: f.s.History, DueAt: f.now}
}

func (f *lifecycle) effectChange(key string, payload any) identity.Change {
	body, err := json.Marshal(payload)
	f.ok(err)
	return identity.Change{Key: key, Kind: "put", Data: body, Expires: f.now}
}

func (f *lifecycle) commandWithEffects(xs ...identity.Change) identity.Command {
	r, err := f.s.Store.Get(f.ctx, "deployment")
	f.ok(err)
	return identity.Command{
		ID: identity.Key("operation", identity.Random()), Issuer: f.s.Issuer, History: f.s.History,
		Issued: f.now, Deadline: f.now.Add(time.Minute), Effects: xs,
		Changes: []identity.Change{{Key: "deployment", Kind: "check", Version: r.Version}},
	}
}

func effectDelivery(attempt uint32, progress uint64) identity.CommandDelivery {
	return identity.CommandDelivery{PublicationID: "published", DeliveryID: fmt.Sprint(attempt), DeliveryPosition: identity.DeliveryPosition{Attempt: attempt}, Progress: progress}
}

func (f *lifecycle) runEffect(c identity.Command, d identity.CommandDelivery, sender identity.Sender, checkpoint uint64, complete bool) {
	f.t.Helper()
	got, ok, err := f.s.RunCommand(f.ctx, c, d, sender)
	if err != nil || checkpoint != got || complete != ok {
		f.t.Fatalf("unexpected response for %v: progress=%d complete=%t err=%v", d, got, ok, err)
	}
}

func (f *lifecycle) refusedEffect(c identity.Command, d identity.CommandDelivery, sender identity.Sender) {
	f.t.Helper()
	if progress, ok, err := f.s.RunCommand(f.ctx, c, d, sender); err == nil || ok || progress != 0 {
		f.t.Fatalf("unexpected success: progress=%d complete=%t err=%v", progress, ok, err)
	}
}

func (f *lifecycle) loginNotice(id string) identity.Change {
	return f.effectChange(identity.Key("mail", identity.Random()), struct {
		identity.Job
		identity.Message
	}{f.effectJob(), identity.Message{Account: id, Address: address, Purpose: "login", History: f.s.History, Deadline: f.now.Add(time.Hour)}})
}

func TestEffectClaimReplay(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	c := f.commandWithEffects(f.loginNotice(id))
	calls := 0
	fail := deliveryFunc(func(ctx context.Context, m identity.Message) error {
		calls++
		if m.Transport == nil || m.Address != address || m.Purpose != "login" {
			t.Fatal("bad SMTP envelope")
		}
		// A concurrent later Push cannot take over a live claim.
		f.refusedEffect(c, effectDelivery(34, 0), f)
		return identity.ErrRejectedDelivery
	})
	first := effectDelivery(33, 0)
	f.refusedEffect(c, first, fail)
	f.refusedEffect(c, first, fail)
	if calls != 1 || f.exists(c.Effects[0].Key) {
		t.Fatal("claim was replayed or effect persisted as an Outbox row")
	}
	observation, err := f.s.SMTPObservation(f.s.Begin(f.ctx))
	f.ok(err)
	if observation == nil || observation.OK {
		t.Fatal("SMTP rejection incorrectly confirmed")
	}
	// A redrive is newer even when its attempt number is smaller.
	d := effectDelivery(1, 0)
	d.Cycle = 1
	d.DeliveryID = "redrive"
	f.now = f.now.Add(2 * time.Minute) // the first-apply deadline no longer applies
	sent := len(f.mail)
	f.runEffect(c, d, f, 1, true)
	f.runEffect(c, d, f, 1, true)
	if len(f.mail) != sent+1 {
		t.Fatal("replayed confirmation sent mail")
	}
	d.Progress = 2
	f.refusedEffect(c, d, f)
}

func TestEffectExpiredClaimAndLateSuccess(t *testing.T) {
	f := newLifecycle(t)
	c := f.commandWithEffects(f.loginNotice(f.signup(address, "key")))
	before := len(f.mail)
	f.refusedEffect(c, effectDelivery(1, 0), deliveryFunc(func(context.Context, identity.Message) error {
		f.now = f.now.Add(30 * time.Second)
		f.runEffect(c, effectDelivery(2, 0), f, 1, true)
		return nil // success arrived after takeover
	}))
	f.runEffect(c, effectDelivery(3, 0), f, 1, true)
	if len(f.mail) != before+1 {
		t.Fatal("late completion affected takeover")
	}
}

type lostConfirmation struct {
	identity.Store
	lose bool
}

func (db *lostConfirmation) Apply(ctx context.Context, xs []identity.Change) error {
	if err := db.Store.Apply(ctx, xs); err != nil {
		return err
	}
	for _, x := range xs {
		if x.Key == "smtp-observation" && x.Kind == "put" {
			db.lose = true
			return identity.ErrUnknown
		}
	}
	return nil
}

func (db *lostConfirmation) Get(ctx context.Context, k string) (identity.Record, error) {
	if db.lose && strings.HasPrefix(k, "receipt-") {
		return identity.Record{}, identity.ErrUnavailable
	}
	return db.Store.Get(ctx, k)
}

func TestEffectUncertainCompletion(t *testing.T) {
	f := newLifecycle(t)
	c := f.commandWithEffects(f.loginNotice(f.signup(address, "key")))
	before := len(f.mail)
	original := f.s.Store
	f.s.Store = &lostConfirmation{Store: original}
	if _, ok, err := f.s.RunCommand(f.ctx, c, effectDelivery(1, 0), f); ok || !errors.Is(err, identity.ErrUnknown) {
		t.Fatal("acknowledged uncertain completion", err)
	}
	f.s = f.service(original, f.s.History, f.s.PrivacyKey)
	f.ok(f.s.OpenReplica(f.ctx))
	f.runEffect(c, effectDelivery(2, 0), f, 1, true)
	if len(f.mail) != before+1 {
		t.Fatal("replayed confirmed mail after restart")
	}
}

func TestEffectDuplicateAndSubstitutedIntent(t *testing.T) {
	f := newLifecycle(t)
	m := f.loginNotice(f.signup(address, "key"))
	other := m
	other.Key = identity.Key("mail", identity.Random())
	duplicate := f.commandWithEffects(m, other)
	f.refusedEffect(duplicate, effectDelivery(1, 0), f)
	if f.exists(duplicate.ID) {
		t.Fatal("applied an invalid effect set")
	}
	c := f.commandWithEffects(m)
	f.refusedEffect(c, effectDelivery(1, 1), f)
	if f.exists(c.ID) {
		t.Fatal("overwrote missing checkpoint")
	}
	f.refusedEffect(c, effectDelivery(1, 0), nil)
	changed := c
	changed.Effects = []identity.Change{other}
	f.refusedEffect(changed, effectDelivery(2, 0), f)
	d := effectDelivery(2, 0)
	d.PublicationID = "other"
	f.refusedEffect(c, d, f)
	f.runEffect(c, effectDelivery(2, 0), f, 1, true)
}

type partialReceiver struct {
	receiver
	blocked string
}

func (r *partialReceiver) Deliver(ctx context.Context, n identity.Notice, uri string) error {
	if err := r.receiver.Deliver(ctx, n, uri); err != nil {
		return err
	}
	if uri == r.blocked {
		return identity.ErrUnavailable
	}
	return nil
}

func TestEffectRecipientIsolationAndContinue(t *testing.T) {
	f := newLifecycle(t)
	r := &partialReceiver{blocked: "https://a.example/event"}
	r.routes = map[string]identity.EventRoute{
		"a": {EventsURI: r.blocked},
		"b": {EventsURI: "https://b.example/event", BackchannelLogoutURI: "https://b.example/logout"},
	}
	f.s.Events = r
	tx := f.s.Begin(f.ctx)
	for client, route := range r.routes {
		f.ok(tx.Subscribe("acct", client, "subject", route.EventsURI, route.BackchannelLogoutURI))
	}
	f.ok(tx.AccountEvent("acct", "account.suspended"))
	f.ok(tx.Commit())
	// Reuse the identity service's real, frozen recipient encoding.
	k := f.jobKeys("event")[0]
	record, err := f.s.Store.Get(f.ctx, k)
	f.ok(err)
	c := f.commandWithEffects(identity.Change{Key: k, Kind: "put", Data: record.Data, Expires: record.Expires})
	f.runEffect(c, effectDelivery(1, 0), nil, 1, false)
	if len(r.received) != 2 || r.received[1].Logout {
		t.Fatal("healthy recipient blocked", r.received)
	}
	f.runEffect(c, effectDelivery(2, 0), nil, 1, false) // lost Continue
	if len(r.received) != 2 {
		t.Fatal("lost reply caused duplicate external call")
	}
	f.runEffect(c, effectDelivery(3, 1), nil, 2, false)
	if len(r.received) != 3 || !r.received[2].Logout || r.received[2].ID == r.received[1].ID {
		t.Fatal("logout conflated with event")
	}
	r.routes["a"] = identity.EventRoute{EventsURI: "https://wrong.example"}
	f.refusedEffect(c, effectDelivery(4, 2), nil)
	if len(r.received) != 3 {
		t.Fatal("changed destination called")
	}
	r.routes["a"] = identity.EventRoute{EventsURI: r.blocked}
	r.blocked = ""
	f.runEffect(c, effectDelivery(5, 2), nil, 3, true)
	if len(r.received) != 4 || r.received[3].ID != r.received[0].ID {
		t.Fatal("unstable RP jti")
	}
}

func TestEffectTombstonePages(t *testing.T) {
	f := newLifecycle(t)
	const id = "former"
	ids := make([]string, 21)
	previous := ""
	for i := range ids {
		ids[i] = fmt.Sprintf("c%02d", i)
		tx := f.s.Begin(f.ctx)
		f.ok(tx.Create(identity.Key("consent", id, ids[i]), true, time.Time{}))
		f.ok(tx.Create(identity.Key("decision", id, ids[i]), identity.Acceptance{Version: ids[i], Previous: previous}, time.Time{}))
		previous = ids[i]
		f.ok(tx.Commit())
	}
	f.s.ClientIDsTx = func(*identity.Tx) ([]string, error) { return ids, nil }
	c := f.commandWithEffects(
		f.effectChange(identity.Key("purge", id), struct {
			identity.Job
			Account string
		}{f.effectJob(), id}),
		f.effectChange(identity.Key("termspurge", id), struct {
			identity.Job
			Account, Version string
		}{f.effectJob(), id, previous}),
	)
	f.refusedEffect(c, effectDelivery(1, 0), nil)
	if !f.exists(identity.Key("consent", id, ids[0])) {
		t.Fatal("purged without tombstone")
	}
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create(identity.AccountRef(id), identity.Account{ID: id}, time.Time{}))
	f.ok(tx.Commit())
	f.runEffect(c, effectDelivery(2, 0), nil, 1, false)
	f.runEffect(c, effectDelivery(3, 1), nil, 2, false)
	if !f.exists(identity.Key("consent", id, ids[20])) || !f.exists(identity.Key("decision", id, ids[0])) {
		t.Fatal("page exceeded 20 records")
	}
	f.runEffect(c, effectDelivery(4, 2), nil, 3, false)
	f.runEffect(c, effectDelivery(5, 3), nil, 4, true)
	for _, client := range ids {
		if f.exists(identity.Key("consent", id, client)) || f.exists(identity.Key("decision", id, client)) {
			t.Fatal("missed cleanup", client)
		}
	}
}
