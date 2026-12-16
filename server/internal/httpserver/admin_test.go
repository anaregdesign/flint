package httpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/httpserver"
	"github.com/anaregdesign/flint/server/internal/identity"
)

func adminApp(t *testing.T, s *identity.Service) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<main></main>"), 0600); err != nil {
		t.Fatal(err)
	}
	provider := browserProvider(t, s)
	s.ClientIDsTx = provider.ClientIDsTx
	h, err := httpserver.New(s, provider, dir, "only-on-the-operator-channel")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestLanguageResolution(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	for _, tc := range []struct{ header, cookie, want string }{
		{"", "", "en"}, {"ja-JP", "", "ja"}, {"en;q=0.75, JA-JP;q=0.9", "", "ja"},
		{"fr, ja-JP;q=0.7, en;q=0.5", "", "ja"}, {"ja;q=0", "", "en"},
		{"*, ja;q=0.002, en;q=0.001", "", "ja"}, {"en;q=1.0,ja", "", "en"},
		{"ja, en", "", "ja"}, {"JA;q=1.1, ja;q=.9, ja;q=0.9999, ja-", "", "en"},
		{"ja", "en", "en"}, {"en", "ja", "ja"}, {"ja", "EN", "ja"}, {"ja", "ja-JP", "ja"},
	} {
		req := httptest.NewRequest("GET", s.Issuer+"/api/language", nil)
		req.Header.Set("Accept-Language", tc.header)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: "flint-language", Value: tc.cookie})
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(res.Body.String()) != fmt.Sprintf(`{"language":"%s"}`, tc.want) {
			t.Errorf("%+v: %s", tc, res.Body.String())
		}
	}
}

func TestConsoleBoundary(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	seed := s.Begin(t.Context())
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	principal := func(admin bool) (id, raw string) {
		id, raw = identity.Random(), identity.Random()
		a := identity.Account{ID: id, Admin: admin, Email: fmt.Sprintf("member%t@example.org", admin), Status: "active", Revision: identity.Random(), Keys: []identity.Credential{{ID: "private-credential-handle", Data: json.RawMessage(`{}`)}}}
		now := s.Now()
		sess := identity.Session{ID: identity.Key("session", raw), AccountID: id, History: s.History, AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
		check(seed.Create(identity.Key("account", id), a, time.Time{}))
		check(seed.Create(sess.ID, sess, now.Add(s.Idle)))
		return id, raw
	}
	adminID, admin := principal(true)
	userID, user := principal(false)
	check(seed.Audit(adminID, userID, "promote"))
	check(seed.Commit())
	request := func(path, sid, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, s.Issuer+path, strings.NewReader(body))
		req.Header.Set("Origin", s.Issuer)
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s: got %d, want %d", path, res.Code, status)
		}
		b := res.Body.String()
		for _, value := range []string{adminID, userID, admin, user, "only-on-the-operator-channel", "browser-fixture", identity.Digest([]byte("browser-fixture")), "discard-this-input", "BEGIN PRIVATE KEY"} {
			if strings.Contains(b, value) {
				t.Fatalf("%s leaked restricted data", path)
			}
		}
		if strings.HasPrefix(path, "/api/admin/") && strings.Contains(b, "private-credential-handle") {
			t.Fatal("exposed credential")
		}
		return b
	}
	for _, path := range []string{"/setup", "/admin", "/admin/users/any", "/admin/clients", "/admin/keys", "/admin/mail", "/admin/sectors", "/admin/administrators", "/admin/system", "/admin/audit"} {
		request(path, "", "", 200)
	}
	request("/__setup", "", "", 404)
	const read = "/api/admin/read"
	const change = "/api/admin/change"
	const clients = "/api/admin/clients"
	const overview = `{"view":"overview"}`
	request(read, "", overview, 401)
	request(read, user, overview, 403)
	request(clients, user, "", 403)
	request(clients, admin, `{"action":"disable","client_id":"journal"}`, 401)
	request(read, admin, `{"view":"users","VIEW":"system"}`, 400)
	request(change, user, `{"action":"discard-this-input","account":"discard-this-input"}`, 403)
	request(change, admin, `{"action":"suspend","account":"discard-this-input"}`, 401)
	request(change, admin, `{"action":"delete","admin":true}`, 400)
	request("/operator", admin, `{"action":"audit"}`, 403)
	expect := func(value string, matches ...string) {
		t.Helper()
		for _, m := range matches {
			if !strings.Contains(value, m) {
				t.Fatalf("missing %s", m)
			}
		}
	}
	expect(request("/api/account", admin, "", 200), identity.AccountRef(adminID))
	expect(request(clients, admin, "", 200), "journal", "browser")
	expect(request(read, admin, overview, 200), `"enabled_clients":1`, `"flashlight_ready":true`)
	expect(request(read, admin, `{"view":"system"}`, 200), `"smtp_status":"unknown"`, `"rp_id":"localhost"`)
	s.OnDelivery(false)
	expect(request(read, admin, `{"view":"system"}`, 200), `"smtp_status":"failed"`)
	ref := identity.AccountRef(userID)
	expect(request(read, admin, `{"view":"users","admin":false}`, 200), ref)
	for _, view := range []string{"users", "user", "sessions", "consents"} {
		body := request(read, admin, fmt.Sprintf(`{"view":"%s","account":"%s"}`, view, ref), 200)
		if strings.HasPrefix(view, "user") {
			expect(body, ref)
		}
	}
	request(read, admin, fmt.Sprintf(`{"view":"user","account":"%s"}`, userID), 400)
	expect(request(read, admin, `{"view":"audit"}`, 200), "denied", "admin-change", ref)
	expect(request(read, admin, fmt.Sprintf(`{"view":"audit","actor":"%s","target":"%s"}`, identity.AccountRef(adminID), ref), 200), "promote")
}
