package httpserver_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/server/internal/httpserver"
)

type policyProbe struct{ err error }

func (p *policyProbe) Register(*http.ServeMux)     {}
func (p *policyProbe) Ready(context.Context) error { return p.err }

func TestHTTPBoundary(t *testing.T) {
	s := service(t)
	browserProvider(t, s)
	dir := t.TempDir()
	if httpserver.CheckAssets(dir) == nil {
		t.Fatal("startup without index")
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<title>Flint</title><script>test()</script>"), 0600); err != nil {
		t.Fatal(err)
	}
	probe := &policyProbe{}
	h, err := httpserver.New(s, probe, dir, "only-here", "read-metrics")
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, origin, auth, kind string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, s.Issuer+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		if kind != "" {
			r.Header.Set("Content-Type", kind)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s %s: unexpected status %d or insecure headers", method, path, w.Code)
		}
		return w
	}
	for _, path := range []string{"/", "/account/profile", "/verify-email?purpose=signup", "/login", "/admin/appearance"} {
		w := request("GET", path, "", "", "", "", 200)
		policy := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(policy, "img-src 'self' https:;") || strings.Count(policy, "https:") != 1 {
			t.Fatal("only images may use external HTTPS resources")
		}
		if !strings.Contains(policy, "'sha256-") || strings.Contains(policy, "unsafe-inline") || !strings.Contains(policy, "frame-ancestors 'none'") {
			t.Fatal("unexpected script policy")
		}
	}
	for _, path := range []string{"/api/missing", "/.well-known/missing", "/assets/", "/assets/missing.js", "/__mail/signup", "/unrecognized"} {
		w := request("GET", path, "", "", "", "", 404)
		if strings.Contains(w.Body.String(), "<title>Flint") {
			t.Fatal("unknown path routed to SPA")
		}
	}
	r := httptest.NewRequest("GET", "https://other.invalid/login", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 421 {
		t.Fatal("unexpected host permitted")
	}
	request("GET", "/healthz", "", "", "", "", 204)
	request("GET", "/readyz", "", "", "", "", 204)
	probe.err = errors.New("not serving current configuration")
	request("GET", "/readyz", "", "", "", "", 503)
	request("GET", "/healthz", "", "", "", "", 204)
	request("GET", "/metrics", "", "", "", "", 403)
	request("GET", "/metrics", "", "", "only-here", "", 403)
	request("GET", "/metrics", "", "", "read-metrics", "", 200)
	request("GET", "/metrics", "", s.Issuer, "read-metrics", "", 403)
	request("POST", "/operator", "{}", "", "read-metrics", "application/json", 403)
	request("GET", "/api/account", "", "", "", "", 401)
	request("GET", "/api/appearance", "", "", "", "", 200)
	request("GET", "/api/admin/appearance", "", "", "", "", 405)
	request("POST", "/api/admin/appearance", "{}", s.Issuer, "", "text/plain", 403)
	const json = "application/json"
	s.SignupPaused = true
	if w := request("POST", "/api/signup", `{"email":"reader@example.net"}`, s.Issuer, "", json, 503); !strings.Contains(w.Body.String(), "signup_paused") {
		t.Fatal("missing pause instructions")
	}
	request("POST", "/api/recovery", `{"email":"reader@example.net"}`, s.Issuer, "", json, 200)
	s.SignupPaused = false
	request("POST", "/operator", "{}", "", "wrong", json, 403)
	request("POST", "/operator", "{}", s.Issuer, "only-here", json, 403)
	request("POST", "/operator", `{"action":"bootstrap","email":"owner@example.net"}`, "", "only-here", json, 200)
	for _, o := range []string{"", "https://other.test", "null"} {
		request("POST", "/api/logout", "{}", o, "", json, 403)
		request("POST", "/api/admin/appearance", "{}", o, "", json, 403)
	}
	request("POST", "/api/logout", "{}", s.Issuer, "", "text/plain", 403)
	request("DELETE", "/api/logout", "", s.Issuer, "", json, 405)
	for _, invalid := range []string{`{"admin":true}`, `{}{}`, `{"email":"` + strings.Repeat("x", 256<<10) + `"}`} {
		request("POST", "/api/signup", invalid, s.Issuer, "", json, 400)
	}
	res := request("POST", "/api/logout", "{}", s.Issuer, "", json, 200).Result()
	defer res.Body.Close()
	cookies := res.Cookies()
	if len(cookies) != 1 {
		t.Fatal("session cookie not cleared")
	}
	c := cookies[0]
	if c.Name != identity.SessionCookie || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Domain != "" || c.Path != "/" || c.MaxAge >= 0 {
		t.Fatal("unexpected session cookie scope")
	}
}
