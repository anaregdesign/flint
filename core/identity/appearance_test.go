package identity_test

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/webauthn"
)

func TestServiceDisplayName(t *testing.T) {
	for _, bad := range []string{"", "   ", "\u3000", "\u200b\u200d\ufeff", "\u0300\u2800", "\u3164", "A\x7f", "A\u2028B", "A\u2029", "A\u202eB", "\u2067A", "A\ufffd", "\xff", "\tname", "A\r\nBcc: test", strings.Repeat("界", 65)} {
		if _, err := identity.NormalizeDisplayName(bad); !errors.Is(err, identity.ErrInvalid) {
			t.Errorf("accepted invalid display name %q", bad)
		}
	}
	for _, valid := range []string{"日本語 ID", "社会 👩‍💻", "名 & <会社>", "O’Reilly", "العربية", strings.Repeat("界", 64)} {
		if got, err := identity.NormalizeDisplayName("　" + valid + " "); err != nil || got != valid {
			t.Errorf("invalid normalization of %q", valid)
		}
	}
}

func (f *lifecycle) appearance() identity.Appearance {
	f.t.Helper()
	tx := f.s.Begin(f.ctx)
	out, err := f.s.Appearance(tx)
	f.ok(err)
	f.ok(tx.Commit())
	return out
}

func TestAppearanceThemes(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	current := f.appearance()
	for _, theme := range []string{"night", "dawn", "harbor", "sakura", "mono"} {
		tx, admin := f.adminTx(sid, f.proof(sid, id, "primary"))
		current.Theme = theme
		saved, err := admin.SetAppearance(current)
		f.ok(err)
		f.ok(tx.Commit())
		if saved.Theme != theme || saved.Version == current.Version || f.appearance() != saved {
			t.Fatalf("failed to persist theme %q", theme)
		}
		current = saved
	}
}

func TestAppearanceCommitGuards(t *testing.T) {
	f := newLifecycle(t)
	owner, sid := f.administrator()
	other := f.signup(address, "second")
	f.ok(f.execute(sid, f.proof(sid, owner, "primary"), identity.AdminCommand{Action: "promote", Account: other}))
	second := f.login(other, "second")

	initial := f.appearance()
	if initial.Theme != "mono" || initial.DisplayName != f.s.DefaultDisplayName || initial.Version == "" || f.exists("appearance") {
		t.Fatal("the public view must not initialize or edit storage")
	}
	next := identity.Appearance{DisplayName: "  花と海　", Theme: "sakura", Version: initial.Version}
	_, reader := f.adminTx(sid, "")
	if _, err := reader.SetAppearance(next); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("accepted a write without proof")
	}

	// Independent actors each prove their own identity before observing the
	// absent document. Only one first write can win.
	p, q := f.proof(sid, owner, "primary"), f.proof(second, other, "second")
	first, a := f.adminTx(sid, p)
	both, b := f.adminTx(second, q)
	winner, err := a.SetAppearance(next)
	f.ok(err)
	if _, err := a.SetAppearance(winner); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("authorized a second command with one proof")
	}
	loser := identity.Appearance{DisplayName: "Discard", Theme: "dawn", Version: initial.Version}
	_, err = b.SetAppearance(loser)
	f.ok(err)
	f.ok(first.Commit())
	if !errors.Is(both.Commit(), identity.ErrConflict) {
		t.Fatal("overwrote a concurrent edit")
	}
	if f.appearance() != winner || winner.DisplayName != "花と海" || winner.Theme != "sakura" || winner.Version == initial.Version {
		t.Fatal("unexpected winning write")
	}
	if f.exists(identity.Key("proof", p)) || !f.exists(identity.Key("proof", q)) {
		t.Fatal("incorrect proof consumption")
	}
	_, a = f.adminTx(sid, "")
	f.rejected(a.AuthorizeChange(p))
	_, b = f.adminTx(second, q)
	if _, err = b.SetAppearance(loser); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("accepted stale public version")
	}
	for _, bad := range []identity.Appearance{
		{DisplayName: "OK", Theme: "night"},
		{DisplayName: "OK", Theme: "Mono", Version: winner.Version},
		{DisplayName: "Name", Theme: "javascript:invalid", Version: winner.Version},
		{DisplayName: "\nname", Theme: "night", Version: winner.Version},
	} {
		_, b = f.adminTx(second, q)
		if _, err = b.SetAppearance(bad); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("accepted invalid appearance %#v", bad)
		}
	}
	// Saving even an identical projection must invalidate other edit forms.
	both, b = f.adminTx(second, q)
	repeated, err := b.SetAppearance(winner)
	f.ok(err)
	f.ok(both.Commit())
	if repeated.Version == winner.Version {
		t.Fatal("a prior version can be replayed")
	}
	f.s.DefaultDisplayName = "Changed environment"
	if f.appearance() != repeated {
		t.Fatal("environment overwrote saved state")
	}
	old := f.s.Begin(f.ctx)
	_, err = f.s.Appearance(old)
	f.ok(err)
	f.s = &identity.Service{Store: f.s.Store, Issuer: f.s.Issuer, History: "restored", Now: f.s.Now, ReceiptTTL: time.Hour, DefaultDisplayName: "After restore"}
	f.ok(bootstrap(f.ctx, f.s, "one"))
	restored := f.appearance()
	if restored.Version == repeated.Version || restored.DisplayName != repeated.DisplayName || restored.Theme != repeated.Theme || !errors.Is(old.Commit(), identity.ErrConflict) {
		t.Fatal("restore lost the settings or retained stale read and edit authority")
	}
}

func TestAppearanceInvalidStorage(t *testing.T) {
	for _, tc := range []struct {
		theme    string
		revision uint64
		name     string
		overflow bool
	}{
		{"night", 0, "Name", false}, {"unknown", 1, "Name", false}, {"sakura", 5, " padded ", false}, {"harbor", math.MaxUint64, "Name", true},
	} {
		f := newLifecycle(t)
		id, sid := f.administrator()
		tx := f.s.Begin(f.ctx)
		f.ok(tx.Create("appearance", map[string]any{"DisplayName": tc.name, "Theme": tc.theme, "Revision": tc.revision}, time.Time{}))
		f.ok(tx.Commit())
		v, err := f.s.Appearance(f.s.Begin(f.ctx))
		if !tc.overflow {
			if !errors.Is(err, identity.ErrUnavailable) || v != (identity.Appearance{}) {
				t.Fatal("corrupt state fell back to startup settings")
			}
			continue
		}
		f.ok(err)
		_, a := f.adminTx(sid, f.proof(sid, id, "primary"))
		if _, err = a.SetAppearance(v); !errors.Is(err, identity.ErrConflict) {
			t.Fatal("version wrapped")
		}
	}
}

func TestAppearanceBindsRegistrationAndMail(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	settings := f.appearance()
	save := func(name, theme string) {
		t.Helper()
		tx, a := f.adminTx(sid, f.proof(sid, id, "primary"))
		var err error
		settings, err = a.SetAppearance(identity.Appearance{DisplayName: name, Theme: theme, Version: settings.Version})
		f.ok(err)
		f.ok(tx.Commit())
	}
	save("予約時", "harbor")
	f.ok(f.s.RequestLink(identity.WithLanguage(f.ctx, "ja"), "signup", address, "", ""))
	retry := f.failMail()[0]
	save("登録時", "dawn")
	f.ok(f.s.RunJob(f.ctx, retry, f))
	msg := f.mail[len(f.mail)-1]
	if msg.DisplayName != "予約時" || msg.Language != "ja" {
		t.Fatal("retry lost the original service name or language")
	}
	grant := f.verify(msg)

	// A registration started later takes the current name independently of
	// the initial message. Its RP ID, account and origin remain unchanged.
	auth, err := webauthn.New(f.s.Issuer, f.s.DefaultDisplayName, f.s.ChallengeTTL)
	f.ok(err)
	f.s.Auth = auth
	opts, err := f.s.BeginPasskey(f.ctx, "signup", "", grant, "")
	f.ok(err)
	var creation struct {
		RP   struct{ ID, Name string }
		User struct{ Name string }
	}
	f.ok(json.Unmarshal(opts.PublicKey, &creation))
	if creation.RP.Name != "登録時" || creation.RP.ID != "id.example" || creation.User.Name != address {
		t.Fatalf("unexpected WebAuthn options %+v", creation)
	}
}
