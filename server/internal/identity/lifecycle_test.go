package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/teststore"
)

// Substitute only WebAuthn verification. The service must still check that
// an assertion uses a live credential and that registrations never reuse IDs.
type testAuthenticator struct{}

type assertion struct {
	Account, Credential string
}

func (testAuthenticator) Begin(mode string, a *identity.Account, displayName string) (json.RawMessage, json.RawMessage, error) {
	state, err := json.Marshal(mode)
	return json.RawMessage("{}"), state, err
}

func (testAuthenticator) UserHandle(response json.RawMessage) (string, error) {
	var in assertion
	err := json.Unmarshal(response, &in)
	return in.Account, err
}

func (testAuthenticator) Finish(mode string, a *identity.Account, state, response json.RawMessage) (identity.Credential, error) {
	var in assertion
	var expected string
	if json.Unmarshal(response, &in) != nil || json.Unmarshal(state, &expected) != nil || expected != mode || a.ID != in.Account {
		return identity.Credential{}, identity.ErrUnauthorized
	}
	return identity.Credential{ID: in.Credential, Data: json.RawMessage("{}")}, nil
}

type lifecycle struct {
	t      *testing.T
	ctx    context.Context
	s      *identity.Service
	now    time.Time
	outage bool
	mail   []identity.Message
}

func newLifecycle(t *testing.T) *lifecycle {
	f := &lifecycle{t: t, ctx: t.Context(), now: time.Unix(1700000000, 0).UTC()}
	f.s = f.service(teststore.New(), "one", []byte(identity.Random()))
	f.ok(f.s.Bind(f.ctx))
	f.ok(f.s.InitAdminCount(f.ctx))
	return f
}

func (f *lifecycle) service(db identity.Store, history string, privacyKey []byte) *identity.Service {
	return &identity.Service{
		Store: db, History: history, DefaultDisplayName: "Example ID", Issuer: "https://id.example", Now: func() time.Time { return f.now },
		PrivacyKey: privacyKey, Auth: testAuthenticator{}, MaxKeys: 4, Idle: time.Hour, Lifetime: 4 * time.Hour,
		LinkTTL: 10 * time.Minute, GrantTTL: 5 * time.Minute, ChallengeTTL: time.Minute, ProofTTL: time.Minute,
		AuditTTL: time.Hour, ReceiptTTL: time.Hour, NotificationTTL: time.Hour, RetryInterval: time.Minute,
		RateLimit: 100, RateWindow: time.Minute, SendLimit: 200, RecoveryReserve: 100,
	}
}

func (f *lifecycle) ok(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *lifecycle) rejected(err error) {
	f.t.Helper()
	if !errors.Is(err, identity.ErrUnauthorized) && !errors.Is(err, identity.ErrInvalid) && !errors.Is(err, identity.ErrConflict) {
		f.t.Fatalf("expected rejection, got %v", err)
	}
}

func (f *lifecycle) Send(_ context.Context, m identity.Message) error {
	if f.outage {
		return identity.ErrUnavailable
	}
	f.mail = append(f.mail, m)
	return nil
}

func (f *lifecycle) sweep() {
	f.t.Helper()
	f.now = f.now.Add(time.Second)
	f.ok(f.s.Sweep(f.ctx, f))
}

func (f *lifecycle) delivered(purpose string) identity.Message {
	f.t.Helper()
	n := len(f.mail)
	f.sweep()
	if len(f.mail) != n+1 || f.mail[n].Purpose != purpose {
		f.t.Fatalf("expected one %s message, got %d", purpose, len(f.mail)-n)
	}
	return f.mail[n]
}

func (f *lifecycle) request(purpose, email string) identity.Message {
	f.t.Helper()
	f.ok(f.s.RequestLink(f.ctx, purpose, email, "", ""))
	return f.delivered(purpose)
}

func (f *lifecycle) verify(m identity.Message) string {
	f.t.Helper()
	g, err := f.s.Verify(f.ctx, m.Purpose, m.Token)
	f.ok(err)
	if m.Purpose != "email" && (g == "" || g == m.Token) {
		f.t.Fatal("missing independent enrollment authorization")
	}
	return g
}

func (f *lifecycle) begin(mode, sid, grant, proof string) string {
	f.t.Helper()
	opts, err := f.s.BeginPasskey(f.ctx, mode, sid, grant, proof)
	f.ok(err)
	return opts.Challenge
}

func (f *lifecycle) finish(sid, challenge, id, key string) (identity.Result, error) {
	b, _ := json.Marshal(assertion{id, key})
	return f.s.FinishPasskey(f.ctx, sid, challenge, b, nil)
}

func (f *lifecycle) signup(email, key string) string {
	f.t.Helper()
	m := f.request("signup", email)
	g := f.verify(m)
	res, err := f.finish("", f.begin("signup", "", g, ""), m.Account, key)
	f.ok(err)
	if res.Session != "" || res.Proof != "" {
		f.t.Fatal("activation gave login authority")
	}
	return m.Account
}

func (f *lifecycle) login(id, key string) string {
	f.t.Helper()
	res, err := f.finish("", f.begin("login", "", "", ""), id, key)
	f.ok(err)
	if res.Session == "" {
		f.t.Fatal("no session")
	}
	return res.Session
}

func (f *lifecycle) proof(sid, id, key string) string {
	f.t.Helper()
	res, err := f.finish(sid, f.begin("reauth", sid, "", ""), id, key)
	f.ok(err)
	return res.Proof
}

func (f *lifecycle) operator(action, id string) identity.OperatorResult {
	f.t.Helper()
	r, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: action, Account: id})
	f.ok(err)
	return r
}

func (f *lifecycle) exists(key string) bool {
	f.t.Helper()
	found, err := f.s.Begin(f.ctx).Get(key, nil)
	f.ok(err)
	return found
}

const address = "User@example.org"

func TestSignupConfirmationRaceAndOwnership(t *testing.T) {
	f := newLifecycle(t)
	m := f.request("signup", "User@EXAMPLE.ORG")
	if m.Address != address {
		t.Fatal("unexpected mailbox normalization")
	}
	second := f.request("signup", address)
	_, err := f.s.Verify(f.ctx, "recovery", m.Token)
	f.rejected(err)
	start := make(chan struct{})
	type answer struct {
		grant string
		err   error
	}
	results := make(chan answer, 2)
	for range 2 {
		go func() {
			<-start
			g, e := f.s.Verify(f.ctx, "signup", m.Token)
			results <- answer{g, e}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	f.ok(a.err)
	f.rejected(b.err)
	if a.grant == "" || b.grant != "" {
		t.Fatal("confirmation must authorize exactly one enrollment")
	}
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", a.grant, "")
	f.rejected(err)
	challenge := f.begin("signup", "", a.grant, "")
	_, err = f.finish("", challenge, m.Account, "one")
	f.ok(err)
	_, err = f.finish("", challenge, m.Account, "one")
	f.rejected(err)
	_, err = f.finish("", f.begin("signup", "", f.verify(second), ""), second.Account, "other")
	f.rejected(err)
	if f.exists(identity.Key("credential", "other")) {
		t.Fatal("failed activation reserved a key")
	}
	sid := f.login(m.Account, "one")
	self, err := f.s.Self(f.ctx, sid)
	f.ok(err)
	if self.Email != address || self.Admin || len(self.Profile) != 0 || len(self.Passkeys) != 1 {
		t.Fatal("unexpected initial account")
	}
}

func TestCredentialEditRequiresFreshBoundProof(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "one")
	sid := f.login(id, "one")
	second := f.login(id, "one")
	_, err := f.s.BeginPasskey(f.ctx, "add", sid, "", "")
	f.rejected(err)
	p := f.proof(sid, id, "one")
	f.rejected(f.s.RemoveKey(f.ctx, sid, p, "one"))
	_, err = f.s.BeginPasskey(f.ctx, "add", second, "", p)
	f.rejected(err)
	add := f.begin("add", sid, "", f.proof(sid, id, "one"))
	_, err = f.finish(sid, add, id, "two")
	f.ok(err)
	remove := f.proof(sid, id, "two")
	f.ok(f.s.RemoveKey(f.ctx, sid, remove, "one"))
	f.rejected(f.s.RemoveKey(f.ctx, sid, remove, "two"))
	_, err = f.finish("", f.begin("login", "", "", ""), id, "one")
	f.rejected(err)
	_, err = f.finish(sid, f.begin("add", sid, "", f.proof(sid, id, "two")), id, "one")
	f.rejected(err)
	p = f.proof(sid, id, "two")
	f.now = f.now.Add(f.s.ProofTTL)
	_, err = f.s.BeginPasskey(f.ctx, "add", sid, "", p)
	f.rejected(err)
}

func TestRecoveryRaceAndRevocation(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "old")
	sid := f.login(id, "old")
	tx := f.s.Begin(f.ctx)
	oldSubject, err := tx.Subject(id, "blog", true)
	f.ok(err)
	f.ok(tx.Commit())
	m := f.request("recovery", address)
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", m.Token, "")
	f.rejected(err)
	g := f.verify(m)
	_, err = f.s.Verify(f.ctx, "recovery", m.Token)
	f.rejected(err)
	_, err = f.finish("", f.begin("recovery", "", g, ""), id, "old")
	f.rejected(err)
	_, err = f.s.Self(f.ctx, sid)
	f.ok(err)
	f.ok(f.s.EditProfile(f.ctx, sid, map[string]string{"nickname": "Mika"}))
	type attempt struct {
		key    string
		result identity.Result
		err    error
	}
	start := make(chan struct{})
	out := make(chan attempt, 2)
	for _, key := range []string{"new", "other"} {
		challenge := f.begin("recovery", "", g, "")
		go func() {
			<-start
			res, e := f.finish("", challenge, id, key)
			out <- attempt{key, res, e}
		}()
	}
	close(start)
	win, lose := <-out, <-out
	if win.err != nil {
		win, lose = lose, win
	}
	f.ok(win.err)
	f.rejected(lose.err)
	if win.result.Session != "" || f.exists(identity.Key("credential", lose.key)) {
		t.Fatal("partial or automatic login after recovery")
	}
	if f.delivered("replaced").Address != address {
		t.Fatal("missing replacement notice")
	}
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	for _, key := range []string{"old", lose.key} {
		_, err = f.finish("", f.begin("login", "", "", ""), id, key)
		f.rejected(err)
	}
	newSession := f.login(id, win.key)
	self, err := f.s.Self(f.ctx, newSession)
	f.ok(err)
	newSubject, err := f.s.Begin(f.ctx).Subject(id, "blog", false)
	f.ok(err)
	if self.ID != id || self.Profile["nickname"] != "Mika" || oldSubject != newSubject {
		t.Fatal("recovery changed identity")
	}
}

func TestAddressChangesInvalidateBothRecoveryStages(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	sid := f.login(id, "key")
	proof := f.proof(sid, id, "key")
	link := f.request("recovery", address)
	g := f.verify(f.request("recovery", address))
	change := func(from, to, p string) {
		t.Helper()
		f.ok(f.s.RequestLink(f.ctx, "email", to, sid, p))
		m := f.delivered("email")
		if m.Address != to || f.verify(m) != "" {
			t.Fatal("unexpected address change result")
		}
		if m = f.delivered("changed"); m.Address != from || m.Token != "" {
			t.Fatal("incorrect old address notice")
		}
	}
	const replacement = "other@example.org"
	change(address, replacement, proof)
	change(replacement, address, f.proof(sid, id, "key"))
	_, err := f.s.Verify(f.ctx, "recovery", link.Token)
	f.rejected(err)
	_, err = f.s.BeginPasskey(f.ctx, "recovery", "", g, "")
	f.rejected(err)
	owner, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: "lookup", Email: address})
	f.ok(err)
	if owner.ID != id {
		t.Fatal("wrong mailbox owner")
	}
}

func TestIndependentAdminRecovery(t *testing.T) {
	f := newLifecycle(t)
	boot, err := f.s.Operator(f.ctx, identity.OperatorRequest{Action: "bootstrap", Email: address})
	f.ok(err)
	_, err = f.finish("", f.begin("signup", "", boot.Grant, ""), boot.ID, "first")
	f.ok(err)
	sid := f.login(boot.ID, "first")
	self, err := f.s.Self(f.ctx, sid)
	f.ok(err)
	if !self.Admin {
		t.Fatal("missing operator provisioned role")
	}
	f.ok(f.s.RequestLink(f.ctx, "recovery", address, "", ""))
	f.sweep()
	if len(f.mail) > 0 {
		t.Fatal("administrator received mailbox recovery")
	}
	g := f.operator("recover-admin", boot.ID).Grant
	_, err = f.s.BeginPasskey(f.ctx, "signup", "", g, "")
	f.rejected(err)
	_, err = f.finish("", f.begin("recovery", "", g, ""), boot.ID, "replacement")
	f.ok(err)
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	f.login(boot.ID, "replacement")
	f.delivered("replaced")
	id := f.signup("regular@example.org", "other")
	_, err = f.s.Operator(f.ctx, identity.OperatorRequest{Action: "recover-admin", Account: id})
	f.rejected(err)
}

func TestSuspensionDeletionAndReregistration(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "old")
	sid := f.login(id, "old")
	f.operator("suspend", id)
	_, err := f.s.Self(f.ctx, sid)
	f.rejected(err)
	_, err = f.finish("", f.begin("login", "", "", ""), id, "old")
	f.rejected(err)
	f.ok(f.s.RequestLink(f.ctx, "recovery", address, "", ""))
	f.ok(f.s.RequestLink(f.ctx, "signup", address, "", ""))
	f.sweep()
	if len(f.mail) != 1 {
		t.Fatal("suspended address lost its reservation or authorized recovery")
	}
	f.operator("reinstate", id)
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	sid = f.login(id, "old")
	f.ok(f.s.EditProfile(f.ctx, sid, map[string]string{"nickname": "Mika"}))

	// Cross a cleanup batch boundary and verify that consent cannot survive
	// tombstoning as live authority or transfer to the next account.
	ids := make([]string, 23)
	tx := f.s.Begin(f.ctx)
	original, err := tx.Subject(id, "blog", true)
	f.ok(err)
	for i := range ids {
		ids[i] = fmt.Sprintf("app-%02d", i)
		f.ok(tx.Create(identity.Key("consent", id, ids[i]), []string{"email"}, time.Time{}))
	}
	f.ok(tx.Commit())
	f.s.ClientIDs = func() []string { return ids }
	f.operator("delete", id)
	_, err = f.s.Self(f.ctx, sid)
	f.rejected(err)
	_, err = f.s.Operator(f.ctx, identity.OperatorRequest{Action: "reinstate", Account: id})
	f.rejected(err)
	tombstone := map[string]any{}
	found, err := f.s.Begin(f.ctx).Get(identity.Key("account", id), &tombstone)
	f.ok(err)
	if !found || len(tombstone) != 1 || tombstone["ID"] != id || f.exists(identity.Key("profile", id)) {
		t.Fatal("deleted account retained personal data")
	}
	f.sweep()
	if !f.exists(identity.Key("purge", id)) {
		t.Fatal("expected another purge batch")
	}
	f.sweep()
	for _, client := range ids {
		if f.exists(identity.Key("consent", id, client)) {
			t.Fatal("unpurged consent", client)
		}
	}
	if f.exists(identity.Key("purge", id)) {
		t.Fatal("purge job never completed")
	}
	m := f.request("signup", address)
	g := f.verify(m)
	_, err = f.finish("", f.begin("signup", "", g, ""), m.Account, "old")
	f.rejected(err)
	_, err = f.finish("", f.begin("signup", "", g, ""), m.Account, "new")
	f.ok(err)
	tx = f.s.Begin(f.ctx)
	newSub, err := tx.Subject(m.Account, "blog", true)
	f.ok(err)
	kept, err := tx.Subject(id, "blog", false)
	f.ok(err)
	f.ok(tx.Commit())
	if id == m.Account || newSub == original || kept != original {
		t.Fatal("reused or erased a permanent identifier")
	}
}

func TestSparseProfile(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	sid := f.login(id, "key")
	k := identity.Key("profile", id)
	if f.exists(k) {
		t.Fatal("profile created at signup")
	}
	for field, value := range map[string]string{"name": "Mika", "preferred_username": "mika", "picture": "http://example.org/image", "nickname": "line\nbreak", "zoneinfo": "Unknown/City", "locale": "!"} {
		f.rejected(f.s.EditProfile(f.ctx, sid, map[string]string{field: value}))
	}
	f.ok(f.s.EditProfile(f.ctx, sid, map[string]string{"nickname": "Mika", "zoneinfo": "Asia/Kathmandu", "locale": "fr-CA", "picture": "https://example.org/photo"}))
	self, err := f.s.Self(f.ctx, sid)
	f.ok(err)
	if len(self.Profile) != 4 || self.Profile["nickname"] != "Mika" {
		t.Fatal("profile did not preserve the supplied nonempty fields")
	}
	f.ok(f.s.EditProfile(f.ctx, sid, map[string]string{"nickname": ""}))
	if f.exists(k) {
		t.Fatal("empty profile retained")
	}
}

func TestLegacyUsernameRemovedOnAccountRead(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	sid := f.login(id, "key")
	k := identity.Key("profile", id)
	for _, fields := range []map[string]string{
		{"preferred_username": "old"},
		{"preferred_username": "old", "locale": "pt-BR"},
	} {
		tx := f.s.Begin(f.ctx)
		f.ok(tx.Create(k, fields, time.Time{}))
		f.ok(tx.Commit())
		self, err := f.s.Self(f.ctx, sid)
		f.ok(err)
		var stored map[string]string
		found, err := f.s.Begin(f.ctx).Get(k, &stored)
		f.ok(err)
		if found != (fields["locale"] != "") || len(self.Profile) != len(fields)-1 || len(stored) != len(self.Profile) ||
			self.Profile["locale"] != fields["locale"] || stored["locale"] != fields["locale"] {
			t.Fatal("legacy profile not retired correctly")
		}
	}
}

func TestMailFailureBackoffAndSignIn(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "key")
	f.outage = true
	f.ok(f.s.RequestLink(f.ctx, "signup", "other@example.org", "", ""))
	f.now = f.now.Add(time.Second)
	if err := f.s.Sweep(f.ctx, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("missing delivery failure", err)
	}
	f.login(id, "key")
	f.outage = false
	f.sweep()
	if len(f.mail) != 1 {
		t.Fatal("premature mail retry")
	}
	f.now = f.now.Add(f.s.RetryInterval)
	m := f.delivered("signup")
	if m.Address != "other@example.org" || m.Token == "" {
		t.Fatal("retry lost intended recipient or link")
	}
	f.sweep()
	if len(f.mail) != 2 {
		t.Fatal("acknowledged delivery attempted twice")
	}
}

func TestDeadlinesWithoutCleanup(t *testing.T) {
	f := newLifecycle(t)
	m := f.request("signup", address)
	f.now = m.Deadline
	_, err := f.s.Verify(f.ctx, "signup", m.Token)
	f.rejected(err)
	g := f.verify(f.request("signup", address))
	f.now = f.now.Add(f.s.GrantTTL)
	_, err = f.s.BeginPasskey(f.ctx, "signup", "", g, "")
	f.rejected(err)
	id := f.signup(address, "key")
	c := f.begin("login", "", "", "")
	f.now = f.now.Add(f.s.ChallengeTTL)
	_, err = f.finish("", c, id, "key")
	f.rejected(err)

	f.s.Idle = 10 * time.Second
	f.s.Lifetime = 25 * time.Second
	idle := f.login(id, "key")
	active := f.login(id, "key")
	f.s.Idle = time.Hour
	f.s.Lifetime = 24 * time.Hour
	start := f.now
	f.now = start.Add(9 * time.Second)
	_, err = f.s.Self(f.ctx, active)
	f.ok(err)
	f.now = start.Add(10 * time.Second)
	_, err = f.s.Self(f.ctx, idle)
	f.rejected(err)
	for _, elapsed := range []time.Duration{18 * time.Second, 24 * time.Second} {
		f.now = start.Add(elapsed)
		_, err = f.s.Self(f.ctx, active)
		f.ok(err)
	}
	f.now = start.Add(25 * time.Second)
	_, err = f.s.Self(f.ctx, active)
	f.rejected(err)
	fresh := f.login(id, "key")
	f.now = f.now.Add(26 * time.Second)
	_, err = f.s.Self(f.ctx, fresh)
	f.ok(err)
	f.ok(f.s.Logout(f.ctx, fresh))
	_, err = f.s.Self(f.ctx, fresh)
	f.rejected(err)
}
