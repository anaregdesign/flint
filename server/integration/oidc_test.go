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
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/server/internal/httpserver"
)

// Start at an authenticated session. Each replica has a separate OIDC server
// and Flashlight client connected to a distinct Carabiner replica, and only shares the signing files and namespace.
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
	social := client{"social", "Social", "https://social.localhost:8445/social/callback", identity.Random(), identity.Random()}
	var registrations []map[string]any
	for _, c := range []client{blog, social} {
		registrations = append(registrations, map[string]any{
			"client_id": c.id, "client_name": c.name, "scope": "openid", "enabled": true,
			"allow_refresh": c.id == blog.id,
			"owner":         c.id, "redirect_uris": []string{c.callback},
			"token_endpoint_auth_method": "client_secret_basic", "client_secret_sha256": identity.Digest([]byte(c.secret)),
		})
	}
	clients := write("clients.json", map[string]any{"revision": 1, "clients": registrations})
	var dataKey, privacyKey [32]byte
	rand.Read(dataKey[:])
	rand.Read(privacyKey[:])
	replica := func(store identity.Store, issuer string, init bool) (*http.ServeMux, *identity.Service, *oidc.Server) {
		sealed, err := identity.SealStore(store, dataKey[:])
		check(err)
		service := &identity.Service{
			Store: sealed, PrivacyKey: privacyKey[:], Issuer: issuer, History: "local", Now: time.Now, DefaultDisplayName: "Example ID",
			CodeTTL: time.Minute, FlowTTL: time.Minute, IDTokenTTL: time.Minute, AccessTokenTTL: time.Minute,
			AuditTTL: time.Hour, ReceiptTTL: time.Hour, RateLimit: 60, RateWindow: time.Minute,
		}
		if init {
			check(service.BeginBootstrap(t.Context(), ""))
			check(service.InitAdminCount(t.Context()))
			_, err := oidc.New(service, clients, keys)
			check(err)
			check(service.ReconcileJobs(t.Context()))
			check(service.FinishBootstrap(t.Context()))
		} else {
			check(service.OpenReplica(t.Context()))
		}
		srv, err := oidc.OpenReplica(t.Context(), service, clients, keys)
		check(err)
		mux := http.NewServeMux()
		srv.Register(mux)
		return mux, service, srv
	}
	a, service, admin := replica(first, "https://localhost:8443", true)
	b, peer, peerOIDC := replica(second, "https://localhost:8443", false)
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
	if name := os.Getenv("FLINT_TEST_OTHER_NAMESPACE"); name != "" {

		other, err := openFlashlight(t, os.Getenv("FLINT_TEST_FLASHLIGHT_PEER_URL"), name)
		if err != nil {
			t.Fatal(err)
		}
		_, preview, _ := replica(other, "https://preview.localhost:8443", true)
		// Use identical keys and reserve the same email to isolate the Namespace property.
		otherID, _ := seed(preview)
		for _, pair := range []struct {
			service        *identity.Service
			local, foreign string
		}{{peer, id, otherID}, {preview, otherID, id}} {
			tx := pair.service.Begin(t.Context())
			var account identity.Account
			if ok, err := tx.Get(identity.Key("account", pair.local), &account); err != nil || !ok || account.ID != pair.local {
				t.Fatalf("missing local account: %v", err)
			}
			if ok, err := tx.Get(identity.Key("account", pair.foreign), &account); err != nil || ok {
				t.Fatalf("account crossed Namespaces: %v", err)
			}
		}
		t.Log("Independent issuers reserved the same email without sharing accounts")
	}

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
	approvedCode := func(c client, scope string) string {
		t.Helper()
		q := url.Values{"response_type": {"code"}, "client_id": {c.id}, "redirect_uri": {c.callback},
			"scope": {scope}, "code_challenge_method": {"S256"},
			"code_challenge": {identity.Digest([]byte(c.verifier))}}
		r := httptest.NewRequest("GET", "/authorize?"+q.Encode(), nil)
		sid := &http.Cookie{Name: identity.SessionCookie, Value: session}
		r.AddCookie(sid)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		prompt, err := w.Result().Location()
		check(err)
		if w.Code != 303 || prompt.Path != "/consent" || len(w.Result().Cookies()) != 1 {
			t.Fatal("grant lacked an explicit approval prompt")
		}
		body, err := json.Marshal(map[string]any{"flow": prompt.Query().Get("flow"), "allow": true})
		check(err)
		r = httptest.NewRequest("POST", "/api/consent", strings.NewReader(string(body)))
		r.Header.Set("Origin", service.Issuer)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(sid)
		r.AddCookie(w.Result().Cookies()[0])
		w = httptest.NewRecorder()
		b.ServeHTTP(w, r)
		var answer struct{ Redirect string }
		check(json.Unmarshal(w.Body.Bytes(), &answer))
		redirect, err := url.Parse(answer.Redirect)
		check(err)
		if w.Code != 200 || redirect.Query().Get("code") == "" {
			t.Fatal("missing code")
		}
		return redirect.Query().Get("code")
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
		if u.Query().Get("error") == "consent_required" {
			return approvedCode(c, "openid")
		}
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
		t.Fatal("independently owned clients received different subjects")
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

	// A presents the consent prompt, B accepts, A mints, B rotates,
	// and replay through A must invalidate both generations on B.
	offlineCode := func() string { return approvedCode(blog, "openid offline_access") }
	refresh := func(mux *http.ServeMux, raw string) *httptest.ResponseRecorder {
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {raw}}
		r := httptest.NewRequest("POST", "/token", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.SetBasicAuth(blog.id, blog.secret)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	pair := func(w *httptest.ResponseRecorder) (string, string) {
		t.Helper()
		var body struct {
			Refresh string `json:"refresh_token"`
		}
		check(json.Unmarshal(w.Body.Bytes(), &body))
		if body.Refresh == "" {
			t.Fatal("missing refresh token")
		}
		return token(w), body.Refresh
	}
	oldAccess, oldRefresh := pair(redeem(a, blog, offlineCode()))
	newAccess, newRefresh := pair(refresh(b, oldRefresh))
	if oldRefresh == newRefresh || oldAccess == newAccess || info(a, newAccess, 200) != sub {
		t.Fatal("incorrect cross-replica rotation")
	}
	if refresh(a, oldRefresh).Code != 400 || refresh(b, newRefresh).Code != 400 {
		t.Fatal("refresh replay did not retire the family")
	}
	info(b, oldAccess, 401)
	info(b, newAccess, 401)
	info(a, socialToken, 200)

	// Apply the live policy through replica A while B keeps its original
	// files and process. Re-enabling must never revive a code or grant.
	change := func(action, version string) string {
		t.Helper()
		tx := service.Begin(t.Context())
		result, err := admin.AdminClient(tx, oidc.ClientCommand{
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
	id, session = seed(peer)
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

	// Register through the same ordinary-user boundary used by the browser.
	// The user here owns the client and is also its first authenticated user.
	dir := t.TempDir()
	check(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<main></main>"), 0600))
	issuerA, err := httpserver.New(service, admin, dir, "", "")
	check(err)
	issuerB, err := httpserver.New(peer, peerOIDC, dir, "", "")
	check(err)
	changeOwned := func(h http.Handler, action string, clientID, version string) oidc.ClientResult {
		t.Helper()
		proof := identity.Random()
		tx := service.Begin(t.Context())
		expires := time.Now().Add(time.Minute)
		check(tx.Create(identity.Key("proof", proof), map[string]any{
			"Account": id, "Purpose": "reauth", "History": service.History, "Session": identity.Key("session", session), "Expires": expires,
		}, expires))
		check(tx.Commit())
		form := oidc.OwnClientCommand{Action: action, Proof: proof, ClientID: clientID, Version: version}
		if action == "create" {
			form.Registration = &oidc.OwnClientRegistration{ClientName: "Notes", RedirectURIs: []string{"https://notes.example/callback"}}
		}
		body, err := json.Marshal(form)
		check(err)
		req := httptest.NewRequest("POST", service.Issuer+"/api/clients", strings.NewReader(string(body)))
		req.Header.Set("Origin", service.Issuer)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out oidc.ClientResult
		check(json.Unmarshal(w.Body.Bytes(), &out))
		if w.Code != 200 || out.ClientSecret == "" || !out.Client.SelfService {
			t.Fatalf("self-service %s failed, HTTP %d", action, w.Code)
		}
		return out
	}
	own := changeOwned(issuerA, "create", "", "")
	notes := client{own.Client.ClientID, own.Client.ClientName, own.Client.RedirectURIs[0], own.ClientSecret, identity.Random()}
	access := token(redeem(b, notes, approvedCode(notes, "openid")))
	subject := info(a, newToken, 200)
	if info(a, access, 200) != subject {
		t.Fatal("self-service subject differs from operator client")
	}
	rotated := changeOwned(issuerB, "rotate", notes.id, own.Client.Version)
	info(a, access, 401)
	code = authorize(a, notes)
	if redeem(b, notes, code).Code != http.StatusUnauthorized {
		t.Fatal("previous credential still accepted")
	}
	notes.secret = rotated.ClientSecret
	access = token(redeem(a, notes, code))
	if info(b, access, 200) != subject {
		t.Fatal("secret rotation changed the identifier")
	}

	// Delete the developer on the other replica. Its reserved client ID
	// remains visible to administrators but can no longer be enabled.
	_, err = peer.Operator(t.Context(), identity.OperatorRequest{Action: "delete", Account: id})
	check(err)
	tx := service.Begin(t.Context())
	inventory, err := admin.AdminClients(tx)
	check(err)
	check(tx.Commit())
	found := false
	for _, v := range inventory.Clients {
		if v.ClientID != notes.id {
			continue
		}
		found = true
		if v.Enabled || v.Version == rotated.Client.Version {
			t.Fatal("deleting owner did not close the application")
		}
		_, err = admin.AdminClient(service.Begin(t.Context()), oidc.ClientCommand{Action: "enable", ClientID: notes.id, Version: v.Version})
		if !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatal("deleted owner's client eligible for reactivation")
		}
	}
	if !found {
		t.Fatal("owner deletion lost the registration reservation")
	}
	info(a, access, 401)

	t.Run("Appearance", func(t *testing.T) { checkAppearance(t, service, peer) })
	t.Run("Terms", func(t *testing.T) { checkTerms(t, service, peer) })
}
