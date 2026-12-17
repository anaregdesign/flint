package identity_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func (f *lifecycle) bootstrap(email string) identity.OperatorResult {
	f.t.Helper()
	b, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: "bootstrap", Email: email})
	f.ok(err)
	return b
}

func (f *lifecycle) administrator() (string, string) {
	f.t.Helper()
	b := f.bootstrap("admin@example.org")
	_, err := f.finish("", f.begin("signup", "", b.Grant, ""), b.ID, "primary")
	f.ok(err)
	return b.ID, f.login(b.ID, "primary")
}

func (f *lifecycle) adminTx(sid, proof string) (*identity.Tx, *identity.Admin) {
	f.t.Helper()
	tx := f.s.Begin(f.ctx)
	a, err := f.s.Admin(tx, sid)
	f.ok(err)
	if proof != "" {
		f.ok(a.AuthorizeChange(proof))
	}
	return tx, a
}

func (f *lifecycle) execute(sid, proof string, c identity.AdminCommand) error {
	f.t.Helper()
	tx, a := f.adminTx(sid, proof)
	if err := a.Change(c); err != nil {
		return err
	}
	return tx.Commit()
}

func (f *lifecycle) lastGuard(id string) {
	f.t.Helper()
	for _, action := range []string{"suspend", "delete"} {
		if _, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: action, Account: id}); !errors.Is(err, identity.ErrConflict) {
			f.t.Fatalf("last administrator %s: %v", action, err)
		}
	}
}

func TestConcurrentInitialEnrollment(t *testing.T) {
	f := newLifecycle(t)
	abandoned := f.bootstrap("unused@example.org")
	f.now = f.now.Add(f.s.GrantTTL)
	_, err := f.s.BeginPasskey(f.ctx, "signup", "", abandoned.Grant, "")
	f.rejected(err)
	pending := []identity.OperatorResult{f.bootstrap("a@example.org"), f.bootstrap("b@example.org")}
	starts := make([]string, 2)
	for i, b := range pending {
		starts[i] = f.begin("signup", "", b.Grant, "")
	}
	type attempt struct {
		i   int
		err error
	}
	done := make(chan attempt, 2)
	for i, b := range pending {
		go func() {
			assertion, _ := json.Marshal(assertion{b.ID, fmt.Sprintf("cred%d", i)})
			_, err := f.s.FinishPasskey(f.ctx, "", starts[i], assertion, &identity.InitialProfile{Locale: "ja-JP"})
			done <- attempt{i, err}
		}()
	}
	winner := -1
	for range pending {
		a := <-done
		if a.err == nil {
			if winner != -1 {
				t.Fatal("multiple administrators activated")
			}
			winner = a.i
		} else {
			f.rejected(a.err)
		}
	}
	if winner < 0 {
		t.Fatal("bootstrap was never completed")
	}
	for i, b := range pending {
		if f.exists(identity.Key("profile", b.ID)) != (i == winner) {
			t.Fatal("only the activated administrator can have an initial profile")
		}
	}
	_, err = f.s.BeginPasskey(f.ctx, "signup", "", pending[1-winner].Grant, "")
	f.rejected(err)
	_, err = f.s.Operator(f.ctx, identity.OperatorRequest{Action: "bootstrap", Email: "third@example.org"})
	f.rejected(err)
	f.lastGuard(pending[winner].ID)
}

func TestAdministrativeEvidenceAndRoster(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	f.lastGuard(id)
	other := f.login(id, "primary")
	user := f.signup(address, "ordinary")
	old := f.login(user, "ordinary")
	if a, err := f.s.Admin(f.s.Begin(f.ctx), old); a != nil || !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("ordinary account received admin access")
	}
	recovery := f.verify(f.request("recovery", address))
	grant := f.proof(sid, id, "primary")
	_, unrelated := f.adminTx(other, "")
	if err := unrelated.AuthorizeChange(grant); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("cross-session reauthentication")
	}
	cmd := identity.AdminCommand{Action: "promote", Account: user}
	if !errors.Is(f.execute(sid, "", cmd), identity.ErrForbidden) {
		t.Fatal("missing reauthentication")
	}
	if !errors.Is(f.execute(sid, grant, identity.AdminCommand{Action: "suspend", Account: id}), identity.ErrForbidden) {
		t.Fatal("self change")
	}
	f.ok(f.execute(sid, grant, cmd))
	_, actor := f.adminTx(sid, "")
	f.rejected(actor.AuthorizeChange(grant))
	_, err := f.s.Self(f.ctx, old)
	f.rejected(err)
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", recovery, "")
	f.rejected(err)
	second := f.login(user, "ordinary")
	firstProof := f.proof(sid, id, "primary")
	secondProof := f.proof(second, user, "ordinary")
	x, a := f.adminTx(sid, firstProof)
	y, b := f.adminTx(second, secondProof)
	f.ok(a.Change(identity.AdminCommand{Action: "demote", Account: user}))
	f.ok(b.Change(identity.AdminCommand{Action: "demote", Account: id}))
	f.ok(x.Commit())
	if !errors.Is(y.Commit(), identity.ErrConflict) {
		t.Fatal("both last-admin operations committed")
	}
	_, err = f.s.Self(f.ctx, second)
	f.rejected(err)
	f.lastGuard(id)
	f.ok(f.execute(sid, f.proof(sid, id, "primary"), cmd))
	f.operator("suspend", user)
	f.lastGuard(id)
	f.operator("reinstate", user)
	f.operator("suspend", user)
	f.operator("delete", user)
	f.lastGuard(id)
}

func TestAdminAccountActions(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	user := f.signup(address, "secret-key")
	first := f.login(user, "secret-key")
	second := f.login(user, "secret-key")
	change := func(action, ref string) error {
		return f.execute(sid, f.proof(sid, id, "primary"), identity.AdminCommand{Action: action, Account: user, ID: ref})
	}
	f.rejected(change("revoke-session", identity.Key("session", sid)))
	f.ok(change("revoke-session", identity.Key("session", first)))
	_, err := f.s.Self(f.ctx, first)
	f.rejected(err)
	_, err = f.s.Self(f.ctx, second)
	f.ok(err)
	add := f.begin("add", second, "", f.proof(second, user, "secret-key"))
	_, err = f.finish(second, add, user, "backup")
	f.ok(err)
	f.delivered("key-added")
	pending := f.request("recovery", address)
	_, reader := f.adminTx(sid, "")
	rows, _, err := reader.Users(identity.AdminFilter{}, address)
	f.ok(err)
	if len(rows) != 1 || rows[0].ID != user || rows[0].Admin {
		t.Fatal("address search")
	}
	detail, err := reader.Detail(user)
	f.ok(err)
	if len(detail.Passkeys) != 2 || !detail.RecoveryPending {
		t.Fatal("incorrect account summary")
	}
	encoded, _ := json.Marshal(detail)
	for _, private := range []string{"secret-key", second, pending.Token, "backup"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("private data exposed")
		}
	}
	f.ok(change("cancel-recovery", ""))
	_, err = f.s.Verify(f.ctx, pending.Purpose, pending.Token)
	f.rejected(err)
	grant := f.verify(f.request("recovery", address))
	c := f.begin("recovery", "", grant, "")
	f.ok(change("cancel-recovery", ""))
	_, err = f.finish("", c, user, "replacement")
	f.rejected(err)
	f.ok(change("remove-key", identity.Key("passkey", "secret-key")))
	if notice := f.delivered("key-removed"); notice.Address != address || notice.Token != "" {
		t.Fatal("unexpected administrator removal notice")
	}
	_, err = f.s.Self(f.ctx, second)
	f.rejected(err)
	if !f.exists(identity.Key("credential", "secret-key")) {
		t.Fatal("credential reservation lost")
	}
	f.rejected(change("remove-key", identity.Key("passkey", "backup")))
	third := f.login(user, "backup")
	f.ok(change("revoke-all", ""))
	_, err = f.s.Self(f.ctx, third)
	f.rejected(err)
	f.ok(change("suspend", ""))
	f.ok(change("reinstate", ""))
	f.ok(change("delete", ""))
	_, reader = f.adminTx(sid, "")
	_, err = reader.Detail(user)
	f.rejected(err)
}

func TestClientBoundConsentPage(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	user := f.signup(address, "passkey")
	var ids []string
	seed := f.s.Begin(f.ctx)
	for i := range 21 {
		client := fmt.Sprintf("client%02d", i)
		ids = append(ids, client)
		f.ok(seed.Create(identity.Key("consent", user, client), identity.Connection{Connected: true, GrantGeneration: 1, ConsentGeneration: 1, Claims: []string{"email", "preferred_username"}}, time.Time{}))
	}
	f.ok(seed.Commit())
	f.s.ClientIDsTx = func(*identity.Tx) ([]string, error) { return ids, nil }
	tx, a := f.adminTx(sid, "")
	rows, next, err := a.Consents(user, "")
	f.ok(err)
	if len(rows) != 20 || next == "" || len(rows[0].Claims) != 1 || rows[0].Claims[0] != "email" {
		t.Fatal("first page")
	}
	f.ok(tx.Commit())
	_, a = f.adminTx(sid, "")
	rows, more, err := a.Consents(user, next)
	f.ok(err)
	if len(rows) != 1 || more != "" || rows[0].ClientID != ids[20] {
		t.Fatal("continuation")
	}
	_, _, err = a.Consents(user, next+"x")
	f.rejected(err)
	_, _, err = a.Consents(id, next)
	f.rejected(err)
	ids = append(ids, "another")
	_, _, err = a.Consents(user, next)
	f.rejected(err)
	f.ok(f.execute(sid, f.proof(sid, id, "primary"), identity.AdminCommand{Action: "withdraw", Account: user, ClientID: ids[0]}))
	check := f.s.Begin(f.ctx)
	first, err := check.Connection(user, ids[0])
	f.ok(err)
	other, err := check.Connection(user, ids[1])
	f.ok(err)
	f.ok(check.Commit())
	if !first.Connected || first.ConsentGeneration != 2 || len(first.Claims) != 0 || other.ConsentGeneration != 1 || len(other.Claims) != 1 {
		t.Fatal("wrong consent removed")
	}
}
