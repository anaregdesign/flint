package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

// Identity-only fixtures have no OIDC registrations. The real policy guard
// is exercised in the shared issuer and OIDC integration tests.
func emptyPolicy(*identity.Tx) ([]string, error) { return nil, nil }

func bootstrap(ctx context.Context, s *identity.Service, previous string) error {
	if err := s.BeginBootstrap(ctx, previous); err != nil {
		return err
	}
	if err := s.InitAdminCount(ctx); err != nil {
		return err
	}
	if err := s.ReconcileJobs(ctx); err != nil {
		return err
	}
	if s.ClientIDsTx == nil {
		s.ClientIDsTx = emptyPolicy
		defer func() { s.ClientIDsTx = nil }()
	}
	return s.FinishBootstrap(ctx)
}

type observedStore struct {
	*teststore.Store
	writes int
}

func (db *observedStore) Apply(ctx context.Context, changes []identity.Change) error {
	for _, change := range changes {
		if change.Kind != "check" {
			db.writes++
		}
	}
	return db.Store.Apply(ctx, changes)
}

func TestReadOnlyReplicasAndInterruptedInitialization(t *testing.T) {
	ctx := t.Context()
	db := &observedStore{Store: teststore.New()}
	service := func() *identity.Service {
		return &identity.Service{Store: db, Issuer: "https://id.example", History: "current", Now: time.Now, ReceiptTTL: time.Hour}
	}
	closed := func() {
		t.Helper()
		writes := db.writes
		if service().OpenReplica(ctx) == nil || writes != db.writes {
			t.Fatal("replica accepted or modified an incomplete issuer")
		}
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	closed()
	init := service()
	check(init.BeginBootstrap(ctx, ""))
	closed()
	if init.Ready(ctx) == nil || init.FinishBootstrap(ctx) == nil {
		t.Fatal("uninitialized issuer marked ready")
	}
	check(init.InitAdminCount(ctx))
	init.ClientIDsTx = emptyPolicy
	if init.FinishBootstrap(ctx) == nil {
		t.Fatal("published before checking jobs")
	}
	check(init.ReconcileJobs(ctx))
	init.ClientIDsTx = nil
	if init.FinishBootstrap(ctx) == nil {
		t.Fatal("published without verifying policy")
	}
	closed()
	init.ClientIDsTx = emptyPolicy
	resume := service()
	check(bootstrap(ctx, resume, ""))
	if !errors.Is(init.FinishBootstrap(ctx), identity.ErrConflict) {
		t.Fatal("superseded initializer published an obsolete deployment")
	}
	writes := db.writes
	peer := service()
	check(peer.OpenReplica(ctx))
	check(peer.Ready(ctx))
	if peer.InitAdminCount(ctx) == nil || peer.ReconcileJobs(ctx) == nil || peer.BeginBootstrap(ctx, "") == nil || writes != db.writes {
		t.Fatal("a serving process performed offline changes")
	}
	stale := peer.Begin(ctx)
	check(stale.Create("old-transaction", true, time.Time{}))
	check(service().BeginBootstrap(ctx, ""))
	closed()
	if peer.Ready(ctx) == nil || !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("initialization retained the old writer")
	}
}

func TestReplicaRejectsMissingPermanentRecords(t *testing.T) {
	for _, key := range []string{identity.Key("history", "one"), "admin-state"} {
		f := newLifecycle(t)
		tx := f.s.Begin(f.ctx)
		_, err := tx.Get(key, nil)
		f.ok(err)
		f.ok(tx.Delete(key))
		f.ok(tx.Commit())
		other := f.service(f.s.Store, "one", f.s.PrivacyKey)
		if other.OpenReplica(f.ctx) == nil {
			t.Fatal("replica silently repaired missing", key)
		}
	}
}
