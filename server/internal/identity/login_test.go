package identity_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// A discoverable login may create a challenge but cannot read an account or
// address index, or constrain the user to a credential list.
type noLoginLookup struct{ identity.Store }

func (noLoginLookup) Get(context.Context, string) (identity.Record, error) {
	return identity.Record{}, errors.New("unexpected lookup at login start")
}

func TestDiscoverableLogin(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "first")
	other := f.signup("other@example.org", "second")
	sid := f.login(id, "first")
	db := f.s.Store
	f.s.Store = noLoginLookup{db}
	options, err := f.s.BeginPasskey(f.ctx, "login", sid, "", "")
	f.ok(err)
	f.s.Store = db
	record, err := db.Get(f.ctx, identity.Key("challenge", options.Challenge))
	f.ok(err)
	if bytes.Contains(record.Data, []byte("@")) || bytes.Contains(record.Data, []byte(id)) {
		t.Fatal("challenge retained an address or account reference")
	}
	out, err := f.finish(sid, options.Challenge, other, "unregistered")
	if !errors.Is(err, identity.ErrUnauthorized) || out != (identity.Result{}) {
		t.Fatal("accepted unknown key")
	}
	self, err := f.s.Self(f.ctx, sid)
	f.ok(err)
	if self.ID != id {
		t.Fatal("failed assertion replaced session")
	}
	out, err = f.finish(sid, options.Challenge, other, "second")
	f.ok(err)
	self, err = f.s.Self(f.ctx, out.Session)
	f.ok(err)
	if self.ID != other || f.exists(identity.Key("session", sid)) {
		t.Fatal("verified passkey did not replace the previous session")
	}
}

func TestRetiredLoginChallenge(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "first")
	tx := f.s.Begin(f.ctx)
	handle := identity.Random()
	expiry := f.now.Add(f.s.ChallengeTTL)
	f.ok(tx.Create(identity.Key("challenge", handle), map[string]any{
		"Mode": "login-email", "LoginBinding": "retired", "History": f.s.History, "Expires": expiry,
	}, expiry))
	f.ok(tx.Commit())
	if out, err := f.finish("", handle, id, "first"); !errors.Is(err, identity.ErrUnauthorized) || out != (identity.Result{}) {
		t.Fatal("retired bound challenge accepted as unrestricted login")
	}
}

func TestUnconfirmedLoginWithholdsSession(t *testing.T) {
	for _, mode := range []string{"lost", "late"} {
		t.Run(mode, func(t *testing.T) {
			f := newLifecycle(t)
			id := f.signup(address, "first")
			opts, err := f.s.BeginPasskey(f.ctx, "login", "", "", "")
			f.ok(err)
			db := &uncertain{Store: f.s.Store, mode: mode}
			want := identity.ErrUnknown
			if mode == "late" {
				want = identity.ErrLate
				db.after = func() { f.now = f.now.Add(f.s.ChallengeTTL) }
			}
			f.s.Store = db
			out, err := f.finish("", opts.Challenge, id, "first")
			if !errors.Is(err, want) || out != (identity.Result{}) || db.calls != 1 {
				t.Fatal("login retried or disclosed a result after lost or late confirmation")
			}
		})
	}
}
