package identity_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestInvitationGateGuardsPendingSignupAndAdministratorProof(t *testing.T) {
	f := newLifecycle(t)
	before := f.request("signup", address)
	stale := f.verify(f.request("signup", "previous@example.org"))
	f.s.InvitationOnly = true
	admin, sid := f.administrator()
	if err := f.s.RequestLink(f.ctx, "signup", address, "", ""); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	_, err := f.s.Verify(f.ctx, "signup", before.Token)
	f.rejected(err)
	_, err = f.s.BeginPasskey(f.ctx, "signup", "", stale, "")
	f.rejected(err)
	actor, err := f.s.Invite(f.ctx, sid, "", address)
	f.rejected(err)
	if actor != admin {
		t.Fatal("missing verified actor for audit")
	}
	proof := f.proof(sid, admin, "primary")
	f.s.SignupPaused = true
	if _, err := f.s.Invite(f.ctx, sid, proof, address); !errors.Is(err, identity.ErrSignupPaused) {
		t.Fatal(err)
	}
	f.s.SignupPaused = false
	_, err = f.s.Invite(f.ctx, sid, proof, address)
	f.ok(err)
	_, err = f.s.Invite(f.ctx, sid, proof, "reused@example.org")
	f.rejected(err)
	msg := f.delivered("signup")
	if msg.Address != address {
		t.Fatal("unexpected address")
	}
	g := f.verify(msg)
	_, err = f.s.Verify(f.ctx, "signup", msg.Token)
	f.rejected(err)
	_, err = f.finish("", f.begin("signup", "", g, ""), msg.Account, "user")
	f.ok(err)
	u := f.login(msg.Account, "user")
	if actor, err = f.s.Invite(f.ctx, u, f.proof(u, msg.Account, "user"), "no@example.org"); !errors.Is(err, identity.ErrForbidden) || actor != msg.Account {
		t.Fatal("expected invite denial with verified actor")
	}
	f.request("recovery", address)
}

func TestRecoveryCodesAreSingleUseAndReplaced(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	proof := f.proof(sid, id, "primary")
	codes, err := f.s.ReplaceRecoveryCodes(f.ctx, sid, proof, false)
	f.ok(err)
	if len(codes) != 8 || len(codes[0]) != 26 {
		t.Fatal("missing recovery codes")
	}
	f.delivered("offline-codes")
	_, err = f.s.ReplaceRecoveryCodes(f.ctx, sid, proof, false)
	f.rejected(err)
	row, err := f.s.Store.Get(f.ctx, identity.Key("account", id))
	f.ok(err)
	if bytes.Contains(row.Data, []byte(codes[0])) {
		t.Fatal("raw code retained")
	}
	next, err := f.s.ReplaceRecoveryCodes(f.ctx, sid, f.proof(sid, id, "primary"), false)
	f.ok(err)
	f.delivered("offline-codes")
	_, err = f.s.RecoverByCode(f.ctx, address, codes[0])
	f.rejected(err)
	_, err = f.s.RecoverByCode(f.ctx, "different@example.org", next[0])
	f.rejected(err)
	type answer struct {
		grant string
		err   error
	}
	done := make(chan answer, 2)
	for range 2 {
		go func() { g, e := f.s.RecoverByCode(f.ctx, address, next[0]); done <- answer{g, e} }()
	}
	a, b := <-done, <-done
	if a.err != nil {
		a, b = b, a
	}
	f.ok(a.err)
	f.rejected(b.err)
	if b.grant != "" {
		t.Fatal("losing request returned grant")
	}
	status, err := f.s.AccessStatus(f.ctx, sid)
	f.ok(err)
	if status.Remaining != 7 {
		t.Fatal("single use failed")
	}
	_, err = f.finish("", f.begin("recovery", "", a.grant, ""), id, "fresh")
	f.ok(err)
	f.delivered("replaced")
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	_, err = f.s.RecoverByCode(f.ctx, address, next[1])
	f.rejected(err)
	f.login(id, "fresh")
}

type accessProvider struct{}

func (accessProvider) Issuer() string   { return "https://op.example" }
func (accessProvider) ClientID() string { return "client" }
func (accessProvider) Start(_ context.Context, state, nonce, verifier string) (string, error) {
	return state, nil
}
func (accessProvider) Exchange(_ context.Context, code, nonce, verifier string, _ time.Time) (string, error) {
	return code, nil
}

func (f *lifecycle) external(raw, proof, sub string) (identity.ExternalResult, error) {
	started, err := f.s.BeginExternal(f.ctx, raw, proof, "", proof != "")
	if err != nil {
		return identity.ExternalResult{}, err
	}
	return f.s.FinishExternal(f.ctx, raw, started.Browser, started.Redirect, sub)
}

func TestExternalSignInRequiresExplicitUniqueBindingAndRecheck(t *testing.T) {
	f := newLifecycle(t)
	f.s.ExternalOIDC = accessProvider{}
	f.s.FlowTTL = time.Minute
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	// A provider subject identical to the mailbox must not match automatically.
	_, err := f.external("", "", address)
	f.rejected(err)
	proof := f.proof(sid, id, "primary")
	started, err := f.s.BeginExternal(f.ctx, sid, proof, "", true)
	f.ok(err)
	_, err = f.s.FinishExternal(f.ctx, sid, identity.Random(), started.Redirect, address)
	f.rejected(err)
	_, err = f.s.FinishExternal(f.ctx, "", started.Browser, started.Redirect, address)
	f.rejected(err)
	_, err = f.s.FinishExternal(f.ctx, sid, started.Browser, started.Redirect, address)
	f.ok(err)
	f.delivered("external-linked")
	_, err = f.s.FinishExternal(f.ctx, sid, started.Browser, started.Redirect, address)
	f.rejected(err)
	f.rejected(f.s.UnlinkExternal(f.ctx, sid, proof))
	other := f.signup("other@example.org", "other")
	otherSid := f.login(other, "other")
	_, err = f.external(otherSid, f.proof(otherSid, other, "other"), address)
	f.rejected(err)
	login, err := f.external("", "", address)
	f.ok(err)
	self, err := f.s.Self(f.ctx, login.Session)
	f.ok(err)
	if self.ID != id {
		t.Fatal("wrong principal")
	}
	f.operator("suspend", id)
	_, err = f.external("", "", address)
	f.rejected(err)
	f.operator("reinstate", id)
	sid = f.login(id, "primary")
	f.ok(f.s.UnlinkExternal(f.ctx, sid, f.proof(sid, id, "primary")))
	f.delivered("external-unlinked")
	_, err = f.external("", "", address)
	f.rejected(err)
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
}

func TestProtectedAccountRetiresAccessOptions(t *testing.T) {
	f := newLifecycle(t)
	f.s.ExternalOIDC = accessProvider{}
	f.s.FlowTTL = time.Minute
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	f.addBackup(id, sid)
	_, err := f.external(sid, f.proof(sid, id, "primary"), "subject")
	f.ok(err)
	f.delivered("external-linked")
	codes, err := f.s.ReplaceRecoveryCodes(f.ctx, sid, f.proof(sid, id, "primary"), false)
	f.ok(err)
	f.delivered("offline-codes")
	f.ok(f.s.ChangeSecurity(f.ctx, sid, identity.SecurityChange{Action: "lock-recovery", Proof: f.proof(sid, id, "primary")}))
	_, err = f.external("", "", "subject")
	f.rejected(err)
	_, err = f.s.RecoverByCode(f.ctx, address, codes[0])
	f.rejected(err)
	sid = f.login(id, "primary")
	proof := f.proof(sid, id, "primary")
	if _, err = f.s.ReplaceRecoveryCodes(f.ctx, sid, proof, false); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = f.external(sid, proof, "subject"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal(err)
	}
	f.ok(f.s.ChangeSecurity(f.ctx, sid, identity.SecurityChange{Action: "unlock-recovery", Proof: proof}))
	_, err = f.external("", "", "subject")
	f.rejected(err)
	_, err = f.s.RecoverByCode(f.ctx, address, codes[0])
	f.rejected(err)
}

func TestPrivilegeChangesRetireAlternativeAccess(t *testing.T) {
	for _, role := range []string{"support", "clients", "audit", "admin"} {
		t.Run(role, func(t *testing.T) {
			f := newLifecycle(t)
			f.s.ExternalOIDC = accessProvider{}
			f.s.FlowTTL = time.Minute
			admin, sid := f.administrator()
			id := f.signup(address, "user")
			raw := f.login(id, "user")
			_, err := f.external(raw, f.proof(raw, id, "user"), "subject")
			f.ok(err)
			f.delivered("external-linked")
			codes, err := f.s.ReplaceRecoveryCodes(f.ctx, raw, f.proof(raw, id, "user"), false)
			f.ok(err)
			f.delivered("offline-codes")
			grant, err := f.s.RecoverByCode(f.ctx, address, codes[0])
			f.ok(err)
			previous, err := f.external("", "", "subject")
			f.ok(err)
			change := func(action, staff string) {
				f.ok(f.execute(sid, f.proof(sid, admin, "primary"), identity.AdminCommand{Action: action, Account: id, ID: staff}))
			}
			if role == "admin" {
				change("promote", "")
			} else {
				change("set-staff", role)
			}
			_, err = f.s.Self(f.ctx, previous.Session)
			f.rejected(err)
			_, err = f.s.BeginPasskey(f.ctx, "recovery", "", grant, "")
			f.rejected(err)
			_, err = f.s.RecoverByCode(f.ctx, address, codes[1])
			f.rejected(err)
			_, err = f.external("", "", "subject")
			f.rejected(err)

			raw = f.login(id, "user")
			proof := f.proof(raw, id, "user")
			f.rejected(f.s.ChangeSecurity(f.ctx, raw, identity.SecurityChange{Action: "unlock-recovery", Proof: proof}))
			if _, err = f.s.ReplaceRecoveryCodes(f.ctx, raw, proof, false); !errors.Is(err, identity.ErrForbidden) {
				t.Fatal(err)
			}
			if _, err = f.external(raw, proof, "subject"); !errors.Is(err, identity.ErrForbidden) {
				t.Fatal(err)
			}
			if role == "admin" {
				change("demote", "")
			} else {
				if _, err = f.s.Invite(f.ctx, raw, proof, "new@example.org"); !errors.Is(err, identity.ErrForbidden) {
					t.Fatal(err)
				}
				change("set-staff", "none")
			}
			raw = f.login(id, "user")
			f.ok(f.s.ChangeSecurity(f.ctx, raw, identity.SecurityChange{Action: "unlock-recovery", Proof: f.proof(raw, id, "user")}))
			status, err := f.s.AccessStatus(f.ctx, raw)
			f.ok(err)
			if status.Linked || status.Remaining != 0 {
				t.Fatal("retired access options returned on role removal")
			}
		})
	}
}
