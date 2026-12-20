package oidc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	rp "github.com/anaregdesign/flint/server/client"
	"github.com/anaregdesign/flint/server/internal/identity"
)

// Route the SDK's actual discovery, token, JWKS, introspection and UserInfo
// requests through Flint's handlers. Only the network and passkey are simulated.
type issuerTransport struct{ handler http.Handler }

func (transport issuerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme+"://"+r.URL.Host != issuer {
		return nil, rp.ErrDenied
	}
	w := httptest.NewRecorder()
	transport.handler.ServeHTTP(w, r)
	return w.Result(), nil
}

func TestGoClientLifecycle(t *testing.T) {
	f := setup(t)
	f.now = time.Now().UTC()
	f.session("sdk")
	callback := "https://group.example/blog"
	f.doc.Revision++
	f.doc.Clients[0].Redirects = []string{callback}
	f.doc.Clients[0].CheckRecovery = true
	f.handler = f.open()
	ctx := t.Context()
	client, err := rp.New(ctx, issuer, "blog", secret, callback, issuerTransport{f.handler})
	must(t, err)
	start, transaction := client.Start(false)
	redirect := location(t, f.do("GET", start, "sdk", nil))
	session, err := transaction.Complete(ctx, redirect)
	must(t, err)
	if _, err := transaction.Complete(ctx, redirect); err == nil {
		t.Fatal("repeated callback accepted")
	}
	principal, ok := session.Authorize(ctx, true)
	if !ok || principal.Issuer != issuer || principal.Subject == "" {
		t.Fatal("missing principal")
	}
	if client.RequireProtection(ctx, session) == nil {
		t.Fatal("mail recovery mistaken for protected recovery")
	}

	tx := f.s.Begin(ctx)
	account, err := f.s.Account(tx, "a", 0)
	must(t, err)
	account.RecoveryLocked = true
	must(t, tx.Put(identity.Key("account", "a"), account, time.Time{}))
	must(t, tx.Commit())
	must(t, client.RequireProtection(ctx, session))

	start, fresh := client.Start(true)
	w := f.do("GET", start, "sdk", nil)
	login := location(t, w)
	if login.Path != "/login" {
		t.Fatal("fresh sign-in did not request authentication")
	}
	f.now = time.Now().UTC()
	f.session("sdk-fresh")
	reply := data(t, f.do("POST", "/api/resume", "sdk-fresh", map[string]string{"flow": login.Query().Get("flow")}, w.Result().Cookies()[0]), 200)
	callbackURL, err := url.Parse(reply["redirect"].(string))
	must(t, err)
	renewed, err := fresh.Complete(ctx, callbackURL)
	must(t, err)
	if user, ok := renewed.Authorize(ctx, true); !ok || user != principal {
		t.Fatal("identity changed across reauthentication")
	}
	if _, _, err := client.StartLink(""); err == nil {
		t.Fatal("missing local user")
	}
	start, link, err := client.StartLink("member")
	must(t, err)
	w = f.do("GET", start, "sdk-fresh", nil)
	login = location(t, w)
	f.now = time.Now().UTC()
	f.session("sdk-link")
	reply = data(t, f.do("POST", "/api/resume", "sdk-link", map[string]string{"flow": login.Query().Get("flow")}, w.Result().Cookies()[0]), 200)
	callbackURL, err = url.Parse(reply["redirect"].(string))
	must(t, err)
	calls := 0
	commit := func(_ context.Context, local string, p rp.Principal) error {
		calls++
		if local != "member" || p != principal {
			t.Fatal("link identity mismatch")
		}
		return nil
	}
	must(t, link.Complete(ctx, callbackURL, "member", commit))
	if link.Complete(ctx, callbackURL, "member", commit) == nil || calls != 1 {
		t.Fatal("link replay")
	}
	_, other, err := client.StartLink("member")
	must(t, err)
	if other.Complete(ctx, callbackURL, "other", commit) == nil || calls != 1 {
		t.Fatal("local account changed")
	}
	f.change(f.admin(), ClientCommand{Action: "revoke", ClientID: "blog", Version: "2"})
	if _, ok := renewed.Authorize(ctx, true); ok || client.RequireProtection(ctx, session) == nil {
		t.Fatal("revocation not applied")
	}
}

func TestGoClientVerifiesIssuerEvents(t *testing.T) {
	f := setup(t)
	f.now = time.Now().UTC()
	ctx := t.Context()
	client, err := rp.New(ctx, issuer, "blog", secret, "https://group.example/blog", issuerTransport{f.handler})
	must(t, err)
	srv := f.admin()
	logout, err := srv.SignLogout("blog", "person", "logout-id")
	must(t, err)
	verified, err := client.VerifyEvent(ctx, logout)
	must(t, err)
	if verified.Kind != rp.Logout || verified.ID != "logout-id" || verified.Principal.Issuer != issuer ||
		verified.Principal.Subject != "person" || !verified.OccurredAt.IsZero() {
		t.Fatal("incorrect signed logout")
	}
	claims := map[string]any{"iss": issuer, "sub": "person", "aud": "blog", "iat": f.now.Unix(), "toe": f.now.Unix() - 20,
		"jti": "event-id", "events": map[string]any{issuer + "/events/account.deleted": struct{}{}}}
	signed, err := srv.SignEvent(claims)
	must(t, err)
	event, err := client.VerifyEvent(ctx, signed)
	must(t, err)
	if event.Kind != "account.deleted" || event.ID != "event-id" || event.Principal != verified.Principal ||
		event.IssuedAt.Unix() != f.now.Unix() || event.OccurredAt.Unix() != f.now.Unix()-20 {
		t.Fatal("incorrect lifecycle event")
	}
	reject := func(raw string) {
		t.Helper()
		if _, err := client.VerifyEvent(ctx, raw); err == nil {
			t.Fatal("unexpected event approval")
		}
	}
	reject(logout + "x")
	reject("malformed")
	id, err := srv.keys.sign(claims)
	must(t, err)
	reject(id)
	for field, value := range map[string]any{
		"iss": "https://other.example", "sub": "", "aud": "social", "jti": "", "nonce": "unexpected",
		"iat": f.now.Unix() + 120, "toe": f.now.Unix() + 15,
		"events": map[string]any{issuer + "/events/unknown": struct{}{}},
	} {
		old, present := claims[field]
		claims[field] = value
		raw, err := srv.SignEvent(claims)
		must(t, err)
		reject(raw)
		if present {
			claims[field] = old
		} else {
			delete(claims, field)
		}
	}
	f.now = f.now.Add(-time.Minute)
	f.s.IDTokenTTL = time.Second
	expired, err := srv.SignLogout("blog", "person", "expired")
	must(t, err)
	reject(expired)
	f.now = f.now.Add(-time.Hour)
	f.s.IDTokenTTL = 2 * time.Hour
	stale, err := srv.SignLogout("blog", "person", "stale")
	must(t, err)
	reject(stale)
}
