package identity_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/core/wake"
)

type uncertain struct {
	identity.Store
	mode  string
	calls int
	after func()
}

func (u *uncertain) Apply(ctx context.Context, ops []identity.Change) error {
	u.calls++
	if u.mode == "panic" {
		panic("interrupted Apply")
	}
	if u.mode == "committed" {
		return u.Store.Apply(ctx, ops)
	}
	if u.mode == "conflict" {
		return identity.ErrConflict
	}
	if u.mode == "lost" {
		return identity.ErrUnknown
	}
	if u.mode == "different" {
		ops[len(ops)-1].Data = []byte("other")
	}
	if err := u.Store.Apply(ctx, ops); err != nil {
		return err
	}
	if u.after != nil {
		u.after()
	}
	return identity.ErrUnknown
}

func TestReconciliationDoesNotResubmit(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want error
	}{
		{"confirmed", nil}, {"lost", identity.ErrUnknown}, {"different", identity.ErrUnavailable}, {"late", identity.ErrLate},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newLifecycle(t)
			db := &uncertain{Store: f.s.Store, mode: tc.mode}
			f.s.Store = db
			tx := f.s.Begin(f.ctx)
			f.ok(tx.Create("decision", "secret", time.Time{}))
			deadline := f.now.Add(time.Second)
			tx.Before(deadline)
			tx.Before(deadline.Add(time.Hour))
			if tc.mode == "late" {
				db.after = func() { f.now = deadline }
			}
			if err := tx.Commit(); !errors.Is(err, tc.want) {
				t.Fatalf("result: %v", err)
			}
			if err := tx.Commit(); !errors.Is(err, identity.ErrConflict) || db.calls != 1 {
				t.Fatal("ambiguous outcome permitted a retry")
			}
		})
	}
}

func TestHistoryFenceAndPendingAuthority(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup("a@example.test", "device")
	raw := f.login(id, "device")
	mail := f.request("recovery", "a@example.test")
	stale := f.s.Begin(f.ctx)
	f.ok(stale.Create("stale-write", true, time.Time{}))
	other := func(history string) *identity.Service {
		return &identity.Service{Store: f.s.Store, Issuer: f.s.Issuer, History: history, Now: f.s.Now, ReceiptTTL: f.s.ReceiptTTL}
	}
	newer := other("two")
	if newer.OpenReplica(f.ctx) == nil || newer.BeginBootstrap(f.ctx, "wrong") == nil || other("one").BeginBootstrap(f.ctx, "one") == nil {
		t.Fatal("unsafe history transition")
	}
	foreign := other("two")
	foreign.Issuer = "https://other.example"
	if foreign.BeginBootstrap(f.ctx, "one") == nil {
		t.Fatal("rebound a different issuer")
	}
	f.ok(bootstrap(f.ctx, newer, "one"))
	f.ok(newer.Ready(f.ctx))
	if f.s.Ready(f.ctx) == nil || !errors.Is(stale.Commit(), identity.ErrConflict) || f.exists("stale-write") {
		t.Fatal("old writer not fenced")
	}
	if other("one").BeginBootstrap(f.ctx, "two") == nil {
		t.Fatal("history reused")
	}
	_, err := newer.Self(f.ctx, raw)
	f.rejected(err)
	_, err = newer.Verify(f.ctx, mail.Purpose, mail.Token)
	f.rejected(err)
	// Durable accounts survive while pre-restore authority does not.
	var a identity.Account
	tx := newer.Begin(f.ctx)
	ok, err := tx.Get(identity.Key("account", id), &a)
	f.ok(err)
	if !ok || a.ID != id || a.Status != "active" {
		t.Fatal("account missing")
	}
	f.ok(tx.Commit())
}

func TestGuardExpiryBudgetAndSharedLimit(t *testing.T) {
	f := newLifecycle(t)
	f.s.RateLimit = 1
	peer := &identity.Service{Issuer: f.s.Issuer, History: f.s.History, Store: f.s.Store, Now: f.s.Now, RateWindow: f.s.RateWindow, RateLimit: 1, ReceiptTTL: f.s.ReceiptTTL}
	f.ok(peer.OpenReplica(f.ctx))
	f.ok(f.s.Limit(f.ctx, "signup", "user"))
	if !errors.Is(peer.Limit(f.ctx, "signup", "user"), identity.ErrLimited) {
		t.Fatal("replica bypassed shared limit")
	}
	f.now = f.now.Add(f.s.RateWindow)
	f.ok(peer.Limit(f.ctx, "signup", "user"))
	tx := f.s.Begin(f.ctx)
	tx.Before(f.now)
	f.ok(tx.Create("too-late", true, time.Time{}))
	if !errors.Is(tx.Commit(), identity.ErrUnauthorized) || f.exists("too-late") {
		t.Fatal("submitted expired write")
	}
	tx = f.s.Begin(f.ctx)
	for i := range 31 {
		f.ok(tx.Create(fmt.Sprintf("item%d", i), true, time.Time{}))
	}
	if !errors.Is(tx.Commit(), identity.ErrInvalid) || f.exists("item0") {
		t.Fatal("batch split at capacity")
	}
}

func TestSealedRecordsCannotBeMovedOrReadUnderAnotherKey(t *testing.T) {
	ctx := t.Context()
	db := teststore.New()
	key := bytes.Repeat([]byte{1}, 32)
	sealed, err := identity.SealStore(db, key)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("private@example.org")
	if err = sealed.Apply(ctx, []identity.Change{{Kind: "put", Key: "first", Data: data}}); err != nil {
		t.Fatal(err)
	}
	record, err := db.Get(ctx, "first")
	if err != nil || bytes.Contains(record.Data, data) {
		t.Fatal("plaintext visible")
	}
	first, err := sealed.Get(ctx, "first")
	if err != nil || !bytes.Equal(first.Data, data) {
		t.Fatal("round-trip failed")
	}
	if err = db.Apply(ctx, []identity.Change{{Kind: "put", Key: "second", Data: record.Data}}); err != nil {
		t.Fatal(err)
	}
	if _, err = sealed.Get(ctx, "second"); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("accepted moved record")
	}
	wrong, _ := identity.SealStore(db, make([]byte, 32))
	if _, err = wrong.Get(ctx, "first"); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("accepted wrong data key")
	}
}

func TestSessionPrecision(t *testing.T) {
	f := newLifecycle(t)
	f.s.Idle = time.Second
	f.now = f.now.Add(800 * time.Millisecond)
	raw := f.login(f.signup("precise@example.test", "one"), "one")
	for _, elapsed := range []time.Duration{100 * time.Millisecond, 950 * time.Millisecond} {
		f.now = f.now.Add(elapsed)
		_, err := f.s.Self(f.ctx, raw)
		f.ok(err)
	}
	f.now = f.now.Add(time.Second)
	_, err := f.s.Self(f.ctx, raw)
	f.rejected(err)
}

func TestDeletionFencesStaleProfileAndRestorePreservesRetirement(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup("retire@example.test", "retired-key")
	sid := f.login(id, "retired-key")
	k := identity.Key("profile", id)
	stale := f.s.Begin(f.ctx)
	_, _, err := f.s.Session(stale, sid)
	f.ok(err)
	found, err := stale.Get(k, nil)
	f.ok(err)
	if found {
		t.Fatal("unexpected initial profile")
	}
	f.ok(stale.Put(k, map[string]string{"nickname": "discard"}, time.Time{}))
	f.operator("delete", id)
	if !errors.Is(stale.Commit(), identity.ErrConflict) || f.exists(k) {
		t.Fatal("stale edit survived deletion")
	}
	// Begin with a reconciled database that includes the post-cut deletion.
	// Reconstructing a missing deletion from independent evidence is external.
	f.s = &identity.Service{Issuer: f.s.Issuer, History: "restored", Store: f.s.Store,
		Now: f.s.Now, Auth: f.s.Auth, ChallengeTTL: time.Minute, ReceiptTTL: time.Hour}
	f.ok(bootstrap(f.ctx, f.s, "one"))
	_, err = f.finish("", f.begin("login", "", "", ""), id, "retired-key")
	f.rejected(err)
	if f.exists(k) {
		t.Fatal("profile resurrected")
	}
}

// The caller must distinguish a receipt mismatch from a failed precondition.
// The former can hide an applied change and never permits resubmission.
func TestReceiptsOracle(t *testing.T) {
	file, err := os.Open("testdata/receipts.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seen := map[string]bool{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var mode, want string
		if _, err := fmt.Sscan(lines.Text(), &mode, &want); err != nil || seen[mode] {
			t.Fatalf("invalid receipt vector %q", lines.Text())
		}
		seen[mode] = true
		t.Run(mode, func(t *testing.T) {
			f := newLifecycle(t)
			db := &uncertain{Store: f.s.Store, mode: mode}
			f.s.Store = db
			tx := f.s.Begin(f.ctx)
			f.ok(tx.Create("decision", true, time.Time{}))
			got := tx.Commit()
			labels := map[error]string{nil: "success", identity.ErrConflict: "conflict", identity.ErrUnknown: "unknown", identity.ErrUnavailable: "unavailable"}
			if labels[got] != want {
				t.Fatalf("got %v, Lean expects %s", got, want)
			}
			if !errors.Is(tx.Commit(), identity.ErrConflict) || db.calls != 1 {
				t.Fatal("resubmitted a closed transaction")
			}
			if f.exists("decision") != (mode == "confirmed" || mode == "different" || mode == "committed") {
				t.Fatal("unexpected durable decision")
			}
		})
	}
	if lines.Err() != nil || len(seen) != 5 {
		t.Fatalf("read %d receipts: %v", len(seen), lines.Err())
	}
}

func TestOutboxWake(t *testing.T) {
	for _, tc := range []struct {
		mode, kind string
		want       error
		wake       bool
	}{
		{"committed", "mail", nil, true},
		{"confirmed", "event", nil, true},
		{"late", "purge", identity.ErrLate, true},
		{"committed", "termspurge", nil, true},
		{"committed", "decision", nil, false},
		{"lost", "mail", identity.ErrUnknown, false},
		{"different", "mail", identity.ErrUnavailable, false},
		{"conflict", "mail", identity.ErrConflict, false},
	} {
		t.Run(tc.mode+"-"+tc.kind, func(t *testing.T) {
			f := newLifecycle(t)
			db := &uncertain{Store: f.s.Store, mode: tc.mode}
			f.s.Store, f.s.OutboxWake = db, wake.New()
			tx := f.s.Begin(f.ctx)
			f.ok(tx.Create(identity.Key(tc.kind, "test"), "secret", f.now))
			deadline := f.now.Add(time.Second)
			tx.Before(deadline)
			if tc.mode == "late" {
				db.after = func() { f.now = deadline }
			}
			if err := tx.Commit(); !errors.Is(err, tc.want) || f.s.OutboxWake.Pending() != tc.wake || db.calls != 1 {
				t.Fatalf("result %v, wake %v, calls %d", err, f.s.OutboxWake.Pending(), db.calls)
			}
		})
	}
}

func TestNoWakeOnInterruptedApply(t *testing.T) {
	f := newLifecycle(t)
	f.s.Store = &uncertain{Store: f.s.Store, mode: "panic"}
	f.s.OutboxWake = wake.New()
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create(identity.Key("mail", "test"), "secret", f.now))
	defer func() {
		if recover() == nil || f.s.OutboxWake.Pending() {
			t.Fatal("interrupted Apply offered a hint")
		}
	}()
	_ = tx.Commit()
}

func TestSignupWakeIndependentOfDispatcher(t *testing.T) {
	f := newLifecycle(t)
	f.s.OutboxWake = wake.New()
	// No consumer. A full queue cannot delay or reject another signup.
	for _, address := range []string{"one@example.test", "two@example.test"} {
		f.ok(f.s.RequestLink(f.ctx, "signup", address, "", ""))
		if !f.s.OutboxWake.Pending() {
			t.Fatal("missing wake")
		}
	}
}
