package httpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
)

// A failed policy write must never return or automatically regenerate a secret.
type ambiguousClientWrite struct {
	identity.Store
	attempts int
}

func (s *ambiguousClientWrite) Apply(ctx context.Context, batch []identity.Change) error {
	for _, op := range batch {
		if op.Key == "oidc-policy" && op.Kind == "put" {
			s.attempts++
			return identity.ErrUnknown
		}
	}
	return s.Store.Apply(ctx, batch)
}

func TestSelfServiceClients(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	type principal struct{ id, cookie, revision string }
	seed := func() principal {
		t.Helper()
		u := principal{identity.Random(), identity.Random(), identity.Random()}
		tx := s.Begin(t.Context())
		now := s.Now()
		sess := identity.Session{ID: identity.Key("session", u.cookie), AccountID: u.id, History: s.History, AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
		check(tx.Create(identity.AccountRef(u.id), identity.Account{ID: u.id, Status: "active", Revision: u.revision}, time.Time{}))
		check(tx.Create(sess.ID, sess, now.Add(s.Idle)))
		check(tx.Commit())
		return u
	}
	owner, other := seed(), seed()
	proof := func(u principal) string {
		t.Helper()
		tx := s.Begin(t.Context())
		p := identity.Random()
		expiry := s.Now().Add(s.ProofTTL)
		check(tx.Create(identity.Key("proof", p), map[string]any{"Account": u.id, "Purpose": "reauth", "History": s.History, "Session": identity.Key("session", u.cookie), "Revision": u.revision, "Expires": expiry}, expiry))
		check(tx.Commit())
		return p
	}
	request := func(u principal, body, origin string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, s.Issuer+"/api/clients", strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if u.cookie != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: u.cookie})
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s expected %d, received %d", method, want, w.Code)
		}
		raw := w.Body.String()
		if strings.Contains(raw, owner.id) || strings.Contains(raw, other.id) || strings.Contains(raw, "client_secret_sha256") || ((want != 200 || method == "GET") && strings.Contains(raw, `"client_secret"`)) {
			t.Fatal("leaked credential or owner")
		}
		return raw
	}
	post := func(u principal, body string, want int) string { t.Helper(); return request(u, body, s.Issuer, want) }
	request(principal{}, "", "", 401)
	const create = `{"action":"create","proof":%q,"registration":{"client_name":"Example","redirect_uris":["https://app.example/cb"]}}`
	p := proof(owner)
	body := fmt.Sprintf(create, p)
	request(owner, body, "https://other.example", 403)
	post(other, body, 401)
	post(owner, fmt.Sprintf(create, ""), 401)
	for _, extra := range []string{`"owner":"staff"`, `"first_party":true`, `"claims":["email"]`, `"scopes":["openid","profile"]`, `"token_endpoint_auth_method":"none"`, `"events_uri":"https://app.example/subscribe"`, `"client_secret":"foo"`, `"Client_Name":"alias"`} {
		post(owner, strings.Replace(body, `"client_name":`, extra+`,"client_name":`, 1), 400)
	}
	var first oidc.ClientResult
	check(json.Unmarshal([]byte(post(owner, body, 200)), &first))
	if len(first.ClientSecret) != 43 || len(first.Client.ClientID) != 43 || !first.Client.SelfService || first.Client.TokenEndpointAuthMethod != "client_secret_basic" || strings.Join(first.Client.Scopes, " ") != "openid" {
		t.Fatal("unexpected client")
	}
	post(owner, body, 401)
	list := post(owner, "", 200)
	if !strings.Contains(list, first.Client.ClientID) || !strings.Contains(list, s.Issuer) || strings.Contains(list, "journal") || strings.Contains(list, first.ClientSecret) || strings.Contains(list, identity.Digest([]byte(first.ClientSecret))) {
		t.Fatal("unsafe inventory")
	}
	if strings.Contains(post(other, "", 200), first.Client.ClientID) {
		t.Fatal("another account could list owned application")
	}
	command := func(action, p, version string) string {
		return fmt.Sprintf(`{"action":%q,"proof":%q,"version":%q,"client_id":%q}`, action, p, version, first.Client.ClientID)
	}
	post(other, command("rotate", proof(other), "1"), 401)
	p = proof(owner)
	post(owner, command("enable", p, "1"), 400)
	var second oidc.ClientResult
	check(json.Unmarshal([]byte(post(owner, command("rotate", p, "1"), 200)), &second))
	if second.ClientSecret == "" || first.ClientSecret == second.ClientSecret || second.Client.Version != "2" {
		t.Fatal("rotation did not replace credential")
	}
	p = proof(owner)
	post(owner, command("rotate", p, "1"), 409)
	if strings.Contains(post(owner, command("revoke", p, "2"), 200), `"client_secret"`) {
		t.Fatal("revoke exposed secret")
	}
	unresolved := &ambiguousClientWrite{Store: s.Store}
	s.Store = unresolved
	post(owner, command("rotate", proof(owner), "3"), 503)
	if unresolved.attempts != 1 {
		t.Fatal("retried an uncertain write")
	}
	s.Store = unresolved.Store
	post(owner, command("disable", proof(owner), "3"), 200)
	post(owner, command("rotate", proof(owner), "4"), 400)
}
