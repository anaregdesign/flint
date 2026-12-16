package identity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// A discoverable login may create a challenge but cannot read an account or
// address index, even when the supplied address exists.
type noLoginLookup struct{ identity.Store }

func (noLoginLookup) Get(context.Context, string) (identity.Record, error) {
	return identity.Record{}, errors.New("unexpected lookup at login start")
}

func TestLoginEmailBindingIsPrivate(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "first")
	db := f.s.Store
	f.s.Store = noLoginLookup{db}
	for _, invalid := range []string{" ", "bad", "A <user@example.org>", "User@-domain.org"} {
		if opts, err := f.s.BeginLogin(f.ctx, invalid); !errors.Is(err, identity.ErrInvalid) || opts.Challenge != "" {
			t.Fatal("invalid address started login")
		}
	}
	seen := map[string]bool{}
	for _, input := range []string{address, "User@EXAMPLE.ORG", "unknown@example.org", ""} {
		opts, err := f.s.BeginLogin(f.ctx, input)
		f.ok(err)
		record, err := db.Get(f.ctx, identity.Key("challenge", opts.Challenge))
		f.ok(err)
		var state struct{ LoginBinding string }
		f.ok(json.Unmarshal(record.Data, &state))
		if bytes.Contains(record.Data, []byte("@")) || bytes.Contains(record.Data, []byte(id)) {
			t.Fatal("challenge retained an address or account reference")
		}
		if (input == "") != (state.LoginBinding == "") || seen[state.LoginBinding] {
			t.Fatal("binding omitted, unexpected, or reusable across challenges")
		}
		seen[state.LoginBinding] = true
	}
}

type loginVerifier struct {
	testAuthenticator
	calls int
}

func (v *loginVerifier) Finish(mode string, a *identity.Account, state, response json.RawMessage) (identity.Credential, error) {
	v.calls++
	return v.testAuthenticator.Finish(mode, a, state, response)
}

func TestLoginEmailCheckedAfterPasskeyAgainstCurrentAccount(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "first")
	other := f.signup("other@example.org", "second")
	sid := f.login(id, "first")
	verifier := &loginVerifier{}
	f.s.Auth = verifier
	start := func(email string) string {
		t.Helper()
		opts, err := f.s.BeginLogin(f.ctx, email)
		f.ok(err)
		return opts.Challenge
	}
	reject := func(challenge, account, credential string) {
		t.Helper()
		calls := verifier.calls
		out, err := f.finish(sid, challenge, account, credential)
		if !errors.Is(err, identity.ErrUnauthorized) || out != (identity.Result{}) || verifier.calls != calls+1 {
			t.Fatal("expected generic rejection after assertion verification")
		}
		self, err := f.s.Self(f.ctx, sid)
		f.ok(err)
		if self.ID != id {
			t.Fatal("failed login changed the old session")
		}
	}
	reject(start(address), other, "second")
	reject(start(address), id, "unregistered")
	reject(start("user@example.org"), id, "first")
	reject(start("unknown@example.org"), id, "first")

	// An email change between begin and finish supersedes the old address.
	stale, current := start(address), start("Next@EXAMPLE.ORG")
	const next = "Next@example.org"
	f.ok(f.s.RequestLink(f.ctx, "email", next, sid, f.proof(sid, id, "first")))
	f.verify(f.delivered("email"))
	reject(stale, id, "first")
	out, err := f.finish(sid, current, id, "first")
	f.ok(err)
	if out.Email != next || out.Session == "" || out.Proof != "" || f.exists(identity.Key("session", sid)) {
		t.Fatal("expected the current canonical email and a replacement session")
	}
	if replay, err := f.finish(out.Session, current, id, "first"); !errors.Is(err, identity.ErrUnauthorized) || replay != (identity.Result{}) {
		t.Fatal("replayed login disclosed an address")
	}
}

func TestUnconfirmedLoginWithholdsEmail(t *testing.T) {
	for _, mode := range []string{"lost", "late"} {
		t.Run(mode, func(t *testing.T) {
			f := newLifecycle(t)
			id := f.signup(address, "first")
			opts, err := f.s.BeginLogin(f.ctx, address)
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
