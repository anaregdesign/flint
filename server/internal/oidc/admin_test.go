package oidc

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/outbound"
)

// Exercise administration and the protocol on independent replicas. The
// caller of AdminClient owns authentication, auditing and the final commit.
func (f *fixture) admin() *Server {
	f.t.Helper()
	s, err := New(f.s, f.clients, f.keys)
	must(f.t, err)
	return s
}

func (f *fixture) change(s *Server, cmd ClientCommand) ClientResult {
	f.t.Helper()
	tx := f.s.Begin(f.t.Context())
	result, err := s.AdminClient(f.t.Context(), tx, cmd)
	must(f.t, err)
	must(f.t, tx.Commit())
	return result
}

func (f *fixture) reject(s *Server, cmd ClientCommand, want error) {
	f.t.Helper()
	result, err := s.AdminClient(f.t.Context(), f.s.Begin(f.t.Context()), cmd)
	if !errors.Is(err, want) || result.ClientSecret != "" || result.Client.ClientID != "" {
		f.t.Fatalf("action %q returned %v, expected %v and no client data", cmd.Action, err, want)
	}
}

func (f *fixture) inventory(s *Server) ClientOverview {
	f.t.Helper()
	tx := f.s.Begin(f.t.Context())
	result, err := s.AdminClients(tx)
	must(f.t, err)
	must(f.t, tx.Commit())
	return result
}

func registration() *ClientRegistration {
	return &ClientRegistration{
		Approved: true, ClientName: "Reader", SectorOwner: "team", RedirectURIs: []string{"https://group.example/reader"},
		Scopes: []string{"openid", "email", "profile"}, Claims: []string{"nickname"}, FirstParty: true, TokenEndpointAuthMethod: secretBasic,
	}
}

func (f *fixture) exchangeBasic(view ClientView, password, code string) *httptest.ResponseRecorder {
	f.t.Helper()
	q := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {view.RedirectURIs[0]}, "code_verifier": {verifier}}
	req := httptest.NewRequest("POST", "/token", strings.NewReader(q.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(view.ClientID, url.QueryEscape(password))
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func TestLiveSecretAndOptimisticVersion(t *testing.T) {
	f := setup(t)
	s := f.admin()
	r := registration()
	create := ClientCommand{Action: "create", ClientID: "reader", Registration: r}
	first := f.change(s, create)
	if first.Client.Version != "1" || !first.Client.Enabled || len(first.ClientSecret) != 43 || first.Client.Sector != "group.example" {
		t.Fatal("unexpected initial registration")
	}
	f.reject(s, create, identity.ErrConflict)
	q := f.params("blog")
	q.Set("client_id", "reader")
	q.Set("redirect_uri", r.RedirectURIs[0])
	code := func() string {
		t.Helper()
		return location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("code")
	}
	access := data(t, f.exchangeBasic(first.Client, first.ClientSecret, f.approveCode(q)), 200)["access_token"].(string)
	before := data(t, f.info(access), 200)
	if before["nickname"] != "Test" || before["email"] != nil {
		t.Fatal("unexpected original grant")
	}
	pending := code()
	rotate := ClientCommand{Action: "rotate", ClientID: "reader", Version: first.Client.Version}
	loser := f.s.Begin(t.Context())
	_, err := s.AdminClient(t.Context(), loser, rotate)
	must(t, err)
	second := f.change(s, rotate)
	if second.ClientSecret == "" || second.ClientSecret == first.ClientSecret || second.Client.Version != "2" || !errors.Is(loser.Commit(), identity.ErrConflict) {
		t.Fatal("rotation did not have exactly one winner")
	}
	f.reject(s, rotate, identity.ErrConflict)
	data(t, f.exchangeBasic(second.Client, first.ClientSecret, pending), 401)
	data(t, f.exchangeBasic(second.Client, second.ClientSecret, pending), 400)
	data(t, f.info(access), 200)

	r.ClientName, r.Claims = "Reader 2", []string{"email"}
	edited := f.change(s, ClientCommand{Action: "edit", ClientID: "reader", Version: second.Client.Version, Registration: r})
	if edited.ClientSecret != "" || edited.Client.Version != "3" {
		t.Fatal("ordinary edit exposed a secret or failed to increment the version")
	}
	if after := data(t, f.info(access), 200); len(after) != 1 || after["sub"] != before["sub"] {
		t.Fatal("older grant gained new claims or lost its subject")
	}
	newAccess := data(t, f.exchangeBasic(edited.Client, second.ClientSecret, f.approveCode(q)), 200)["access_token"].(string)
	if after := data(t, f.info(newAccess), 200); len(after) != 2 || after["email"] == nil || after["sub"] != before["sub"] {
		t.Fatal("new grant did not reflect the live edit")
	}
	consents := data(t, f.do("GET", "/api/consents", "first", nil), 200)["clients"].([]any)
	if len(consents) != 1 || consents[0].(map[string]any)["client_name"] != "Reader 2" {
		t.Fatal("consent view did not use live policy")
	}
	overview := f.inventory(s)
	b, err := json.Marshal(overview)
	must(t, err)
	for _, sensitive := range []string{"client_secret_sha256", digest(secret), first.ClientSecret, second.ClientSecret, digest(second.ClientSecret), "PRIVATE KEY"} {
		if strings.Contains(string(b), sensitive) {
			t.Fatal("sensitive data in client inventory")
		}
	}
	if len(overview.Keys) != 1 || overview.Keys[0].Kid != "one" || !overview.Keys[0].Active || overview.Keys[0].Alg != "RS256" || overview.Keys[0].KeepUntil != nil {
		t.Fatal("wrong issuer key metadata")
	}
	tx := f.s.Begin(t.Context())
	var p policy
	found, err := tx.Get(policyKey, &p)
	must(t, err)
	must(t, tx.Commit())
	stored, err := json.Marshal(p)
	must(t, err)
	if !found || strings.Contains(string(stored), second.ClientSecret) || p.Clients["reader"].Managed.SecretHash != digest(second.ClientSecret) {
		t.Fatal("policy must persist only the active digest")
	}
}

func TestClientEpochAndSubjectContinuity(t *testing.T) {
	f := setup(t)
	s := f.admin()
	issue := func(id string) string {
		return data(t, f.redeem(id, f.code(id, "openid"), verifier, ""), 200)["access_token"].(string)
	}
	access, other := issue("blog"), issue("partner")
	sub := data(t, f.info(access), 200)["sub"]
	pending := f.code("blog", "openid")
	q := f.params("blog")
	q.Set("prompt", "consent")
	pause := f.do("GET", "/authorize?"+q.Encode(), "first", nil)
	flow := location(t, pause).Query().Get("flow")
	cookie := pause.Result().Cookies()[0]
	data(t, f.do("GET", "/api/consent?flow="+flow, "first", nil, cookie), 200)
	f.change(s, ClientCommand{Action: "revoke", ClientID: "blog", Version: "1"})
	data(t, f.do("GET", "/api/consent?flow="+flow, "first", nil, cookie), 400)
	data(t, f.info(access), 401)
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	fresh := issue("blog")
	pending = f.code("blog", "openid")
	f.change(s, ClientCommand{Action: "disable", ClientID: "blog", Version: "2"})
	data(t, f.info(fresh), 401)
	data(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil), 400)
	r := registration()
	r.RedirectURIs = f.doc.Clients[0].Redirects
	edited := f.change(s, ClientCommand{Action: "edit", ClientID: "blog", Version: "3", Registration: r})
	if edited.Client.Enabled {
		t.Fatal("edit re-enabled a disabled client")
	}
	f.change(s, ClientCommand{Action: "enable", ClientID: "blog", Version: "4"})
	f.handler = f.open()
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	data(t, f.info(access), 401)
	data(t, f.info(fresh), 401)
	data(t, f.info(other), 200)
	if data(t, f.info(issue("blog")), 200)["sub"] != sub {
		t.Fatal("client administration changed the pairwise subject")
	}
}

func TestWebManagedFileFence(t *testing.T) {
	f := setup(t)
	s := f.admin()
	rotated := f.change(s, ClientCommand{Action: "rotate", ClientID: "blog", Version: "1"})
	f.change(s, ClientCommand{Action: "create", ClientID: "reader", Registration: registration()})
	f.change(s, ClientCommand{Action: "disable", ClientID: "reader", Version: "1"})
	stale := f.s.Begin(t.Context())
	_, err := s.AdminClient(t.Context(), stale, ClientCommand{Action: "enable", ClientID: "reader", Version: "2"})
	must(t, err)
	f.doc.Revision++
	f.doc.Clients[2].Name = "Revised partner"
	f.setKeys(2, "two", f.clientKey, f.key)
	f.handler = f.open()
	if !errors.Is(stale.Commit(), identity.ErrConflict) || !errors.Is(s.Ready(t.Context()), errPolicy) {
		t.Fatal("stale replica or stale write survived file change")
	}
	s = f.admin()
	tx := f.s.Begin(t.Context())
	ids, err := s.ClientIDsTx(tx)
	must(t, err)
	must(t, tx.Commit())
	if !slices.Equal(ids, []string{"blog", "jwt", "partner", "reader", "social"}) {
		t.Fatal("missing disabled client during cleanup", ids)
	}
	o := f.inventory(s)
	if o.Clients[2].ClientName != "Revised partner" || o.Clients[3].Enabled || o.Clients[3].Version != "2" {
		t.Fatal("live registry regressed on restart")
	}
	i := slices.IndexFunc(o.Keys, func(k KeyView) bool { return k.Kid == "one" })
	if i < 0 || o.Keys[i].Active || o.Keys[i].KeepUntil == nil || !o.Keys[i].KeepUntil.Equal(f.now.Add(f.s.IDTokenTTL)) {
		t.Fatal("issuer key retention metadata was lost")
	}
	code := f.code("blog", "openid")
	data(t, f.redeem("blog", code, verifier, ""), 401)
	data(t, f.exchangeBasic(rotated.Client, rotated.ClientSecret, code), 200)
	f.doc.Revision++
	rejectFile := func() {
		t.Helper()
		writeJSON(t, f.clients, f.doc)
		if _, err := New(f.s, f.clients, f.keys); !errors.Is(err, errPolicy) {
			t.Fatalf("file replaced a Web-managed client: %v", err)
		}
	}
	f.doc.Clients[0].Enabled = false
	rejectFile()
	f.doc.Clients[0].Enabled = true
	row := *f.doc.Clients[0]
	row.ID = "reader"
	f.doc.Clients = append(f.doc.Clients, &row)
	rejectFile()
}

func TestFileDisablementSurvivesReenable(t *testing.T) {
	f := setup(t)
	issue := func() string {
		return data(t, f.redeem("blog", f.code("blog", "openid"), verifier, ""), 200)["access_token"].(string)
	}
	raw := issue()
	sub := data(t, f.info(raw), 200)["sub"]
	for _, enabled := range []bool{false, true} {
		f.doc.Revision++
		f.doc.Clients[0].Enabled = enabled
		f.handler = f.open()
		data(t, f.info(raw), 401)
	}
	if data(t, f.info(issue()), 200)["sub"] != sub {
		t.Fatal("file re-enablement changed the pairwise subject")
	}
}

func TestUpgradeFileOnlyPolicy(t *testing.T) {
	f := setup(t)
	issue := func(id string) string {
		return data(t, f.redeem(id, f.code(id, "openid"), verifier, ""), 200)["access_token"].(string)
	}
	changed, disabled, continuous := issue("blog"), issue("partner"), issue("social")
	sub := data(t, f.info(changed), 200)["sub"]
	f.doc.Revision++
	f.doc.Clients[0].Name = "Revised"
	f.doc.Clients[2].Enabled = false
	f.handler = f.open()

	// Keep the current grant format while testing a registry migration.
	// Recreate a pre-administration policy with an untagged fingerprint
	// and no stored client epochs. The old reader only checked policyID.
	tx := f.s.Begin(t.Context())
	var legacy policy
	_, err := tx.Get(policyKey, &legacy)
	must(t, err)
	legacy.ClientsHash = strings.TrimPrefix(legacy.ClientsHash, registryFormat)
	row := legacy.Clients["partner"]
	row.Epoch = 0
	legacy.Clients["partner"] = row
	must(t, tx.Put(policyKey, legacy, time.Time{}))
	must(t, tx.Commit())
	f.doc.Clients[0].Name = "Unapproved"
	writeJSON(t, f.clients, f.doc)
	if _, err = New(f.s, f.clients, f.keys); !errors.Is(err, errPolicy) {
		t.Fatalf("migration bypassed file identity check: %v", err)
	}
	f.doc.Clients[0].Name = "Revised"
	f.handler = f.open()
	stale := &Server{s: f.s, policy: legacy.policyID}
	if !errors.Is(stale.Ready(t.Context()), errPolicy) {
		t.Fatal("legacy policy fingerprint still accepted")
	}
	data(t, f.info(changed), 401)
	data(t, f.info(continuous), 200)
	fresh := issue("blog")
	f.doc.Revision++
	f.doc.Clients[2].Enabled = true
	f.handler = f.open()
	data(t, f.info(disabled), 401)
	if data(t, f.info(fresh), 200)["sub"] != sub {
		t.Fatal("upgrade changed the pairwise subject")
	}
}

func TestSectorApprovalAndAuthTransitions(t *testing.T) {
	f := setup(t)
	s := f.admin()
	r := registration()
	cmd := ClientCommand{Action: "create", ClientID: "reader", Registration: r}
	for _, mutate := range []func(*ClientRegistration){
		func(r *ClientRegistration) { r.Approved = false },
		func(r *ClientRegistration) { r.SectorOwner = "other" },
		func(r *ClientRegistration) { r.RedirectURIs = []string{"http://group.example"} },
		func(r *ClientRegistration) { r.SectorIdentifierURI = "https://127.0.0.1/manifest" },
		func(r *ClientRegistration) { r.Scopes = []string{"openid"} },
		func(r *ClientRegistration) { r.Scopes = []string{"openid email profile"} },
		func(r *ClientRegistration) { r.Claims = []string{"preferred_username"} },
		func(r *ClientRegistration) { r.JWKS = &keySet{} },
		func(r *ClientRegistration) { r.TokenEndpointAuthMethod = privateJWT },
	} {
		bad := cmd
		bad.Registration = registration()
		mutate(bad.Registration)
		f.reject(s, bad, identity.ErrInvalid)
	}
	for _, raw := range []string{
		`{"action":"create","ACTION":"edit"}`, `{"version":"1","verſion":"2"}`,
		`{"registration":{"client_secret_sha256":"invalid"}}`,
		`{"registration":{"sector_identifier_uri":null}}`,
		`{"registration":{"jwks":{"keys":[{"d":"private"}]}}}`,
	} {
		if StrictJSON([]byte(raw), new(ClientCommand)) {
			t.Fatal("ambiguous or private field accepted")
		}
	}
	f.change(s, ClientCommand{Action: "disable", ClientID: "partner", Version: "1"})
	r.RedirectURIs = []string{"https://other.example/reader"}
	f.reject(s, cmd, identity.ErrInvalid)
	cmd.Action, cmd.ClientID, cmd.Version = "edit", "blog", "1"
	r.SectorOwner = "other"
	f.reject(s, cmd, identity.ErrInvalid)
	r.SectorOwner, r.RedirectURIs = "team", f.doc.Clients[0].Redirects
	r.TokenEndpointAuthMethod = privateJWT
	r.JWKS = &keySet{Keys: []jwk{public("reader", &f.clientKey.PublicKey)}}
	switched := f.change(s, cmd)
	if switched.ClientSecret != "" || switched.Client.JWKS == nil {
		t.Fatal("expected only public client verification keys")
	}
	f.reject(s, ClientCommand{Action: "rotate", ClientID: "blog", Version: "2"}, identity.ErrInvalid)
	code := f.code("blog", "openid")
	data(t, f.redeem("blog", code, verifier, ""), 401)
	ring := signingKeys{active: "reader", private: f.clientKey}
	jwt, err := ring.sign(map[string]any{"iss": "blog", "sub": "blog", "aud": issuer + "/token", "jti": identity.Random(), "exp": f.now.Add(time.Minute).Unix()})
	must(t, err)
	data(t, f.redeem("blog", code, verifier, jwt), 200)
	cmd.Version = "2"
	r.TokenEndpointAuthMethod, r.JWKS = secretBasic, nil
	basic := f.change(s, cmd)
	if len(basic.ClientSecret) != 43 || basic.Client.JWKS != nil {
		t.Fatal("switch to Basic must generate a fresh secret")
	}
	code = f.code("blog", "openid")
	data(t, f.redeem("blog", code, verifier, ""), 401)
	data(t, f.exchangeBasic(basic.Client, basic.ClientSecret, code), 200)
}

func TestManifestAddressBoundaryAndCounterLimits(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "192.168.1.1", "169.254.169.254", "::ffff:127.0.0.1", "::1", "fd00::1", "2002::1", "2001:db8::1", "64:ff9b::a00:1"} {
		if outbound.Public(netip.MustParseAddr(s)) {
			t.Fatalf("non-public endpoint %s accepted", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !outbound.Public(netip.MustParseAddr(s)) {
			t.Fatalf("public endpoint %s rejected", s)
		}
	}
	for _, a := range []approval{{Version: ^uint64(0)}, {Epoch: ^uint64(0)}} {
		before := a
		if a.advance(true) || a != before {
			t.Fatal("counter overflow must fail atomically")
		}
	}
}

func TestRetireUsernameFromRegistryAndGrants(t *testing.T) {
	f := setup(t)
	f.change(f.admin(), ClientCommand{Action: "create", ClientID: "reader", Registration: registration()})
	q := f.params("blog")
	q.Set("scope", "openid profile")
	access := data(t, f.redeem("blog", f.approveCode(q), verifier, ""), 200)["access_token"].(string)
	pending := f.code("blog", "openid profile")

	// Reconstruct a v1 registry containing the old claim in both a pinned
	// file entry and a Web-managed registration, keeping a current-format grant.
	tx := f.s.Begin(t.Context())
	var p policy
	_, err := tx.Get(policyKey, &p)
	must(t, err)
	p.Clients["reader"].Managed.Claims = []string{"preferred_username", "nickname"}
	f.doc.Clients[0].Claims = append(f.doc.Clients[0].Claims, "preferred_username")
	p.ClientsHash = "registry-v1:" + fingerprint(f.doc)
	blog := p.Clients["blog"]
	baseline := *f.doc.Clients[0]
	baseline.Enabled = false
	blog.Hash = fingerprint(baseline)
	p.Clients["blog"] = blog
	must(t, tx.Put(policyKey, p, time.Time{}))
	key := identity.Key("token", access)
	var token tokenRecord
	_, err = tx.Get(key, &token)
	must(t, err)
	token.Grant.Claims = append(token.Grant.Claims, "preferred_username")
	must(t, tx.Put(key, token, token.Expires))
	profile := identity.Key("profile", "a")
	_, err = tx.Get(profile, nil)
	must(t, err)
	must(t, tx.Put(profile, map[string]string{"nickname": "Test", "preferred_username": "old"}, time.Time{}))
	connection, err := tx.Connection("a", "blog")
	must(t, err)
	connection.Claims = append(connection.Claims, "preferred_username")
	must(t, tx.Put(identity.Key("consent", "a", "blog"), connection, time.Time{}))
	must(t, tx.Create(identity.Key("consent", "a", "reader"), []string{"preferred_username"}, time.Time{}))
	must(t, tx.Commit())

	f.handler = f.open()
	stale := &Server{s: f.s, policy: p.policyID}
	if !errors.Is(stale.Ready(t.Context()), errPolicy) {
		t.Fatal("old replica still authorized")
	}
	inventory := f.inventory(f.admin()) // reopening must not advance versions again
	for _, c := range inventory.Clients {
		if slices.Contains(c.Claims, "preferred_username") || (c.ClientID == "blog" || c.ClientID == "reader") && c.Version != "2" {
			t.Fatal("registration was not migrated exactly once", c.ClientID)
		}
	}
	for _, path := range []string{"/.well-known/openid-configuration", "/api/consents"} {
		w := f.do("GET", path, "first", nil)
		if w.Code != 200 || strings.Contains(w.Body.String(), "preferred_username") || strings.Contains(w.Body.String(), "reader") {
			t.Fatal("unexpected discovery or consent response", w.Body)
		}
	}
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	info := data(t, f.info(access), 200)
	if info["nickname"] != "Test" || info["preferred_username"] != nil {
		t.Fatal("unexpected legacy token disclosure")
	}
	f.doc.Revision++
	f.doc.Clients[1].Claims = []string{"preferred_username"}
	writeJSON(t, f.clients, f.doc)
	if _, err := New(f.s, f.clients, f.keys); !errors.Is(err, errClients) {
		t.Fatalf("new retired claim in file was accepted: %v", err)
	}
}
