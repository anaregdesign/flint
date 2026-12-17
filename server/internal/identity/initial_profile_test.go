package identity_test

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"testing"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestSignupPreferences(t *testing.T) {
	for _, tc := range []struct {
		locale, zone string
		want         map[string]string
	}{
		{"ja-jp", "Asia/Tokyo", map[string]string{"locale": "ja-JP", "zoneinfo": "Asia/Tokyo"}},
		{"de-DE", "Local", map[string]string{"locale": "de-DE"}},
		{"zh-Hant", "+08:00", map[string]string{"locale": "zh-Hant"}},
		{"bad value", "Europe/Paris", map[string]string{"zoneinfo": "Europe/Paris"}},
		{"!", "Unknown/City", nil},
		{"", "", nil},
	} {
		f := newLifecycle(t)
		m := f.request("signup", address)
		challenge := f.begin("signup", "", f.verify(m), "")
		initial := &identity.InitialProfile{Locale: tc.locale, Zoneinfo: tc.zone}
		key := identity.Key("profile", m.Account)
		_, err := f.s.FinishPasskey(f.ctx, "", challenge, nil, initial)
		f.rejected(err)
		if f.exists(key) {
			t.Fatal("invalid registration created a profile")
		}
		b, _ := json.Marshal(assertion{m.Account, "one"})
		_, err = f.s.FinishPasskey(f.ctx, "", challenge, b, initial)
		f.ok(err)
		if f.exists(key) != (len(tc.want) > 0) {
			t.Fatal("profile must be present only when there are valid values")
		}
		sid := f.login(m.Account, "one")
		self, err := f.s.Self(f.ctx, sid)
		f.ok(err)
		if !maps.Equal(self.Profile, tc.want) {
			t.Fatalf("initial profile %+v, want %+v", self.Profile, tc.want)
		}
		f.ok(f.s.EditProfile(f.ctx, sid, nil))
		_, err = f.s.FinishPasskey(f.ctx, "", challenge, b, initial)
		f.rejected(err)
		if f.exists(key) {
			t.Fatal("registration replay restored cleared preferences")
		}
	}
}

func TestAvatarAndProfileAcrossAccountChanges(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "first")
	sid := f.login(id, "first")
	avatar := func(sid string) string {
		t.Helper()
		self, err := f.s.Self(f.ctx, sid)
		f.ok(err)
		seed, err := hex.DecodeString(self.AvatarSeed)
		if err != nil || len(seed) != 8 || len(self.Profile) != 0 {
			t.Fatal("avatar must be independent of the optional profile")
		}
		return self.AvatarSeed
	}
	seed := avatar(sid)
	other := f.signup("other@example.org", "other")
	if avatar(f.login(other, "other")) == seed {
		t.Fatal("accounts should have distinct avatar seeds")
	}
	check := func(mode, raw, grant, proof, key string) {
		t.Helper()
		challenge := f.begin(mode, raw, grant, proof)
		b, _ := json.Marshal(assertion{id, key})
		_, err := f.s.FinishPasskey(f.ctx, raw, challenge, b, &identity.InitialProfile{Locale: "ja-JP"})
		f.rejected(err)
		_, err = f.finish(raw, challenge, id, key)
		f.ok(err)
	}
	check("login", "", "", "", "first")
	check("add", sid, "", f.proof(sid, id, "first"), "second")
	f.delivered("key-added")
	next := "new@example.org"
	f.ok(f.s.RequestLink(f.ctx, "email", next, sid, f.proof(sid, id, "second")))
	f.verify(f.delivered("email"))
	f.delivered("changed")
	if avatar(f.login(id, "second")) != seed {
		t.Fatal("email or passkey change affected avatar")
	}
	check("recovery", "", f.verify(f.request("recovery", next)), "", "replacement")
	if avatar(f.login(id, "replacement")) != seed || f.exists(identity.Key("profile", id)) {
		t.Fatal("recovery affected avatar or absent profile")
	}
}
