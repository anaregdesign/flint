package httpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestPersonalSecurityBoundary(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := s.Now().UTC()
	raw, proof := identity.Random(), identity.Random()
	a := identity.Account{ID: identity.Random(), Revision: identity.Random(), Status: "active", Email: "user@example.org",
		Keys: []identity.Credential{{ID: "legacy"}, {ID: "backup", Label: "Private key label", CreatedAt: now}}}
	session := identity.Session{ID: identity.Key("session", raw), AccountID: a.ID, History: s.History,
		AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
	seed := s.Begin(t.Context())
	check(seed.Create(identity.Key("account", a.ID), a, time.Time{}))
	check(seed.Create(session.ID, session, now.Add(s.Idle)))
	check(seed.Create(identity.Key("proof", proof), map[string]any{
		"Account": a.ID, "Purpose": "reauth", "History": s.History, "Session": session.ID,
		"Revision": a.Revision, "Expires": now.Add(s.ProofTTL),
	}, now.Add(s.ProofTTL)))
	check(seed.Commit())

	request := func(path, sid, origin, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, s.Issuer+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected %s status %d or private cache policy", path, w.Code)
		}
		for _, secret := range []string{a.ID, raw, proof} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("private value in browser response")
			}
		}
		if status != 200 && w.Header().Get("Set-Cookie") != "" {
			t.Fatal("failure changed the session cookie")
		}
		return w
	}

	request("/account/sessions", "", "", "", 200)
	account := request("/api/account", raw, s.Issuer, "", 200)
	var self identity.Self
	check(json.Unmarshal(account.Body.Bytes(), &self))
	if len(self.Passkeys) != 2 || len(self.Passkeys[0]) != 1 || self.Passkeys[1]["label"] != "Private key label" ||
		self.Passkeys[1]["created_at"] != now.Format(time.RFC3339Nano) || !strings.Contains(account.Body.String(), `"recovery_locked":false`) {
		t.Fatal("wrong legacy or current key projection")
	}

	const path = "/api/security"
	const view = `{"action":"sessions"}`
	request(path, "", s.Issuer, view, 401)
	request(path, raw, "https://other.example", view, 403)
	request(path, raw, s.Issuer, `{"action":"revoke-all"}`, 401)
	for _, body := range []string{
		`{"action":"sessions","Action":"revoke-all"}`, `{"action":"sessions","account":"other"}`,
		`{"action":"sessions","cursor":"bad"}`, `{"action":"sessions","id":"other"}`,
		`{"action":"label-key","id":"backup","label":null}`, `{"action":"lost-key"}`,
		`{"action":"bad"}`, `{"action":"revoke-all","cursor":"bad"}`,
	} {
		request(path, raw, s.Issuer, body, 400)
	}

	list := request(path, raw, s.Issuer, view, 200)
	var page identity.SessionPage
	check(json.Unmarshal(list.Body.Bytes(), &page))
	if len(page.Sessions) != 1 || !page.Sessions[0].Current || page.Sessions[0].ID != session.ID ||
		strings.Contains(list.Body.String(), a.Email) || strings.Contains(list.Body.String(), "Private key label") {
		t.Fatal("invalid session projection")
	}
	action := fmt.Sprintf(`{"action":"lost-key","id":"legacy","proof":%q}`, proof)
	w := request(path, raw, s.Issuer, action, 200)
	result := w.Result()
	defer result.Body.Close()
	cookies := result.Cookies()
	if len(cookies) != 1 || cookies[0].Name != identity.SessionCookie || cookies[0].MaxAge >= 0 ||
		!cookies[0].Secure || !cookies[0].HttpOnly || strings.TrimSpace(w.Body.String()) != "{}" {
		t.Fatal("global revocation did not clear the cookie")
	}
	request(path, raw, s.Issuer, view, 401)
	request(path, raw, s.Issuer, action, 401)
}
