package identity_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/teststore"
)

// Record the committed encrypted batches separately from a single writer's
// database. This test assumes a complete ordered log and an isolated restore.
// It cannot prove external journal durability, physical backups or fencing
// of another cluster. teststore assigns reproducible versions on replay.
type restoreLog struct {
	*teststore.Store
	batches [][]identity.Change
}

func (log *restoreLog) Apply(ctx context.Context, changes []identity.Change) error {
	if err := log.Store.Apply(ctx, changes); err != nil {
		return err
	}
	batch := slices.Clone(changes)
	for i := range batch {
		batch[i].Data = bytes.Clone(batch[i].Data)
	}
	log.batches = append(log.batches, batch)
	return nil
}

func TestFencedRestoreWithPostCutReconciliation(t *testing.T) {
	f := newLifecycle(t)
	dataKey := bytes.Repeat([]byte{9}, 32)
	privacyKey := f.s.PrivacyKey
	replica := func(store identity.Store, history string) *identity.Service {
		sealed, err := identity.SealStore(store, dataKey)
		f.ok(err)
		s := f.service(sealed, history, privacyKey)
		s.ClientIDs = func() []string { return []string{"blog", "social"} }
		return s
	}
	log := &restoreLog{Store: teststore.New()}
	f.s = replica(log, "one")
	f.ok(f.s.Bind(f.ctx))
	f.ok(f.s.InitAdminCount(f.ctx))
	owner := f.signup(address, "primary")
	old := f.login(owner, "primary")
	const retired = "retired@example.org"
	deleted := f.signup(retired, "retired")
	f.ok(f.s.EditProfile(f.ctx, f.login(deleted, "retired"), map[string]string{"nickname": "discard"}))

	subject := func(id, sector string, allocate bool) string {
		tx := f.s.Begin(f.ctx)
		sub, err := tx.Subject(id, sector, allocate)
		f.ok(err)
		f.ok(tx.Commit())
		return sub
	}
	blog := subject(owner, "blog", true)
	former := subject(deleted, "blog", true)
	tx := f.s.Begin(f.ctx)
	generation, err := tx.Connection(owner, "blog")
	f.ok(err)
	f.ok(tx.Connect(owner, "blog", generation.Generation(), []string{"email"}, true))
	f.ok(tx.Commit())

	// Freeze the cut. Recreate it in an independent database, discarding
	// all log records up to the cut before recording subsequent changes.
	restored := teststore.New()
	replay := func() {
		for _, batch := range log.batches {
			f.ok(restored.Apply(f.ctx, batch))
		}
		log.batches = nil
	}
	replay()
	f.addBackup(owner, old)
	f.ok(f.s.ChangeSecurity(f.ctx, old, identity.SecurityChange{
		Action: "lock-recovery", Proof: f.proof(old, owner, "primary"),
	}))
	f.delivered("recovery-locked")
	postCut := subject(owner, "social", true)
	f.ok(f.s.Withdraw(f.ctx, old, "blog"))
	f.ok(f.s.ChangeSecurity(f.ctx, old, identity.SecurityChange{
		Action: "lost-key", ID: "primary", Proof: f.proof(old, owner, "backup"),
	}))
	f.delivered("key-removed")
	f.operator("delete", deleted)

	// Stop the original writer. The isolated cut still has the old account
	// and lacks the new subject. Do not serve requests from it.
	prior := replica(restored, "one")
	f.ok(prior.Bind(f.ctx))
	cut := prior.Begin(f.ctx)
	before, err := prior.Account(cut, owner, 0)
	f.ok(err)
	if before.RecoveryLocked || len(before.Keys) != 1 || before.Keys[0].ID != "primary" {
		t.Fatal("post-cut changes appeared in the snapshot")
	}
	_, err = prior.Account(cut, deleted, 0)
	f.ok(err)
	_, err = cut.Subject(owner, "social", false)
	f.rejected(err)
	stale := prior.Begin(f.ctx)
	f.ok(stale.Create("stale-writer", true, time.Time{}))
	replay()
	f.s = replica(restored, "restored")
	f.ok(f.s.BindAfterRestore(f.ctx, "one"))
	f.ok(f.s.Ready(f.ctx))
	if prior.Ready(f.ctx) == nil || !errors.Is(stale.Commit(), identity.ErrConflict) || f.exists("stale-writer") {
		t.Fatal("old history retained write authority")
	}

	_, err = f.s.Self(f.ctx, old)
	f.rejected(err)
	_, err = f.finish("", f.begin("login", "", "", ""), owner, "primary")
	f.rejected(err)
	self, err := f.s.Self(f.ctx, f.login(owner, "backup"))
	f.ok(err)
	if self.ID != owner || !self.RecoveryLocked || len(self.Passkeys) != 1 ||
		subject(owner, "blog", false) != blog || subject(owner, "social", false) != postCut {
		t.Fatal("identity, recovery lock or post-cut allocation rolled back")
	}
	check := f.s.Begin(f.ctx)
	_, err = f.s.Account(check, owner, 0)
	f.rejected(err)
	connection, err := check.Connection(owner, "blog")
	f.ok(err)
	if !connection.Connected || len(connection.Claims) != 0 || connection.ConsentGeneration <= generation.ConsentGeneration {
		t.Fatal("withdrawal rolled back")
	}
	_, err = f.s.Account(check, deleted, 0)
	f.rejected(err)
	if f.exists(identity.Key("profile", deleted)) {
		t.Fatal("deleted profile restored")
	}
	f.ok(check.Commit())

	signup := f.request("signup", retired)
	grant := f.verify(signup)
	for _, retiredKey := range []string{"primary", "retired"} {
		_, err = f.finish("", f.begin("signup", "", grant, ""), signup.Account, retiredKey)
		f.rejected(err)
	}
	_, err = f.finish("", f.begin("signup", "", grant, ""), signup.Account, "fresh")
	f.ok(err)
	if signup.Account == deleted || subject(deleted, "blog", false) != former || subject(signup.Account, "blog", true) == former {
		t.Fatal("deleted identity was reused")
	}
}
