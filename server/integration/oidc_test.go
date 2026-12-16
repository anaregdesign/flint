package integration_test

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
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
	const callback = "https://blog.localhost:8444/callback"
	secret, verifier, session := identity.Random(), identity.Random(), identity.Random()
	clients := write("clients.json", map[string]any{"revision": 1, "clients": []any{map[string]any{
		"client_id": "blog", "client_name": "Blog", "scope": "openid", "enabled": true,
		"sector_owner": "local", "redirect_uris": []string{callback},
		"token_endpoint_auth_method": "client_secret_basic", "client_secret_sha256": identity.Digest([]byte(secret)),
	}}})
	var dataKey [32]byte
	rand.Read(dataKey[:])
	replica := func(store identity.Store) (*http.ServeMux, *identity.Service, *oidc.Server) {
		sealed, err := identity.SealStore(store, dataKey[:])
		check(err)
		service := &identity.Service{
			Store: sealed, Issuer: "https://localhost:8443", History: "local", Now: time.Now, DefaultDisplayName: "Example ID",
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
	now := time.Now().UTC().Truncate(time.Second)
	tx := service.Begin(t.Context())
	id := identity.Random()
	check(tx.Create(identity.Key("account", id), identity.Account{ID: id, Status: "active", Email: "test@example.org"}, time.Time{}))
	sessionKey := identity.Key("session", session)
	check(tx.Create(sessionKey, identity.Session{
		ID: sessionKey, AccountID: id, History: service.History, AuthTime: now, LastActivity: now, Idle: time.Hour, Lifetime: time.Hour,
	}, now.Add(time.Hour)))
	check(tx.Commit())

	authorize := func(mux *http.ServeMux) string {
		q := url.Values{"response_type": {"code"}, "client_id": {"blog"}, "redirect_uri": {callback},
			"scope": {"openid"}, "prompt": {"none"}, "code_challenge_method": {"S256"},
			"code_challenge": {identity.Digest([]byte(verifier))}}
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
	redeem := func(mux *http.ServeMux, code string) *httptest.ResponseRecorder {
		form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {callback}, "code_verifier": {verifier}}
		r := httptest.NewRequest("POST", "/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetBasicAuth("blog", secret)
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
	info := func(mux *http.ServeMux, raw string, status int) {
		r := httptest.NewRequest("GET", "/userinfo", nil)
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("UserInfo returned HTTP %d, want %d", w.Code, status)
		}
	}
	code := authorize(a)
	raw := token(redeem(b, code))
	info(a, raw, 200)
	if w := redeem(a, code); w.Code != 400 {
		t.Fatalf("replay returned HTTP %d", w.Code)
	}
	info(b, raw, 401)

	code = authorize(b)
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for _, mux := range []*http.ServeMux{a, b} {
		go func() { <-start; results <- redeem(mux, code) }()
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
	raw = token(redeem(a, authorize(b)))
	code = authorize(a)
	version := change("disable", "1")
	info(b, raw, 401)
	version = change("enable", version)
	info(b, raw, 401)
	if w := redeem(b, code); w.Code != 400 {
		t.Fatalf("old code after re-enablement returned HTTP %d", w.Code)
	}
	raw = token(redeem(b, authorize(a)))
	info(a, raw, 200)
	change("revoke", version)
	info(b, raw, 401)
	info(a, token(redeem(b, authorize(a))), 200)

	t.Run("Appearance", func(t *testing.T) { checkAppearance(t, service, peer) })
	t.Run("Terms", func(t *testing.T) { checkTerms(t, service, peer) })
}
