package identity_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func (f *lifecycle) addBackup(id, sid string) {
	f.t.Helper()
	add := f.begin("add", sid, "", f.proof(sid, id, "primary"))
	_, err := f.finish(sid, add, id, "backup")
	f.ok(err)
	if m := f.delivered("key-added"); m.Token != "" || m.Address != address {
		f.t.Fatal("passkey addition sent unexpected notification")
	}
}

func TestPersonalSessionPagesAndRevocation(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	actor := f.login(id, "primary")
	other := f.login(f.signup("other@example.org", "other"), "other")
	expected := map[string]bool{identity.Key("session", actor): true}
	var second string
	for range 23 {
		second = f.login(id, "primary")
		expected[identity.Key("session", second)] = false
	}
	f.now = f.now.Add(time.Second)
	started := f.now
	page, err := f.s.Sessions(f.ctx, actor, "")
	f.ok(err)
	if page.Next == "" {
		t.Fatal("session listing must be bounded")
	}
	for _, sid := range []string{second, other} {
		_, err = f.s.Sessions(f.ctx, sid, page.Next)
		f.rejected(err)
	}
	// An administrator of their own account could supply any action filter.
	// None may make a self-service cursor valid for the console view.
	_, _, err = f.s.AdminSessions(f.s.Begin(f.ctx), identity.AdminFilter{
		ActorID: id, Current: identity.Key("session", actor), AccountID: id, Cursor: page.Next,
	})
	f.rejected(err)
	for pages := 1; ; pages++ {
		if len(page.Sessions) > 20 || pages > 10 {
			t.Fatal("invalid pagination")
		}
		for _, row := range page.Sessions {
			current, found := expected[row.ID]
			if !found || row.Current != current || (!current && !row.LastActivity.Before(started)) {
				t.Fatal("wrong owner, duplicate session, or renewed a different session")
			}
			delete(expected, row.ID)
		}
		if page.Next == "" {
			break
		}
		page, err = f.s.Sessions(f.ctx, actor, page.Next)
		f.ok(err)
	}
	if len(expected) != 0 {
		t.Fatalf("%d sessions missing", len(expected))
	}
	cmd := identity.SecurityChange{Action: "revoke-session", Proof: f.proof(actor, id, "primary")}
	for _, sid := range []string{actor, other, "unknown"} {
		cmd.ID = identity.Key("session", sid)
		f.rejected(f.s.ChangeSecurity(f.ctx, actor, cmd))
	}
	cmd.ID = identity.Key("session", second)
	f.ok(f.s.ChangeSecurity(f.ctx, actor, cmd))
	_, err = f.s.Self(f.ctx, second)
	f.rejected(err)
	_, err = f.s.Self(f.ctx, actor)
	f.ok(err)
	f.rejected(f.s.ChangeSecurity(f.ctx, actor, identity.SecurityChange{Action: "revoke-all", Proof: cmd.Proof}))
	f.ok(f.s.ChangeSecurity(f.ctx, actor, identity.SecurityChange{Action: "revoke-all", Proof: f.proof(actor, id, "primary")}))
	_, err = f.s.Self(f.ctx, actor)
	f.rejected(err)
	_, err = f.s.Self(f.ctx, other)
	f.ok(err)
	f.login(id, "primary")
}

func TestPrivatePasskeyMetadataAndLostKey(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	created := f.now.Format(time.RFC3339Nano)
	first := f.login(id, "primary")
	f.addBackup(id, first)
	second := f.login(id, "backup")
	label := " 予備の鍵 "
	cmd := identity.SecurityChange{Action: "label-key", Proof: f.proof(first, id, "primary"), ID: "primary", Label: &label}
	for _, invalid := range []string{"\nname", "\u202e", "\ufffd", strings.Repeat("長", 65), "   "} {
		bad := cmd
		bad.Label = &invalid
		f.rejected(f.s.ChangeSecurity(f.ctx, first, bad))
	}
	f.ok(f.s.ChangeSecurity(f.ctx, first, cmd))
	f.proof(first, id, "primary")
	self, err := f.s.Self(f.ctx, first)
	f.ok(err)
	if self.Passkeys[0]["label"] != strings.TrimSpace(label) || self.Passkeys[0]["created_at"] != created {
		t.Fatal("assertion changed key metadata")
	}
	audit, err := json.Marshal(f.operator("audit", "").Events)
	f.ok(err)
	if strings.Contains(string(audit), strings.TrimSpace(label)) {
		t.Fatal("credential label entered audit")
	}
	label = ""
	cmd.Proof = f.proof(first, id, "primary")
	f.ok(f.s.ChangeSecurity(f.ctx, first, cmd))
	self, err = f.s.Self(f.ctx, first)
	f.ok(err)
	if _, found := self.Passkeys[0]["label"]; found {
		t.Fatal("empty label retained")
	}
	// A lost-key operation retires one credential, including all sessions.
	loss := identity.SecurityChange{Action: "lost-key", Proof: f.proof(second, id, "backup"), ID: "primary"}
	f.rejected(f.s.ChangeSecurity(f.ctx, first, loss))
	out := make(chan error, 2)
	for range 2 {
		go func() { out <- f.s.ChangeSecurity(f.ctx, second, loss) }()
	}
	a, b := <-out, <-out
	if a != nil {
		a, b = b, a
	}
	f.ok(a)
	f.rejected(b)
	f.delivered("key-removed")
	for _, sid := range []string{first, second} {
		_, err = f.s.Self(f.ctx, sid)
		f.rejected(err)
	}
	_, err = f.finish("", f.begin("login", "", "", ""), id, "primary")
	f.rejected(err)
	sid := f.login(id, "backup")
	self, err = f.s.Self(f.ctx, sid)
	f.ok(err)
	if len(self.Passkeys) != 1 || self.Passkeys[0]["id"] != "backup" || !f.exists(identity.Key("credential", "primary")) {
		t.Fatal("unexpected remaining key or missing reservation")
	}
	f.rejected(f.s.ChangeSecurity(f.ctx, sid, identity.SecurityChange{Action: "lost-key", Proof: f.proof(sid, id, "backup"), ID: "backup"}))
}

func TestProtectedRecoveryAndReactivation(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	change := func(action string) error {
		return f.s.ChangeSecurity(f.ctx, sid, identity.SecurityChange{Action: action, Proof: f.proof(sid, id, "primary")})
	}
	f.rejected(change("lock-recovery"))
	_, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: "recover-protected", Account: id})
	f.rejected(err)
	f.addBackup(id, sid)
	grant := f.verify(f.request("recovery", address))
	link := f.request("recovery", address)
	f.ok(change("lock-recovery"))
	f.delivered("recovery-locked")
	_, err = f.s.Verify(f.ctx, "recovery", link.Token)
	f.rejected(err)
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", grant, "")
	f.rejected(err)
	_, err = f.s.Operator(f.ctx, identity.OperatorRequest{Action: "recover-admin", Account: id})
	f.rejected(err)
	count := len(f.mail)
	f.ok(f.s.RequestLink(f.ctx, "recovery", address, "", ""))
	f.sweep()
	if len(f.mail) != count {
		t.Fatal("locked ordinary account received a recovery email")
	}
	abandoned := f.operator("recover-protected", id)
	f.ok(change("unlock-recovery"))
	f.delivered("recovery-unlocked")
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", abandoned.Grant, "")
	f.rejected(err)
	f.request("recovery", address)
	f.ok(change("lock-recovery"))
	f.delivered("recovery-locked")
	r := f.operator("recover-protected", id)
	_, err = f.s.BeginPasskey(f.ctx, "signup", "", r.Grant, "")
	f.rejected(err)
	_, err = f.finish("", f.begin("recovery", "", r.Grant, ""), id, "replacement")
	f.ok(err)
	f.delivered("replaced")
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", r.Grant, "")
	f.rejected(err)
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	self, err := f.s.Self(f.ctx, f.login(id, "replacement"))
	f.ok(err)
	if self.Admin || !self.RecoveryLocked || len(self.Passkeys) != 1 || self.Passkeys[0]["created_at"] == "" {
		t.Fatal("operator recovery changed privileges or lost protection")
	}
}

func TestProtectedRecoveryRoleBoundary(t *testing.T) {
	f := newLifecycle(t)
	admin, operatorSession := f.administrator()
	_, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: "recover-protected", Account: admin})
	f.rejected(err)
	f.rejected(f.s.ChangeSecurity(f.ctx, operatorSession, identity.SecurityChange{
		Action: "unlock-recovery", Proof: f.proof(operatorSession, admin, "primary"),
	}))
	id := f.signup(address, "ordinary")
	for _, change := range []string{"promote", "demote"} {
		f.ok(f.execute(operatorSession, f.proof(operatorSession, admin, "primary"), identity.AdminCommand{Action: change, Account: id}))
	}
	self, err := f.s.Self(f.ctx, f.login(id, "ordinary"))
	f.ok(err)
	if self.Admin || !self.RecoveryLocked {
		t.Fatal("demotion enabled mailbox recovery")
	}
	f.operator("suspend", id)
	_, err = f.s.Operator(f.ctx, identity.OperatorRequest{Action: "recover-protected", Account: id})
	f.rejected(err)
}

func TestSecurityNotificationRejectsPreviousAddress(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	f.addBackup(id, sid)
	f.ok(f.s.RemoveKey(f.ctx, sid, f.proof(sid, id, "primary"), "backup"))
	f.outage = true
	f.now = f.now.Add(time.Second)
	if err := f.s.Sweep(f.ctx, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("expected pending removal mail")
	}
	f.outage = false
	f.ok(f.s.RequestLink(f.ctx, "email", "new@example.org", sid, f.proof(sid, id, "primary")))
	f.verify(f.delivered("email"))
	f.delivered("changed")
	count := len(f.mail)
	f.now = f.now.Add(f.s.RetryInterval)
	f.sweep()
	if len(f.mail) != count {
		t.Fatal("retried security notice to the previous address")
	}
}

func TestLossEpochExhaustionLeavesStateUnchanged(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	f.addBackup(id, f.login(id, "primary"))
	tx := f.s.Begin(f.ctx)
	a, err := f.s.Account(tx, id, 0)
	f.ok(err)
	a.Epoch = ^uint64(0)
	f.ok(tx.Put(identity.Key("account", id), a, time.Time{}))
	f.ok(tx.Commit())
	sid := f.login(id, "backup")
	proof := f.proof(sid, id, "backup")
	count := len(f.mail)
	err = f.s.ChangeSecurity(f.ctx, sid, identity.SecurityChange{Action: "lost-key", ID: "primary", Proof: proof})
	if !errors.Is(err, identity.ErrConflict) {
		t.Fatal("accepted epoch wrap")
	}
	f.sweep()
	self, err := f.s.Self(f.ctx, sid)
	f.ok(err)
	if len(self.Passkeys) != 2 || len(f.mail) != count || !f.exists(identity.Key("proof", proof)) {
		t.Fatal("failed revocation removed a key, sent mail or consumed proof")
	}
}
