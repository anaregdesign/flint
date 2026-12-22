package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

type publishCommand func(identity.Command) (string, error)

func (p publishCommand) PublishCommand(_ context.Context, c identity.Command) (string, error) {
	return p(c)
}

func TestCommandAdmission(t *testing.T) {
	for _, purpose := range []string{"signup", "recovery"} {
		f := newLifecycle(t)
		worker := *f.s
		db := &observedStore{Store: f.s.Store.(*teststore.Store)}
		f.s.Store = db
		var jobs []identity.Command
		f.s.Commands = publishCommand(func(c identity.Command) (string, error) { jobs = append(jobs, c); return "published", nil })
		ctx, r := f.s.WithRequest(f.ctx, "public", "request")
		f.ok(f.s.Limit(ctx, purpose, "ip"))
		if err := f.s.RequestLink(ctx, purpose, address, "", ""); !errors.Is(err, identity.ErrAccepted) {
			t.Fatal(err)
		}
		f.ok(f.s.FinishRequest(ctx))
		if len(jobs) != 1 || db.writes != 0 || r.Status != "accepted" || jobs[0].Route() != "mail.auth" || len(jobs[0].Charges) != 3 {
			t.Fatal("admission wrote outside the broker")
		}
		c := jobs[0]
		d := effectDelivery(1, 0)
		if _, ack, err := worker.RunCommand(f.ctx, c, d, f); err != nil || !ack {
			t.Fatal("worker", err)
		}
		if _, ack, err := worker.RunCommand(f.ctx, c, d, f); err != nil || !ack {
			t.Fatal("lost ACK", err)
		}
		if len(f.mail) != len(c.Effects) || (purpose == "signup") != (len(f.mail) == 1) {
			t.Fatal("unexpected external calls")
		}
		for _, x := range c.Effects {
			if f.exists(x.Key) {
				t.Fatal("durable Outbox")
			}
		}
		var observed identity.Operation
		ok, err := worker.Begin(f.ctx).Get(c.ID, &observed)
		if err != nil || !ok || observed.Status() != "completed" {
			t.Fatal("missing completion")
		}
		if _, ack, err := worker.RunCommand(f.ctx, c, effectDelivery(2, 3), f); err == nil || ack {
			t.Fatal("rollback")
		}
		changed := c
		changed.Deadline = changed.Deadline.Add(-time.Second)
		if _, ack, err := worker.RunCommand(f.ctx, changed, d, f); err == nil || ack {
			t.Fatal("changed intent")
		}
		d.PublicationID = "different"
		if _, ack, err := worker.RunCommand(f.ctx, c, d, f); err == nil || ack {
			t.Fatal("publication mismatch")
		}
	}
}

func TestCommandSuspendWithoutSubscribers(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	worker := *f.s
	db := &observedStore{Store: f.s.Store.(*teststore.Store)}
	f.s.Store = db
	var c identity.Command
	f.s.Commands = publishCommand(func(job identity.Command) (string, error) { c = job; return "", identity.ErrUnknown })
	ctx, r := f.s.WithRequest(f.ctx, "operator", "suspension")
	_, err := f.s.Operator(ctx, identity.OperatorRequest{Action: "suspend", Account: id})
	if !errors.Is(err, identity.ErrUnknown) || r.Status != "unknown" || c.ID == "" || len(c.Effects) != 0 {
		t.Fatal("unexpected admission", err)
	}
	if err := f.s.AuditFailure(ctx, "operator", id, "suspend", "unknown"); err == nil || db.writes != 0 {
		t.Fatal("failure audit became a second write")
	}
	account := func() identity.Account {
		var a identity.Account
		ok, err := worker.Begin(f.ctx).Get(identity.AccountRef(id), &a)
		if !ok || err != nil {
			t.Fatal(err)
		}
		return a
	}
	before := account()
	if before.Status != "active" {
		t.Fatal("effective at Publish")
	}
	if _, ack, err := worker.RunCommand(f.ctx, c, effectDelivery(1, 1), f); err == nil || ack || f.exists(c.ID) {
		t.Fatal("restored without progress")
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, ack, err := worker.RunCommand(f.ctx, c, effectDelivery(uint32(i+1), 0), f); err != nil || !ack {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if a := account(); a.Status != "suspended" || a.Epoch != before.Epoch+1 {
		t.Fatal("suspension was lost or applied twice")
	}
}

func TestCommandExpiryAndStaleGuards(t *testing.T) {
	for _, mode := range []string{"deadline", "conflict", "unknown"} {
		f := newLifecycle(t)
		c := f.commandWithEffects()
		c.Changes = append(c.Changes, identity.Change{Kind: "put", Key: "test", Data: []byte("true")})
		switch mode {
		case "deadline":
			f.now = c.Deadline
		case "conflict":
			tx := f.s.Begin(f.ctx)
			f.ok(tx.Create("test", false, time.Time{}))
			f.ok(tx.Commit())
		case "unknown":
			base := f.s.Store
			f.s.Store = &uncertain{Store: base, mode: "lost"}
			f.refusedEffect(c, effectDelivery(1, 0), f)
			f.s.Store = base
			if f.exists(c.ID) {
				t.Fatal("fabricated decision")
			}
			f.runEffect(c, effectDelivery(2, 0), f, 0, true)
			continue
		}
		f.refusedEffect(c, effectDelivery(1, 0), f)
		f.now = c.Issued
		f.refusedEffect(c, effectDelivery(2, 0), f)
		r, err := f.s.Store.Get(f.ctx, c.ID)
		var op identity.Operation
		if err != nil || json.Unmarshal(r.Data, &op) != nil || op.Status() != "rejected" {
			t.Fatal("missing terminal rejection")
		}
	}
}

func TestCommandSuspendedBeforeReply(t *testing.T) {
	for _, suspend := range []bool{false, true} {
		f := newLifecycle(t)
		id := f.signup(address, "key")
		challenge := f.begin("login", "", "", "")
		worker := *f.s
		f.s.LoginAlerts = true
		f.s.Commands = publishCommand(func(c identity.Command) (string, error) {
			if _, ack, err := worker.RunCommand(f.ctx, c, effectDelivery(1, 0), f); err != nil || !ack {
				t.Fatal(err)
			}
			if suspend {
				_, err := worker.Operator(f.ctx, identity.OperatorRequest{Action: "suspend", Account: id})
				f.ok(err)
			}
			return "published", nil
		})
		ctx, _ := f.s.WithRequest(f.ctx, "login", "key")
		payload, _ := json.Marshal(assertion{id, "key"})
		out, err := f.s.FinishPasskey(ctx, "", challenge, payload, nil)
		if (out.Session == "") != suspend || (err != nil) != suspend {
			t.Fatalf("disclosure suspend=%t err=%v", suspend, err)
		}
	}
}

func TestCommandFormatFence(t *testing.T) {
	f := newLifecycle(t)
	peer := f.service(f.s.Store, f.s.History, f.s.PrivacyKey)
	peer.CommandMode = true
	if peer.OpenReplica(f.ctx) == nil || peer.BeginBootstrap(f.ctx, "") == nil {
		t.Fatal("old deployment accepted")
	}
	next := f.service(teststore.New(), "clean", f.s.PrivacyKey)
	next.CommandMode = true
	f.ok(bootstrap(f.ctx, next, ""))
	old := f.service(next.Store, next.History, next.PrivacyKey)
	if old.OpenReplica(f.ctx) == nil || old.BeginBootstrap(f.ctx, "") == nil {
		t.Fatal("legacy writer crossed cutover")
	}
	if err := next.RequestLink(f.ctx, "signup", address, "", ""); err == nil {
		t.Fatal("unbound admission")
	}
}

func TestCommandRevokeAll(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	proof := f.proof(sid, id, "primary")
	f.now = f.now.Add(time.Second)
	worker := *f.s
	f.s.Commands = publishCommand(func(c identity.Command) (string, error) {
		f.runEffect(c, effectDelivery(1, 0), f, 0, true)
		return "published", nil
	})
	ctx, r := f.s.WithRequest(f.ctx, "actor", "logout")
	f.ok(f.s.ChangeSecurity(ctx, sid, identity.SecurityChange{Action: "revoke-all", Proof: proof}))
	if r.Status != "completed" {
		t.Fatal(r.Status)
	}
	_, _, err := worker.Session(worker.Begin(f.ctx), sid)
	if !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatal("prior session still usable", err)
	}
}
