package httpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

type testExternal struct{}

func (testExternal) Issuer() string   { return "https://op.example" }
func (testExternal) ClientID() string { return "flint" }
func (testExternal) Start(_ context.Context, state, nonce, verifier string) (string, error) {
	return "https://op.example/authorize?state=" + state, nil
}
func (testExternal) Exchange(_ context.Context, code, nonce, verifier string, _ time.Time) (string, error) {
	if code != "valid" {
		return "", identity.ErrUnauthorized
	}
	return "external-subject", nil
}

func TestAccessHTTPBoundary(t *testing.T) {
	s := service(t)
	s.InvitationOnly = true
	s.ExternalOIDC = testExternal{}
	app := adminApp(t, s)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, proof := identity.Random(), identity.Random()
	a := identity.Account{ID: identity.Random(), Status: "active", Revision: identity.Random(), Email: "human@example.org", Keys: []identity.Credential{{ID: "primary"}}}
	now := s.Now()
	sess := identity.Session{ID: identity.Key("session", raw), AccountID: a.ID, History: s.History, AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
	tx := s.Begin(t.Context())
	check(tx.Create(identity.Key("account", a.ID), a, time.Time{}))
	check(tx.Create(sess.ID, sess, sess.AuthTime.Add(s.Idle)))
	check(tx.Create(identity.Key("proof", proof), map[string]any{
		"Account": a.ID, "Purpose": "reauth", "History": s.History, "Session": sess.ID,
		"Revision": a.Revision, "Expires": now.Add(s.ProofTTL),
	}, now.Add(s.ProofTTL)))
	check(tx.Commit())
	request := func(path, body string, code int, cookies ...*http.Cookie) *http.Response {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, s.Issuer+path, strings.NewReader(body))
		if method == "POST" {
			r.Header.Set("Origin", s.Issuer)
			r.Header.Set("Content-Type", "application/json")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected %s response %d", path, w.Code)
		}
		for _, secret := range []string{proof, a.ID, raw, "external-subject"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("unexpected private response field")
			}
		}
		return w.Result()
	}
	active := &http.Cookie{Name: identity.SessionCookie, Value: raw}
	request("/api/signup", `{"email":"someone@example.org"}`, 403)
	request("/api/admin/invite", `{"email":"someone@example.org"}`, 403, active)
	audit, _, err := s.AdminAudit(s.Begin(t.Context()), identity.AdminFilter{ActorID: "viewer", Action: "invite"})
	check(err)
	if len(audit) != 1 || audit[0].Actor != identity.AccountRef(a.ID) || audit[0].Target != "" || audit[0].Outcome != "denied" {
		t.Fatal("invitation denial lost the verified actor or retained an unverified target")
	}
	request("/api/access-status", "", 401)
	request("/api/recovery-codes", `{"action":"replace"}`, 401)
	request("/api/recover-by-code", `{"email":"human@example.org","code":"invalid"}`, 401)
	request("/api/external/begin", `{"action":"link"}`, 400, active)
	request("/api/external/begin", `{"action":"login","action":"link"}`, 400)
	flow := identity.Random()
	start := request("/api/external/begin", fmt.Sprintf(`{"action":"login","flow":%q}`, flow), 200, active)
	var pending struct{ Redirect string }
	check(json.NewDecoder(start.Body).Decode(&pending))
	u, err := url.Parse(pending.Redirect)
	check(err)
	cancel := "/external/callback?error=access_denied&state=" + u.Query().Get("state")
	cookie := start.Cookies()[0]
	for _, path := range []string{cancel + "&code=valid", cancel + "&error=access_denied"} {
		if request(path, "", 303, active, cookie).Header.Get("Location") != "/login?external=failed" {
			t.Fatal("accepted ambiguous cancellation")
		}
	}
	if request(cancel, "", 303, cookie).Header.Get("Location") != "/login?external=failed" {
		t.Fatal("returned flow to a different session")
	}
	canceled := request(cancel, "", 303, active, cookie)
	if canceled.Header.Get("Location") != "/login?external=failed&flow="+flow ||
		len(canceled.Cookies()) != 1 || canceled.Cookies()[0].Name != cookie.Name || canceled.Cookies()[0].MaxAge >= 0 {
		t.Fatal("failed to cancel provider attempt and preserve app continuation")
	}
	if request(cancel, "", 303, active, cookie).Header.Get("Location") != "/login?external=failed" {
		t.Fatal("accepted replay of canceled state")
	}
	request("/api/access-status", "", 200, active)
	for _, link := range []bool{true, false} {
		var res *http.Response
		var cookies []*http.Cookie
		if link {
			cookies = []*http.Cookie{active}
			res = request("/api/external/begin", fmt.Sprintf(`{"action":"link","proof":%q}`, proof), 200, active)
		} else {
			res = request("/api/external/begin", `{"action":"login"}`, 200)
		}
		var out struct{ Redirect string }
		check(json.NewDecoder(res.Body).Decode(&out))
		u, err := url.Parse(out.Redirect)
		check(err)
		callback := "/external/callback?code=valid&state=" + u.Query().Get("state")
		if len(res.Cookies()) != 1 {
			t.Fatal("missing browser binding")
		}
		c := res.Cookies()[0]
		if !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteLaxMode || c.Name != "__Host-flint-external" {
			t.Fatal("unexpected browser binding")
		}
		if request(callback, "", 303, cookies...).Header.Get("Location") != "/login?external=failed" {
			t.Fatal("accepted missing browser cookie")
		}
		cookies = append(cookies, c)
		if request(callback+"&iss=https://other.invalid", "", 303, cookies...).Header.Get("Location") != "/login?external=failed" {
			t.Fatal("accepted issuer mismatch")
		}
		r := request(callback, "", 303, cookies...)
		if link {
			if r.Header.Get("Location") != "/account/passkeys" || len(r.Cookies()) != 1 {
				t.Fatal("link replaced the session")
			}
		} else {
			if r.Header.Get("Location") != "/account" || len(r.Cookies()) != 2 {
				t.Fatal("missing new session")
			}
			request("/api/account", "", 200, r.Cookies()[1])
		}
		if request(callback, "", 303, cookies...).Header.Get("Location") != "/login?external=failed" {
			t.Fatal("callback replay")
		}
	}

	// Once Whistle has accepted a login, a delayed Apply cannot return a
	// new browser session or expose a provider parameter in the redirect.
	start = request("/api/external/begin", `{"action":"login"}`, 200)
	check(json.NewDecoder(start.Body).Decode(&pending))
	u, err = url.Parse(pending.Redirect)
	check(err)
	s.LoginAlerts = true
	pub := &capture{err: identity.ErrAccepted}
	s.Commands = pub
	delayed := request("/external/callback?code=valid&state="+u.Query().Get("state"), "", 303, start.Cookies()[0])
	if len(pub.jobs) != 1 || delayed.Header.Get("Location") != "/login?external=pending" || len(delayed.Cookies()) != 1 || delayed.Cookies()[0].Name != "__Host-flint-external" || delayed.Cookies()[0].MaxAge >= 0 {
		t.Fatal("delayed login must clear only the external browser binding")
	}
}
