package identity_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

type receiver struct {
	routes   map[string]identity.EventRoute
	received []identity.Notice
	failed   bool
}

func (r *receiver) EventRoutes(*identity.Tx) (map[string]identity.EventRoute, error) {
	return r.routes, nil
}
func (r *receiver) Deliver(_ context.Context, n identity.Notice, uri string) error {
	if uri == "" {
		return identity.ErrInvalid
	}
	r.received = append(r.received, n)
	if r.failed {
		return identity.ErrUnavailable
	}
	return nil
}

func TestLifecycleOutbox(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	r := &receiver{routes: map[string]identity.EventRoute{"blog": {EventsURI: "https://app.example/events", BackchannelLogoutURI: "https://app.example/logout"}}, failed: true}
	f.s.Events = r
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Subscribe(id, "blog", "subject", r.routes["blog"].EventsURI, r.routes["blog"].BackchannelLogoutURI))
	f.ok(tx.Subscribe(id, "paused", "other", "https://other.example/event", ""))
	f.ok(tx.Commit())
	f.operator("suspend", id)
	f.sweep() // fan-out
	f.now = f.now.Add(time.Second)
	var retry identity.JobRef
	for _, key := range f.jobKeys("event") {
		tx := f.s.Begin(f.ctx)
		j, _, _, err := f.s.InspectJob(tx, key)
		f.ok(err)
		if j == nil {
			continue
		}
		retry = f.admit(key)
		if err := f.s.RunJob(f.ctx, retry, nil); !errors.Is(err, identity.ErrUnavailable) {
			t.Fatal("failed event acknowledged", err)
		}
	}
	if len(r.received) != 1 || !r.received[0].Logout {
		t.Fatal("expected first delivery to fail")
	}
	r.failed = false
	f.sweep()
	retry.DeliveryID = identity.Random()
	retry.Attempt++
	f.ok(f.s.RunJob(f.ctx, retry, nil))
	if len(r.received) != 3 || r.received[0].ID != r.received[2].ID || r.received[1].Logout || r.received[1].Kind != "account.suspended" {
		t.Fatal("missing event, retry or stable identifier")
	}
	for _, n := range r.received {
		if client, sub := n.Recipient(); client != "blog" || sub != "subject" {
			t.Fatal("wrong recipient")
		}
	}
	r.routes["blog"] = identity.EventRoute{EventsURI: "https://app.example/new"}
	f.operator("reinstate", id)
	f.sweep()
	f.sweep()
	if len(r.received) != 3 {
		t.Fatal("sent earlier subscription to replacement endpoint")
	}
	f.operator("delete", id)
	if f.exists(identity.Key("subscriptions", id)) {
		t.Fatal("subscription survived deletion")
	}
}

func TestDelegationAndOfflineComparison(t *testing.T) {
	f := newLifecycle(t)
	admin, sid := f.administrator()
	id := f.signup(address, "user")
	f.s.LoginAlerts = true
	old := f.login(id, "user")
	f.delivered("login")
	key := bytes.Repeat([]byte{42}, 32)
	before, err := identity.Checkpoint(f.ctx, f.s.Store, key)
	f.ok(err)
	for _, role := range []string{"support", "clients", "audit", "none"} {
		f.ok(f.execute(sid, f.proof(sid, admin, "primary"), identity.AdminCommand{Action: "set-staff", Account: id, ID: role}))
		if _, err := f.s.Self(f.ctx, old); err == nil {
			t.Fatal("old session survived role change")
		}
		old = f.login(id, "user")
		for _, scope := range []string{"support", "clients", "audit", ""} {
			_, err := f.s.AdminFor(f.s.Begin(f.ctx), old, scope)
			if (err == nil) != (role == scope) {
				t.Fatal(role, scope, err)
			}
		}
		if role != "none" {
			proof := f.proof(old, id, "user")
			actor, err := f.s.AdminFor(f.s.Begin(f.ctx), old, role)
			f.ok(err)
			if err = actor.AuthorizeChange(proof); (err == nil) != (role == "clients") {
				t.Fatal("unexpected delegated proof authority", role, err)
			}
			if !errors.Is(actor.Change(identity.AdminCommand{Action: "suspend", Account: admin}), identity.ErrForbidden) {
				t.Fatal("staff acquired account administration")
			}
		}
		user, err := f.s.Self(f.ctx, old)
		f.ok(err)
		if user.Admin || !user.RecoveryLocked {
			t.Fatal("unexpected elevated authority or email recovery")
		}
	}
	after, err := identity.Checkpoint(f.ctx, f.s.Store, key)
	f.ok(err)
	repeat, err := identity.Checkpoint(f.ctx, f.s.Store, key)
	f.ok(err)
	if before == after || after != repeat {
		t.Fatal("checkpoint failed to distinguish changes")
	}
}
