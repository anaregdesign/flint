package oidc

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func createOwned() OwnClientCommand {
	return OwnClientCommand{Action: "create", Registration: &OwnClientRegistration{
		ClientName: "Reader", RedirectURIs: []string{"https://app.example/callback"},
	}}
}

func (f *fixture) own(s *Server, account string, cmd OwnClientCommand) ClientResult {
	f.t.Helper()
	tx := f.s.Begin(f.t.Context())
	result, err := s.OwnClient(tx, account, cmd)
	must(f.t, err)
	must(f.t, tx.Commit())
	return result
}

func (f *fixture) rejectOwned(s *Server, account string, cmd OwnClientCommand, want error) {
	f.t.Helper()
	result, err := s.OwnClient(f.s.Begin(f.t.Context()), account, cmd)
	if !errors.Is(err, want) || result.ClientSecret != "" || result.Client.ClientID != "" {
		f.t.Fatalf("action %q: got %v, expected %v and no client data", cmd.Action, err, want)
	}
}

func (f *fixture) ownViews(s *Server, account string) []ClientView {
	f.t.Helper()
	tx := f.s.Begin(f.t.Context())
	views, err := s.OwnClients(tx, account)
	must(f.t, err)
	must(f.t, tx.Commit())
	return views
}

func TestOwnedClientGrantsAndRotation(t *testing.T) {
	f := setup(t)
	s := f.admin()
	created := f.own(s, "a", createOwned())
	v := created.Client
	if !v.Enabled || v.Version != "1" || !v.SelfService || v.Owner != "" || v.FirstParty ||
		!slices.Equal(v.Scopes, []string{"openid"}) || len(v.Claims) != 0 || v.TokenEndpointAuthMethod != secretBasic ||
		len(v.ClientID) != 43 || len(created.ClientSecret) != 43 || v.ClientID == created.ClientSecret {
		t.Fatal("invalid self-service profile or credentials")
	}
	q := f.params("blog")
	q.Set("client_id", v.ClientID)
	q.Set("redirect_uri", v.RedirectURIs[0])
	for _, scope := range []string{"openid email", "openid profile", "openid offline_access", "openid api"} {
		q.Set("scope", scope)
		if location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error") != "invalid_scope" {
			t.Fatalf("unapproved scope %q", scope)
		}
	}
	q.Set("scope", "openid")
	access := data(t, f.exchangeBasic(v, created.ClientSecret, f.approveCode(q)), 200)["access_token"].(string)
	info := data(t, f.info(access), 200)
	other := f.token("blog", f.code("blog", "openid"))
	if len(info) != 1 || info["sub"] == nil || info["sub"] != data(t, f.info(other), 200)["sub"] {
		t.Fatal("self-service must return exactly the same public subject")
	}
	code := func() string {
		t.Helper()
		return location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("code")
	}
	pending := code()
	rotate := OwnClientCommand{Action: "rotate", ClientID: v.ClientID, Version: "1"}
	stale := f.s.Begin(t.Context())
	_, err := s.OwnClient(stale, "a", rotate)
	must(t, err)
	rotated := f.own(s, "a", rotate)
	if rotated.Client.Version != "2" || rotated.ClientSecret == "" || rotated.ClientSecret == created.ClientSecret ||
		!errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("rotation must have a single winner and an independent secret")
	}
	f.rejectOwned(s, "a", rotate, identity.ErrConflict)
	data(t, f.info(access), 401)
	data(t, f.exchangeBasic(v, rotated.ClientSecret, pending), 400)
	fresh := code()
	data(t, f.exchangeBasic(v, created.ClientSecret, fresh), 401)
	newAccess := data(t, f.exchangeBasic(v, rotated.ClientSecret, fresh), 200)["access_token"].(string)
	revoked := f.own(s, "a", OwnClientCommand{Action: "revoke", ClientID: v.ClientID, Version: "2"})
	if revoked.ClientSecret != "" || revoked.Client.Version != "3" || !revoked.Client.Enabled {
		t.Fatal("wrong revocation result")
	}
	data(t, f.info(newAccess), 401)
	data(t, f.info(other), 200)
}

func TestOwnedClientBoundariesAndLifetime(t *testing.T) {
	f := setup(t)
	s := f.admin()
	const account = "other-internal-account"
	tx := f.s.Begin(t.Context())
	must(t, tx.Create(identity.Key("account", account), identity.Account{ID: account, Status: "active"}, time.Time{}))
	must(t, tx.Commit())
	created := f.own(s, account, createOwned())
	id := created.Client.ClientID
	views := f.ownViews(s, account)
	if len(views) != 1 || views[0].ClientID != id || len(f.ownViews(s, "a")) != 0 {
		t.Fatal("owner inventory crossed an account boundary")
	}
	for _, value := range []any{created.Client, views, f.inventory(s)} {
		serialized, err := json.Marshal(value)
		must(t, err)
		for _, forbidden := range []string{account, created.ClientSecret, digest(created.ClientSecret), "client_secret_sha256"} {
			if strings.Contains(string(serialized), forbidden) {
				t.Fatal("sensitive data leaked through inventory")
			}
		}
	}
	for _, target := range []string{id, "blog", "missing"} {
		for _, action := range []string{"rotate", "revoke", "disable"} {
			f.rejectOwned(s, "a", OwnClientCommand{Action: action, ClientID: target, Version: "1"}, identity.ErrUnauthorized)
		}
	}
	f.reject(s, ClientCommand{Action: "rotate", ClientID: id, Version: "1"}, identity.ErrInvalid)
	f.reject(s, ClientCommand{Action: "edit", ClientID: id, Version: "1", Registration: registration()}, identity.ErrInvalid)
	r := registration()
	r.ResourceClientID = id
	f.reject(s, ClientCommand{Action: "create", ClientID: "api-client", Registration: r}, identity.ErrInvalid)
	disabled := f.own(s, account, OwnClientCommand{Action: "disable", ClientID: id, Version: "1"})
	if disabled.Client.Enabled || disabled.ClientSecret != "" {
		t.Fatal("invalid disablement")
	}
	for _, action := range []string{"enable", "rotate", "edit", "delete"} {
		f.rejectOwned(s, account, OwnClientCommand{Action: action, ClientID: id, Version: "2"}, identity.ErrInvalid)
	}
	other := f.own(s, "a", createOwned())
	another := f.own(s, account, createOwned())
	must(t, f.s.InitAdminCount(t.Context()))
	must(t, f.s.ReconcileJobs(t.Context()))
	must(t, f.s.FinishBootstrap(t.Context()))
	f.s.DisableOwnedClientsTx = nil
	s, err := OpenReplica(t.Context(), f.s, f.clients, f.keys)
	must(t, err)
	enable := ClientCommand{Action: "enable", ClientID: id, Version: "2"}
	reenable := f.s.Begin(t.Context())
	_, err = s.AdminClient(reenable, enable)
	must(t, err)
	create := f.s.Begin(t.Context())
	_, err = s.OwnClient(create, account, createOwned())
	must(t, err)
	_, err = f.s.Operator(t.Context(), identity.OperatorRequest{Action: "suspend", Account: account})
	must(t, err)
	if !errors.Is(reenable.Commit(), identity.ErrConflict) || !errors.Is(create.Commit(), identity.ErrConflict) {
		t.Fatal("stale client mutation survived owner suspension")
	}
	f.reject(s, enable, identity.ErrUnauthorized)
	f.rejectOwned(s, account, createOwned(), identity.ErrUnauthorized)
	_, err = f.s.Operator(t.Context(), identity.OperatorRequest{Action: "reinstate", Account: account})
	must(t, err)
	after := f.ownViews(s, account)
	if len(after) != 2 || after[0].Enabled || after[1].Enabled || after[0].Version != "2" || after[1].Version != "2" {
		t.Fatal("reinstatement reactivated clients or changed a disabled registration")
	}
	if got := f.ownViews(s, "a"); len(got) != 1 || !got[0].Enabled || got[0].ClientID != other.Client.ClientID {
		t.Fatal("suspension changed an unrelated account's clients")
	}
	if !f.change(s, enable).Client.Enabled {
		t.Fatal("operator unable to enable the active owner's app")
	}
	tx = f.s.Begin(t.Context())
	p, live, err := s.current(tx)
	must(t, err)
	must(t, tx.Commit())
	if live[id].epoch != 1 || live[another.Client.ClientID].epoch != 1 ||
		p.Clients[id].Managed.SecretHash != digest(created.ClientSecret) {
		t.Fatal("disablement did not preserve credentials and revoke both clients")
	}
}

func TestOwnedClientRegistrationValidation(t *testing.T) {
	f := setup(t)
	s := f.admin()
	for _, raw := range []string{
		`{"registration":{"owner":"team"}}`, `{"registration":{"selfOwner":"a"}}`,
		`{"registration":{"first_party":true}}`, `{"registration":{"approved":true}}`,
		`{"registration":{"claims":["email"]}}`, `{"registration":{"scopes":["openid"]}}`,
		`{"registration":{"events_uri":"https://app.example/hook"}}`, `{"registration":{"allow_refresh":true}}`,
		`{"registration":{"client_secret":"present"}}`, `{"registration":{"jwks":{}}}`,
		`{"registration":{"token_endpoint_auth_method":"none"}}`, `{"registration":{"resource_client_id":"blog"}}`,
	} {
		if StrictJSON([]byte(raw), new(OwnClientCommand)) {
			t.Fatalf("unexpected registration input accepted: %s", raw)
		}
	}
	for _, name := range []string{"", " ", " Name", "Name ", "A\nB", "A\u202eB", strings.Repeat("名", 27)} {
		cmd := createOwned()
		cmd.Registration.ClientName = name
		f.rejectOwned(s, "a", cmd, identity.ErrInvalid)
	}
	for _, uri := range []string{
		"http://app.example/cb", "https://app.example/cb#frag", "https://app.example/cb?x=1", "https://app.example/cb?",
		"https://app.example/*", "https://user@app.example/cb", "https://*.example/cb", "https://ID.EXAMPLE:8443/cb",
		"https://127.0.0.1/cb", "https://127.1/cb", "https://0x7f000001/cb", "https://[::1]/cb",
		"https://例.example/cb", "https://app.example/" + strings.Repeat("x", 493),
	} {
		cmd := createOwned()
		cmd.Registration.RedirectURIs = []string{uri}
		f.rejectOwned(s, "a", cmd, identity.ErrInvalid)
	}
	for _, cmd := range []OwnClientCommand{
		{Action: "create"}, {Action: "create", ClientID: "blog", Registration: createOwned().Registration},
		{Action: "create", Version: "1", Registration: createOwned().Registration},
		{Action: "create", Registration: &OwnClientRegistration{ClientName: "Reader"}},
		{Action: "create", Registration: &OwnClientRegistration{ClientName: "Reader", RedirectURIs: []string{"https://a.example", "https://b.example"}}},
		{Action: "rotate", ClientID: "blog", Version: "1", Registration: createOwned().Registration},
	} {
		f.rejectOwned(s, "a", cmd, identity.ErrInvalid)
	}
	cmd := createOwned()
	cmd.Registration.ClientName = strings.Repeat("名", 26) + "AB"
	cmd.Registration.RedirectURIs = []string{"https://app.example/" + strings.Repeat("x", 492)}
	f.own(s, "a", cmd)
}

func TestOwnedClientAdmissionLimits(t *testing.T) {
	f := setup(t)
	s := f.admin()
	first := f.own(s, "a", createOwned())
	f.own(s, "a", OwnClientCommand{Action: "disable", ClientID: first.Client.ClientID, Version: "1"})
	for range 3 {
		f.own(s, "a", createOwned())
	}
	stale := f.s.Begin(t.Context())
	_, err := s.OwnClient(stale, "a", createOwned())
	must(t, err)
	f.own(s, "a", createOwned())
	if !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("concurrent creates both succeeded at admission boundary")
	}
	f.rejectOwned(s, "a", createOwned(), identity.ErrLimited)

	p := policy{Clients: map[string]approval{}}
	for i := range 64 {
		id := strconv.Itoa(i)
		p.Clients[id] = approval{SelfOwner: id}
	}
	must(t, p.checkCapacity("a"))
	p.Clients["next"] = approval{SelfOwner: "next"}
	if !errors.Is(p.checkCapacity("a"), identity.ErrLimited) {
		t.Fatal("issuer registration limit was not enforced")
	}
	delete(p.Clients, "next")
	base, err := json.Marshal(p)
	must(t, err)
	p.Active = strings.Repeat("x", 128<<10-len(base))
	must(t, p.checkCapacity("a"))
	p.Active += "x"
	if !errors.Is(p.checkCapacity("a"), identity.ErrLimited) {
		t.Fatal("shared policy byte budget was not enforced")
	}
}
