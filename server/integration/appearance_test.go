package integration_test

import (
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// Run against the same sealed deployment and two independent Flashlight
// connections as the OIDC flow. Only pre-existing passkey evidence is seeded.
func checkAppearance(t *testing.T, first, peer *identity.Service) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	read := func(s *identity.Service) identity.Appearance {
		t.Helper()
		tx := s.Begin(ctx)
		setting, err := s.Appearance(tx)
		check(err)
		check(tx.Commit())
		return setting
	}
	initial := read(peer)
	if initial.Theme != "night" || initial.DisplayName != "Example ID" || initial != read(first) {
		t.Fatal("replicas do not agree on the initial appearance")
	}

	now := time.Now().UTC()
	expiry := now.Add(time.Minute)
	seed := first.Begin(ctx)
	id, sid, revision := identity.Random(), identity.Random(), identity.Random()
	key := identity.Key("session", sid)
	check(seed.Create(identity.Key("account", id), identity.Account{ID: id, Revision: revision, Admin: true, Status: "active", Email: "admin@example.test"}, time.Time{}))
	check(seed.Create(key, identity.Session{ID: key, AccountID: id, History: first.History, AuthTime: now, LastActivity: now, Idle: time.Hour, Lifetime: time.Hour}, now.Add(time.Hour)))
	proofs := [2]string{identity.Random(), identity.Random()}
	for _, raw := range proofs {
		check(seed.Create(identity.Key("proof", raw), map[string]any{
			"Purpose": "reauth", "History": first.History, "Account": id, "Revision": revision, "Session": key, "Expires": expiry,
		}, expiry))
	}
	check(seed.Commit())
	prepare := func(s *identity.Service, proof string) (*identity.Tx, *identity.Admin) {
		t.Helper()
		tx := s.Begin(ctx)
		a, err := s.Admin(tx, sid)
		check(err)
		check(a.AuthorizeChange(proof))
		return tx, a
	}
	a, actor := prepare(first, proofs[0])
	b, other := prepare(peer, proofs[1])
	update := identity.Appearance{DisplayName: "月明かり ID", Theme: "harbor", Version: initial.Version}
	saved, err := actor.SetAppearance(update)
	check(err)
	update.Theme = "sakura"
	_, err = other.SetAppearance(update)
	check(err)
	check(a.Commit())
	if !errors.Is(b.Commit(), identity.ErrConflict) {
		t.Fatal("second writer overwrote the same version")
	}
	if saved.Version == initial.Version || saved.Theme != "harbor" || saved.DisplayName != update.DisplayName || read(peer) != saved {
		t.Fatal("peer did not see committed appearance")
	}
	// The rejected transaction did not consume the proof, but sending the
	// old version in a fresh transaction is still a conflict.
	_, other = prepare(peer, proofs[1])
	if _, err := other.SetAppearance(update); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("stale edit accepted")
	}
	if got := read(first); got != saved {
		t.Fatal("stale edit changed issuer settings")
	}
}
