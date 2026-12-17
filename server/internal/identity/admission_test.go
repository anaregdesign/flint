package identity_test

import (
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestAdmissionLanesAndPause(t *testing.T) {
	f := newLifecycle(t)
	f.s.SendLimit, f.s.RecoveryReserve, f.s.SendCooldown = 3, 1, 30*time.Second
	id := f.signup(address, "passkey")
	// Both a registered and an unregistered address consume capacity.
	f.ok(f.s.RequestLink(f.ctx, "signup", "other@example.net", "", ""))
	if err := f.s.RequestLink(f.ctx, "signup", "third@example.net", "", ""); !errors.Is(err, identity.ErrLimited) {
		t.Fatal(err)
	}
	f.sweep()
	f.s.SignupPaused = true
	for _, email := range []string{address, "new@example.net"} {
		if err := f.s.RequestLink(f.ctx, "signup", email, "", ""); !errors.Is(err, identity.ErrSignupPaused) {
			t.Fatal(err)
		}
	}
	f.login(id, "passkey")
	f.request("recovery", address)
	if err := f.s.RequestLink(f.ctx, "recovery", "unused@example.net", "", ""); !errors.Is(err, identity.ErrLimited) {
		t.Fatal(err)
	}
	f.s.SignupPaused = false
	f.now = f.now.Add(time.Minute)
	f.ok(f.s.RequestLink(f.ctx, "recovery", "unused@example.net", "", ""))
	if err := f.s.RequestLink(f.ctx, "recovery", address, "", ""); !errors.Is(err, identity.ErrLimited) {
		t.Fatal("unknown address did not consume a slot")
	}
}

func TestCooldownSurvivesWindowAndDoesNotChargeDenial(t *testing.T) {
	f := newLifecycle(t)
	f.s.SendLimit, f.s.RecoveryReserve, f.s.SendCooldown = 3, 1, 65*time.Second
	send := func(email string) error { return f.s.RequestLink(f.ctx, "signup", email, "", "") }
	start := f.now
	f.ok(send("reader@EXAMPLE.NET"))
	if !errors.Is(send("reader@example.net"), identity.ErrLimited) {
		t.Fatal("domain normalization")
	}
	f.ok(send("another@example.net"))
	f.now = start.Add(time.Minute)
	f.sweep()
	if !errors.Is(send("reader@example.net"), identity.ErrLimited) {
		t.Fatal("cooldown expired with window")
	}
	f.now = start.Add(65 * time.Second)
	f.ok(send("reader@example.net"))
	f.ok(send("more@example.net"))
}

func TestParallelLinkAdmission(t *testing.T) {
	f := newLifecycle(t)
	f.s.SendLimit, f.s.RecoveryReserve, f.s.SendCooldown = 2, 1, time.Second
	peer := *f.s
	out := make(chan error, 2)
	go func() { out <- f.s.RequestLink(f.ctx, "signup", address, "", "") }()
	go func() { out <- peer.RequestLink(f.ctx, "signup", "other@example.net", "", "") }()
	a, b := <-out, <-out
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, identity.ErrLimited) {
		t.Fatalf("admission results %v %v", a, b)
	}
	f.sweep()
	if len(f.mail) != 1 {
		t.Fatal("admissions did not match delivery")
	}
}

func TestAdmissionUnconfirmedAndSharedAddress(t *testing.T) {
	f := newLifecycle(t)
	db := &uncertain{Store: f.s.Store, mode: "lost"}
	f.s.Store = db
	err := f.s.RequestLink(f.ctx, "signup", address, "", "")
	if !errors.Is(err, identity.ErrUnknown) || db.calls != 1 {
		t.Fatalf("ambiguous admission returned %v after %d attempts", err, db.calls)
	}
	f.s.Store = db.Store
	f.sweep()
	if len(f.mail) != 0 {
		t.Fatal("unconfirmed admission queued mail")
	}
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	const target = "shared@example.net"
	f.s.SendCooldown = time.Minute
	f.ok(f.s.RequestLink(f.ctx, "signup", target, "", ""))
	err = f.s.RequestLink(f.ctx, "email", target, sid, f.proof(sid, id, "primary"))
	if !errors.Is(err, identity.ErrLimited) {
		t.Fatalf("email change after signup: %v", err)
	}
}
