package oidc

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

const (
	issuer   = "https://id.example"
	secret   = "a test secret&more"
	verifier = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
)

type fixture struct {
	t              *testing.T
	s              *identity.Service
	now            time.Time
	keys, clients  string
	doc            clientFile
	key, clientKey *rsa.PrivateKey
	handler        *http.ServeMux
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	must(t, err)
	must(t, os.WriteFile(path, b, 0600))
}

func (f *fixture) setKeys(rev int, kid string, k *rsa.PrivateKey, old *rsa.PrivateKey) {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	must(f.t, err)
	keys := []map[string]string{{"kid": kid, "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))}}
	if old != nil {
		pub, err := x509.MarshalPKIXPublicKey(&old.PublicKey)
		must(f.t, err)
		keys = append(keys, map[string]string{"kid": "one", "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub}))})
	}
	writeJSON(f.t, f.keys, map[string]any{"revision": rev, "active_kid": kid, "keys": keys})
}

func (f *fixture) open() *http.ServeMux {
	f.t.Helper()
	writeJSON(f.t, f.clients, f.doc)
	srv, err := New(f.s, f.clients, f.keys)
	must(f.t, err)
	mux := http.NewServeMux()
	srv.Register(mux)
	return mux
}

func (f *fixture) session(raw string) {
	tx := f.s.Begin(f.t.Context())
	k := identity.Key("session", raw)
	sess := identity.Session{ID: k, History: f.s.History, AccountID: "a", AuthTime: f.now, LastActivity: f.now, Idle: time.Hour, Lifetime: 4 * time.Hour}
	must(f.t, tx.Create(k, sess, f.now.Add(time.Hour)))
	must(f.t, tx.Commit())
}

func setup(t *testing.T) *fixture {
	t.Helper()
	tmp := t.TempDir()
	f := &fixture{t: t, now: time.Unix(1700000000, 0).UTC(), keys: filepath.Join(tmp, "keys"), clients: filepath.Join(tmp, "clients")}
	f.s = &identity.Service{Store: teststore.New(), Issuer: issuer, History: "current", Now: func() time.Time { return f.now },
		CodeTTL: time.Minute, IDTokenTTL: 5 * time.Minute, FlowTTL: 10 * time.Minute, AccessTokenTTL: 5 * time.Minute,
		Idle: time.Hour, Lifetime: 4 * time.Hour, RateLimit: 100, RateWindow: time.Minute, AuditTTL: time.Hour, ReceiptTTL: time.Hour}
	must(t, f.s.BeginBootstrap(t.Context(), ""))
	var err error
	f.key, err = rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	f.clientKey, err = rsa.GenerateKey(rand.Reader, 2048)
	must(t, err)
	f.setKeys(1, "one", f.key, nil)
	f.doc.Revision = 1
	for _, id := range []string{"blog", "social", "partner", "jwt"} {
		c := &client{ID: id, Name: "app-" + id, Redirects: []string{"https://group.example/" + id + "?local=1"}, Owner: "team",
			Scope: "openid email profile", Claims: []string{"email", "email_verified", "nickname"}, FirstParty: id != "social", Enabled: true,
			AuthMethod: secretBasic, SecretHash: digest(secret)}
		if id == "partner" {
			c.Redirects = []string{"https://other.example/cb"}
			c.Owner = "other"
		}
		if id == "jwt" {
			c.AuthMethod = privateJWT
			c.SecretHash = ""
			c.JWKS.Keys = []jwk{public("client-key", &f.clientKey.PublicKey)}
		}
		f.doc.Clients = append(f.doc.Clients, c)
	}
	f.handler = f.open()
	tx := f.s.Begin(t.Context())
	must(t, tx.Create(identity.Key("account", "a"), identity.Account{ID: "a", Email: "test@example.org", Status: "active"}, time.Time{}))
	must(t, tx.Create(identity.Key("profile", "a"), map[string]string{"nickname": "Test", "locale": "en"}, time.Time{}))
	must(t, tx.Commit())
	f.session("first")
	return f
}

func (f *fixture) params(id string) url.Values {
	for _, c := range f.doc.Clients {
		if c.ID == id {
			return url.Values{
				"response_type": {"code"}, "client_id": {id}, "redirect_uri": {c.Redirects[0]},
				"scope": {"openid email profile"}, "nonce": {"opaque"}, "state": {"a+b=&?"}, "code_challenge": {digest(verifier)}, "code_challenge_method": {"S256"},
			}
		}
	}
	panic(id)
}

func (f *fixture) do(method, path, raw string, params any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var body []byte
	if params != nil {
		body, _ = json.Marshal(params)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	if raw != "" {
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: raw})
	}
	req.Header.Set("Origin", issuer)
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func data(t *testing.T, w *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if w.Code != status {
		t.Fatalf("expected HTTP %d, got %d: %s", status, w.Code, w.Body)
	}
	var result map[string]any
	must(t, json.Unmarshal(w.Body.Bytes(), &result))
	return result
}

func location(t *testing.T, w *httptest.ResponseRecorder) *url.URL {
	t.Helper()
	if w.Code != http.StatusSeeOther {
		t.Fatalf("missing redirect: %d %s", w.Code, w.Body)
	}
	u, err := w.Result().Location()
	must(t, err)
	return u
}

func (f *fixture) code(id, scope string) string {
	f.t.Helper()
	q := f.params(id)
	q.Set("scope", scope)
	w := f.do("GET", "/authorize?"+q.Encode(), "first", nil)
	u := location(f.t, w)
	if u.Path == "/consent" {
		u = f.acceptConsent(w, "first")
	}
	if u.Query().Get("code") == "" || u.Query().Get("state") != q.Get("state") {
		f.t.Fatalf("unexpected redirect %s", u)
	}
	return u.Query().Get("code")
}

func (f *fixture) redeem(id, code, v, assertion string) *httptest.ResponseRecorder {
	q := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {f.params(id).Get("redirect_uri")}, "code_verifier": {v}}
	if assertion != "" {
		q.Set("client_assertion_type", assertionType)
		q.Set("client_assertion", assertion)
	}
	req := httptest.NewRequest("POST", "/token", strings.NewReader(q.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if assertion == "" {
		req.SetBasicAuth(id, url.QueryEscape(secret))
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func (f *fixture) info(token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/userinfo", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	return w
}

func TestAuthorizationAndReplay(t *testing.T) {
	f := setup(t)
	meta := data(t, f.do("GET", "/.well-known/openid-configuration", "", nil), 200)
	if meta["issuer"] != issuer || meta["jwks_uri"] != issuer+"/jwks" || len(meta["subject_types_supported"].([]any)) != 1 || meta["subject_types_supported"].([]any)[0] != "public" {
		t.Fatal(meta)
	}
	var keys keySet
	must(t, json.Unmarshal(f.do("GET", "/jwks", "", nil).Body.Bytes(), &keys))
	code := f.approveCode(f.params("blog"))
	if data(t, f.redeem("blog", code, "z"+verifier, ""), 400)["error"] != "invalid_grant" {
		t.Fatal("PKCE")
	}
	tokens := data(t, f.redeem("blog", code, verifier, ""), 200)
	access := tokens["access_token"].(string)
	a := parseAssertion(tokens["id_token"].(string))
	if a == nil || len(keys.Keys) != 1 || jwtString(a.header["kid"]) != keys.Keys[0].Kid {
		t.Fatal("bad signed ID token")
	}
	must(t, rsa.VerifyPKCS1v15(keys.Keys[0].rsaKey(), crypto.SHA256, a.hash[:], a.signature))
	claims := data(t, f.info(access), 200)
	sub := jwtString(a.payload["sub"])
	if sub == "" || sub != claims["sub"] || jwtString(a.payload["iss"]) != issuer || jwtString(a.payload["aud"]) != "blog" ||
		jwtString(a.payload["nonce"]) != "opaque" || a.payload["email"] != nil || a.payload["nickname"] != nil ||
		claims["nickname"] != "Test" || claims["locale"] != nil || claims["email_verified"] != true || claims["email"] != "test@example.org" {
		t.Fatalf("incorrect claims %+v", claims)
	}
	for _, id := range []string{"social", "partner"} {
		resp := data(t, f.redeem(id, f.code(id, "openid"), verifier, ""), 200)
		got := data(t, f.info(resp["access_token"].(string)), 200)
		idToken := parseAssertion(resp["id_token"].(string))
		if len(got) != 1 || got["sub"] != sub || idToken == nil ||
			jwtString(idToken.payload["sub"]) != sub || jwtString(idToken.payload["aud"]) != id {
			t.Fatalf("incorrect public subject or audience for %s: %v", id, got)
		}
	}
	data(t, f.redeem("blog", identity.Random(), verifier, ""), 400)
	data(t, f.redeem("blog", code, "x"+verifier, ""), 400)
	data(t, f.redeem("partner", code, verifier, ""), 400)
	data(t, f.info(access), 200)
	data(t, f.redeem("blog", code, verifier, ""), 400)
	data(t, f.info(access), 401)
}

func TestInteractivePromptsAndConsent(t *testing.T) {
	f := setup(t)
	q := f.params("social")
	q.Set("prompt", "none")
	for sid, expected := range map[string]string{"": "login_required", "first": "consent_required"} {
		got := location(t, f.do("GET", "/authorize?"+q.Encode(), sid, nil))
		if got.Query().Get("error") != expected {
			t.Fatal(got)
		}
	}
	q.Set("prompt", "login select_account consent")
	q.Set("max_age", "0")
	f.session("also-before")
	f.now = f.now.Add(100 * time.Millisecond)
	w := f.do("GET", "/authorize?"+q.Encode(), "first", nil)
	login := location(t, w)
	if login.Path != "/login" || login.Query().Get("select") != "1" {
		t.Fatal(login)
	}
	handle := login.Query().Get("flow")
	cookie := w.Result().Cookies()[0]
	body := map[string]any{"flow": handle}
	data(t, f.do("POST", "/api/resume", "first", body, cookie), 400)
	// A different session created earlier in this second is not fresh.
	data(t, f.do("POST", "/api/resume", "also-before", body, cookie), 400)
	f.session("next")
	data(t, f.do("POST", "/api/resume", "next", body), 400)
	d := data(t, f.do("POST", "/api/resume", "next", body, cookie), 200)
	if d["redirect"] != "/consent?flow="+handle {
		t.Fatal(d)
	}
	view := data(t, f.do("GET", "/api/consent?flow="+handle, "next", nil, cookie), 200)
	if view["client_id"] != "social" || view["redirect_uri"] != q.Get("redirect_uri") || view["self_service"] != false ||
		view["email"] != "test@example.org" || len(view["claims"].([]any)) != 3 {
		t.Fatal(view)
	}
	body["allow"] = true
	data(t, f.do("POST", "/api/consent", "first", body, cookie), 400)
	d = data(t, f.do("POST", "/api/consent", "next", body, cookie), 200)
	data(t, f.do("POST", "/api/consent", "next", body, cookie), 400)
	callback, err := url.Parse(d["redirect"].(string))
	must(t, err)
	tokens := data(t, f.redeem("social", callback.Query().Get("code"), verifier, ""), 200)
	raw := tokens["access_token"].(string)
	if len(data(t, f.info(raw), 200)) != 4 {
		t.Fatal("missing granted information")
	}
	if len(data(t, f.do("GET", "/api/consents", "next", nil), 200)["clients"].([]any)) != 1 {
		t.Fatal("missing consent")
	}
	must(t, f.s.Withdraw(t.Context(), "next", "social"))
	if len(data(t, f.info(raw), 200)) != 1 {
		t.Fatal("withdrawal was ignored")
	}
}

func TestPublicSubjectAcrossConcurrentFirstApprovals(t *testing.T) {
	f := setup(t)
	replica := *f
	replica.handler = replica.open()
	type request struct {
		server   *fixture
		client   string
		handle   string
		cookie   *http.Cookie
		response *httptest.ResponseRecorder
	}
	requests := []*request{{server: f, client: "blog"}, {server: &replica, client: "partner"}}
	for _, r := range requests {
		q := r.server.params(r.client)
		q.Set("scope", "openid")
		r.handle, r.cookie = r.server.consentPrompt(q)
	}
	var wg sync.WaitGroup
	for _, r := range requests {
		wg.Go(func() {
			r.response = r.server.do("POST", "/api/consent", "first", map[string]any{"flow": r.handle, "allow": true}, r.cookie)
		})
	}
	wg.Wait()
	var subject string
	for _, r := range requests {
		callback, err := url.Parse(data(t, r.response, 200)["redirect"].(string))
		must(t, err)
		token := f.token(r.client, callback.Query().Get("code"))
		sub := data(t, f.info(token), 200)["sub"].(string)
		if sub == "" || subject != "" && subject != sub {
			t.Fatal("concurrent approvals did not agree on one public subject")
		}
		subject = sub
	}
}

func TestConcurrentExchangeTwoReplicas(t *testing.T) {
	f := setup(t)
	replica := *f
	replica.handler = replica.open()
	code := f.code("blog", "openid")
	results := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for _, server := range []*fixture{f, &replica} {
		wg.Go(func() { results <- server.redeem("blog", code, verifier, "") })
	}
	wg.Wait()
	a, b := <-results, <-results
	if a.Code != 200 {
		a, b = b, a
	}
	token := data(t, a, 200)["access_token"].(string)
	if data(t, b, 400)["error"] != "invalid_grant" {
		t.Fatal("loser")
	}
	data(t, f.info(token), 401)
}

func TestPrivateKeyJWT(t *testing.T) {
	f := setup(t)
	ring := signingKeys{active: "client-key", private: f.clientKey}
	makeJWT := func(aud string, exp int64) string {
		token, err := ring.sign(map[string]any{"iss": "jwt", "sub": "jwt", "aud": aud, "jti": identity.Random(), "exp": exp})
		must(t, err)
		return token
	}
	exp := f.now.Add(time.Minute).Unix()
	jwt := makeJWT(issuer+"/token", exp)
	code := f.code("jwt", "openid")
	for _, bad := range []string{makeJWT(issuer, exp), makeJWT(issuer+"/token", f.now.Unix()), "bad.jwt.value", jwt + "A"} {
		if data(t, f.redeem("jwt", code, verifier, bad), 401)["error"] != "invalid_client" {
			t.Fatal("assertion accepted")
		}
	}
	result := data(t, f.redeem("jwt", code, verifier, jwt), 200)
	data(t, f.redeem("jwt", code, verifier, jwt), 401)
	data(t, f.info(result["access_token"].(string)), 200)
}

func TestClientRevisionsAndKeyRotation(t *testing.T) {
	f := setup(t)
	q := f.params("blog")
	q.Set("scope", "openid email")
	access := data(t, f.redeem("blog", f.approveCode(q), verifier, ""), 200)["access_token"].(string)
	before := f.handler
	pending := f.code("blog", "openid")
	f.doc.Revision++
	f.doc.Clients[0].FirstParty = false
	after := f.open()
	data(t, f.info(access), 503)
	f.handler = after
	if len(data(t, f.info(access), 200)) != 3 {
		t.Fatal("reclassification changed an explicitly approved grant")
	}
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	f.doc.Revision++
	f.doc.Clients[0].Enabled = false
	f.handler = f.open()
	data(t, f.info(access), 401)
	f.doc.Revision++
	f.doc.Clients[0].Redirects = []string{"https://new.example/cb"}
	f.handler = f.open()
	data(t, f.info(access), 401)
	data(t, f.do("GET", "/authorize?"+f.params("blog").Encode(), "first", nil), 400)
	f.setKeys(2, "two", f.clientKey, nil)
	writeJSON(t, f.clients, f.doc)
	if _, err := New(f.s, f.clients, f.keys); !errors.Is(err, errPolicy) {
		t.Fatal("lost verification key", err)
	}
	f.setKeys(2, "two", f.clientKey, f.key)
	f.handler = f.open()
	keys := data(t, f.do("GET", "/jwks", "", nil), 200)["keys"].([]any)
	if len(keys) != 2 {
		t.Fatal("missing previous key")
	}
	f.now = f.now.Add(f.s.IDTokenTTL)
	f.setKeys(3, "two", f.clientKey, nil)
	f.handler = f.open()
	if len(data(t, f.do("GET", "/jwks", "", nil), 200)["keys"].([]any)) != 1 {
		t.Fatal("retired key still published")
	}
	f.handler = before
	data(t, f.do("GET", "/jwks", "", nil), 503)
}

func TestMultipleRedirectHostsAndInvalidInputs(t *testing.T) {
	f := setup(t)
	f.doc.Revision++
	c := f.doc.Clients[0]
	c.Redirects = []string{"https://Blog.example/cb", "https://social.example/cb"}
	f.handler = f.open()
	for _, redirect := range c.Redirects {
		q := f.params("blog")
		q.Set("redirect_uri", redirect)
		handle, cookie := f.consentPrompt(q)
		view := data(t, f.do("GET", "/api/consent?flow="+handle, "first", nil, cookie), 200)
		if view["redirect_uri"] != redirect {
			t.Fatal("prompt changed the registered redirect")
		}
	}
	q := f.params("blog")
	q.Set("redirect_uri", "https://blog.example/cb")
	if w := f.do("GET", "/authorize?"+q.Encode(), "first", nil); w.Code != 400 || w.Header().Get("Location") != "" {
		t.Fatal("redirected to untrusted URI")
	}
	for name, value := range map[string]string{
		"prompt": "none login", "code_challenge_method": "plain", "max_age": "-1", "scope": "openid offline_access",
		"sector_identifier_uri": "https://other.example/manifest", "subject_type": "public",
	} {
		q = f.params("blog")
		q.Set(name, value)
		if u := location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)); u.Query().Get("error") == "" {
			t.Fatal("bad authorization accepted", name)
		}
	}
}

func TestSessionAndGrantDeadlines(t *testing.T) {
	f := setup(t)
	f.token("blog", f.code("blog", "openid"))
	q := f.params("blog")
	q.Set("prompt", "none")
	q.Set("max_age", "5")
	q.Set("scope", "openid")
	f.now = f.now.Add(5 * time.Second)
	u := location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil))
	code := u.Query().Get("code")
	if code == "" {
		t.Fatal("max_age equality should permit reuse")
	}
	f.now = f.now.Add(time.Second)
	u = location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil))
	if u.Query().Get("error") != "login_required" {
		t.Fatal("expired max_age")
	}
	tokens := data(t, f.redeem("blog", code, verifier, ""), 200)
	a := parseAssertion(tokens["id_token"].(string))
	var authTime int64
	must(t, json.Unmarshal(a.payload["auth_time"], &authTime))
	if authTime != f.now.Unix()-6 {
		t.Fatal("SSO changed the authentication time")
	}
	pending := f.code("blog", "openid")
	f.now = f.now.Add(f.s.CodeTTL)
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	f.now = f.now.Add(f.s.AccessTokenTTL - f.s.CodeTTL)
	data(t, f.info(tokens["access_token"].(string)), 401)
	login := f.do("GET", "/authorize?"+f.params("blog").Encode(), "", nil)
	handle := location(t, login).Query().Get("flow")
	f.now = f.now.Add(f.s.FlowTTL)
	f.session("recent")
	data(t, f.do("POST", "/api/resume", "recent", map[string]string{"flow": handle}, login.Result().Cookies()[0]), 400)
}

func TestConsentRefusalAndReclassification(t *testing.T) {
	f := setup(t)
	request := func() *httptest.ResponseRecorder {
		return f.do("GET", "/authorize?"+f.params("social").Encode(), "first", nil)
	}
	answer := func(w *httptest.ResponseRecorder, allow bool) *url.URL {
		u := location(t, w)
		if u.Path != "/consent" {
			t.Fatal(u)
		}
		d := data(t, f.do("POST", "/api/consent", "first", map[string]any{
			"flow": u.Query().Get("flow"), "allow": allow,
		}, w.Result().Cookies()[0]), 200)
		dest, err := url.Parse(d["redirect"].(string))
		must(t, err)
		return dest
	}
	if u := answer(request(), false); u.Query().Get("error") != "access_denied" || u.Query().Has("code") {
		t.Fatal("denial issued a grant")
	}
	code := answer(request(), true).Query().Get("code")
	token := data(t, f.redeem("social", code, verifier, ""), 200)["access_token"].(string)
	f.doc.Revision++
	f.doc.Clients[1].FirstParty = true
	f.handler = f.open()
	must(t, f.s.Withdraw(t.Context(), "first", "social"))
	if len(data(t, f.info(token), 200)) != 1 {
		t.Fatal("reclassification bypassed original consent")
	}
}

func TestAuthorityAndSubjectHistory(t *testing.T) {
	f := setup(t)
	access := data(t, f.redeem("blog", f.code("blog", "openid"), verifier, ""), 200)["access_token"].(string)
	sub := data(t, f.info(access), 200)["sub"]
	pending := f.code("blog", "openid")
	tx := f.s.Begin(t.Context())
	key := identity.Key("account", "a")
	var account identity.Account
	_, err := tx.Get(key, &account)
	must(t, err)
	account.Epoch++
	must(t, tx.Put(key, account, time.Time{}))
	must(t, tx.Commit())
	data(t, f.info(access), 401)
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	tx = f.s.Begin(t.Context())
	reused, err := tx.Subject("a", true)
	must(t, err)
	recreated, err := tx.Subject("new-account", true)
	must(t, err)
	if reused != sub || recreated == sub {
		t.Fatal("subject reservation changed")
	}
	must(t, tx.Commit())
	tx = f.s.Begin(t.Context())
	k := identity.Key("owner", reused)
	_, err = tx.Get(k, nil)
	must(t, err)
	must(t, tx.Delete(k))
	must(t, tx.Commit())
	if _, err = f.s.Begin(t.Context()).Subject("a", true); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("broken reservation was silently repaired")
	}
}

func TestRegistrationFilePreflight(t *testing.T) {
	f := setup(t)
	must(t, ValidateFiles(f.clients, f.keys))
	c := *f.doc.Clients[0]
	for _, change := range []func(*client){
		func(c *client) { c.SubjectType = "pairwise" },
		func(c *client) { c.Redirects = []string{"https://other.example/path#fragment"} },
		func(c *client) { c.Redirects = []string{"https://example.org/callback?code=replaced"} },
		func(c *client) { c.Claims = []string{"phone_number"} },
		func(c *client) { c.Scope = "openid" },
		func(c *client) { c.Owner = "" },
		func(c *client) { c.SecretHash = "plaintext" },
	} {
		copy := c
		change(&copy)
		f.doc.Clients[0] = &copy
		writeJSON(t, f.clients, f.doc)
		if ValidateFiles(f.clients, f.keys) == nil {
			t.Fatal("invalid policy accepted")
		}
	}
	f.doc.Clients[0] = &c
	c.SubjectType = "public"
	writeJSON(t, f.clients, f.doc)
	must(t, ValidateFiles(f.clients, f.keys))
	for _, raw := range []string{`{"flow":"a","allow":true,"Allow":false}`, `{"flow":"x","allow":true}{}`} {
		if StrictJSON([]byte(raw), new(map[string]any)) {
			t.Fatal("ambiguous payload accepted")
		}
	}
}

func TestReplicaRequiresAlreadyReconciledPolicy(t *testing.T) {
	f := setup(t)
	ctx := t.Context()
	if _, err := OpenReplica(ctx, f.s, f.clients, f.keys); err == nil {
		t.Fatal("replica served an initializing issuer")
	}
	must(t, f.s.InitAdminCount(ctx))
	must(t, f.s.ReconcileJobs(ctx))
	must(t, f.s.FinishBootstrap(ctx))
	before, err := f.s.Store.Get(ctx, policyKey)
	must(t, err)
	p, err := OpenReplica(ctx, f.s, f.clients, f.keys)
	must(t, err)
	must(t, p.Ready(ctx))
	if _, err := New(f.s, f.clients, f.keys); err == nil {
		t.Fatal("serving process reconciled registration")
	}
	f.s.IDTokenTTL += time.Second
	if _, err := OpenReplica(ctx, f.s, f.clients, f.keys); !errors.Is(err, errPolicy) {
		t.Fatal("extended signing key lifetime during startup", err)
	}
	f.s.IDTokenTTL -= time.Second
	f.doc.Revision++
	writeJSON(t, f.clients, f.doc)
	if _, err := OpenReplica(ctx, f.s, f.clients, f.keys); !errors.Is(err, errPolicy) {
		t.Fatal("registered a new client revision during startup", err)
	}
	after, err := f.s.Store.Get(ctx, policyKey)
	must(t, err)
	if !before.Version.Equal(after.Version) {
		t.Fatal("read-only startup changed policy")
	}
}
