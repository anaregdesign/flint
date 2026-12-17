package integration_test

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
)

// Start at an authenticated session. Each replica has a separate OIDC server
// and Flashlight connection, and only shares the signing files and database.
func TestFlashlightOIDC(t *testing.T) {
	first, second := openFlashlightPair(t)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	write := func(name string, doc any) string {
		b, err := json.Marshal(doc)
		check(err)
		path := filepath.Join(root, name)
		check(os.WriteFile(path, b, 0600))
		return path
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	check(err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	check(err)
	keys := write("keys.json", map[string]any{"revision": 1, "active_kid": "k1", "keys": []any{map[string]string{
		"kid": "k1", "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	}}})
	type client struct {
		id, name, callback, secret, verifier string
	}
	blog := client{"blog", "Blog", "https://apps.localhost:8444/blog/callback", identity.Random(), identity.Random()}
	social := client{"social", "Social", "https://apps.localhost:8445/social/callback", identity.Random(), identity.Random()}
	var registrations []map[string]any
	for _, c := range []client{blog, social} {
		registrations = append(registrations, map[string]any{
			"client_id": c.id, "client_name": c.name, "scope": "openid", "enabled": true,
			"sector_owner": "local", "redirect_uris": []string{c.callback},
			"token_endpoint_auth_method": "client_secret_basic", "client_secret_sha256": identity.Digest([]byte(c.secret)),
		})
	}
	clients := write("clients.json", map[string]any{"revision": 1, "clients": registrations})
	var dataKey, privacyKey [32]byte
	rand.Read(dataKey[:])
	rand.Read(privacyKey[:])
	replica := func(store identity.Store) (*http.ServeMux, *identity.Service, *oidc.Server) {
		sealed, err := identity.SealStore(store, dataKey[:])
		check(err)
		service := &identity.Service{
			Store: sealed, PrivacyKey: privacyKey[:], Issuer: "https://localhost:8443", History: "local", Now: time.Now, DefaultDisplayName: "Example ID",
			CodeTTL: time.Minute, FlowTTL: time.Minute, IDTokenTTL: time.Minute, AccessTokenTTL: time.Minute,
			AuditTTL: time.Hour, ReceiptTTL: time.Hour, RateLimit: 60, RateWindow: time.Minute,
		}
		check(service.Bind(t.Context()))
		srv, err := oidc.New(service, clients, keys)
		check(err)
		mux := http.NewServeMux()
		srv.Register(mux)
		return mux, service, srv
	}
	a, service, admin := replica(first)
	b, peer, _ := replica(second)
	check(service.InitAdminCount(t.Context()))
	// Seed an authenticated account and its mailbox reservation so the
	// operator's normal deletion path exercises the release and tombstone.
	seed := func(s *identity.Service) (string, string) {
		t.Helper()
		const email = "test@example.org"
		mac := hmac.New(sha256.New, s.PrivacyKey)
		mac.Write([]byte(email))
		emailKey := "email-" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		tx := s.Begin(t.Context())
		id, sid := identity.Random(), identity.Random()
		check(tx.Create(emailKey, id, time.Time{}))
		check(tx.Create(identity.Key("account", id), identity.Account{ID: id, Status: "active", Email: email}, time.Time{}))
		key := identity.Key("session", sid)
		now := time.Now().UTC().Truncate(time.Second)
		check(tx.Create(key, identity.Session{
			ID: key, AccountID: id, History: s.History, AuthTime: now, LastActivity: now, Idle: time.Hour, Lifetime: time.Hour,
		}, now.Add(time.Hour)))
		check(tx.Commit())
		return id, sid
	}
	id, session := seed(service)

	connections := func(mux *http.ServeMux, want ...client) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/consents", nil)
		r.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: session})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var body struct {
			Clients []struct {
				ID     string   `json:"client_id"`
				Name   string   `json:"client_name"`
				Claims []string `json:"claims"`
			} `json:"clients"`
		}
		check(json.Unmarshal(w.Body.Bytes(), &body))
		if w.Code != 200 || body.Clients == nil || len(body.Clients) != len(want) {
			t.Fatalf("connection inventory returned HTTP %d and %d clients, want %d", w.Code, len(body.Clients), len(want))
		}
		for i, got := range body.Clients {
			if got.ID != want[i].id || got.Name != want[i].name || got.Claims == nil || len(got.Claims) != 0 {
				t.Fatalf("expected identifier-only connection for %s", want[i].id)
			}
		}
	}
	authorize := func(mux *http.ServeMux, c client) string {
		t.Helper()
		q := url.Values{"response_type": {"code"}, "client_id": {c.id}, "redirect_uri": {c.callback},
			"scope": {"openid"}, "prompt": {"none"}, "code_challenge_method": {"S256"},
			"code_challenge": {identity.Digest([]byte(c.verifier))}}
		r := httptest.NewRequest("GET", "/authorize?"+q.Encode(), nil)
		r.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: session})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != 303 {
			t.Fatalf("authorize failed with HTTP %d", w.Code)
		}
		u, err := w.Result().Location()
		check(err)
		code := u.Query().Get("code")
		if code == "" {
			t.Fatalf("no code, error %s", u.Query().Get("error"))
		}
		return code
	}
	redeem := func(mux *http.ServeMux, c client, code string) *httptest.ResponseRecorder {
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {c.callback}, "code_verifier": {c.verifier}}
		r := httptest.NewRequest("POST", "/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetBasicAuth(c.id, c.secret)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	token := func(w *httptest.ResponseRecorder) string {
		var body struct {
			Access string `json:"access_token"`
		}
		check(json.Unmarshal(w.Body.Bytes(), &body))
		if w.Code != 200 || body.Access == "" {
			t.Fatalf("exchange failed with HTTP %d", w.Code)
		}
		return body.Access
	}
	info := func(mux *http.ServeMux, raw string, status int) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/userinfo", nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("UserInfo returned HTTP %d, want %d", w.Code, status)
		}
		if status != 200 {
			return ""
		}
		var body map[string]any
		check(json.Unmarshal(w.Body.Bytes(), &body))
		sub, _ := body["sub"].(string)
		if sub == "" || len(body) != 1 {
			t.Fatal("expected only the subject for openid")
		}
		return sub
	}
	code := authorize(a, blog)
	connections(b)
	raw := token(redeem(b, blog, code))
	sub := info(a, raw, 200)
	connections(a, blog)
	socialToken := token(redeem(a, social, authorize(b, social)))
	if info(b, socialToken, 200) != sub {
		t.Fatal("same-sector clients received different subjects")
	}
	connections(b, blog, social)
	if w := redeem(a, blog, code); w.Code != 400 {
		t.Fatalf("replay returned HTTP %d", w.Code)
	}
	info(b, raw, 401)

	code = authorize(b, blog)
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, mux := range []*http.ServeMux{a, b} {
		go func() { <-start; results <- redeem(mux, blog, code) }()
	}
	close(start)
	firstReply, secondReply := <-results, <-results
	if secondReply.Code == 200 {
		firstReply, secondReply = secondReply, firstReply
	}
	if secondReply.Code != 400 {
		t.Fatalf("concurrent loser returned HTTP %d", secondReply.Code)
	}
	info(a, token(firstReply), 401)

	// Apply the live policy through replica A while B keeps its original
	// files and process. Re-enabling must never revive a code or grant.
	change := func(action, version string) string {
		t.Helper()
		tx := service.Begin(t.Context())
		result, err := admin.AdminClient(t.Context(), tx, oidc.ClientCommand{
			Action: action, ClientID: "blog", Version: version,
		})
		check(err)
		check(tx.Commit())
		return result.Client.Version
	}
	raw = token(redeem(a, blog, authorize(b, blog)))
	code = authorize(a, blog)
	version := change("disable", "1")
	info(b, raw, 401)
	version = change("enable", version)
	info(b, raw, 401)
	if w := redeem(b, blog, code); w.Code != 400 {
		t.Fatalf("old code after re-enablement returned HTTP %d", w.Code)
	}
	raw = token(redeem(b, blog, authorize(a, blog)))
	info(a, raw, 200)
	change("revoke", version)
	info(b, raw, 401)
	// The blog's policy changes leave the social connection untouched.
	info(b, socialToken, 200)
	connections(a, blog, social)
	blogToken := token(redeem(b, blog, authorize(a, blog)))
	if info(a, blogToken, 200) != sub {
		t.Fatal("client revocation changed the permanent subject")
	}
	pending := authorize(a, social)
	_, err = service.Operator(t.Context(), identity.OperatorRequest{Action: "delete", Account: id})
	check(err)
	// Seeding the same mailbox on the other replica must not recover the
	// old connections, subjects, unspent code or either client's token.
	_, session = seed(peer)
	connections(a)
	if w := redeem(b, social, pending); w.Code != 400 {
		t.Fatalf("code survived account deletion, HTTP %d", w.Code)
	}
	newToken := token(redeem(a, social, authorize(b, social)))
	if info(b, newToken, 200) == sub {
		t.Fatal("reregistered mailbox inherited the deleted account's subject")
	}
	connections(b, social)
	info(a, blogToken, 401)
	info(b, socialToken, 401)

	t.Run("Appearance", func(t *testing.T) { checkAppearance(t, service, peer) })
	t.Run("Terms", func(t *testing.T) { checkTerms(t, service, peer) })
}
