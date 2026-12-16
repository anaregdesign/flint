package integration_test

import (
	"errors"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// Seed two independent proofs for writes against the sealed deployment.
func seedAdminChanges(t *testing.T, first *identity.Service) func(*identity.Service, int) (*identity.Tx, *identity.Admin) {
	t.Helper()
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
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
	return func(s *identity.Service, index int) (*identity.Tx, *identity.Admin) {
		t.Helper()
		tx := s.Begin(ctx)
		a, err := s.Admin(tx, sid)
		check(err)
		check(a.AuthorizeChange(proofs[index]))
		return tx, a
	}
}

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

	prepare := seedAdminChanges(t, first)
	a, actor := prepare(first, 0)
	b, other := prepare(peer, 1)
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
	_, other = prepare(peer, 1)
	if _, err := other.SetAppearance(update); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("stale edit accepted")
	}
	if got := read(first); got != saved {
		t.Fatal("stale edit changed issuer settings")
	}
}

// Every translation must fit even when its text would expand under JSON
// escaping. Exercise actual encryption, document limits and a second reader.
func checkTerms(t *testing.T, first, peer *identity.Service) {
	t.Helper()
	read := func(s *identity.Service) identity.TermsView {
		t.Helper()
		tx := s.Begin(t.Context())
		view, err := s.Terms(tx)
		if err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return view
	}
	prepare := seedAdminChanges(t, first)
	initial := read(peer)
	update := identity.TermsView{Version: initial.Version, Terms: identity.Terms{
		DefaultLanguage: "ja", Texts: map[string]string{},
	}}
	for lang, char := range map[string]string{"en": "&", "ja": "<", "es": ">", "fr": "\n"} {
		update.Texts[lang] = lang + strings.Repeat(char, (16<<10)-len(lang))
	}
	tx, admin := prepare(first, 0)
	saved, err := admin.SetTerms(update)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	current := read(peer)
	if current.Version != saved.Version || current.DefaultLanguage != "ja" || !maps.Equal(current.Texts, update.Texts) {
		t.Fatal("peer lost published terms")
	}
	tx, admin = prepare(peer, 1)
	initial.Version = current.Version
	if _, err = admin.SetTerms(initial); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if restored := read(first); restored.Version == saved.Version || restored.DefaultLanguage != "" || len(restored.Texts) != 0 {
		t.Fatal("reset was not visible to first replica")
	}
}
