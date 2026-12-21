package identity_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	rp "github.com/anaregdesign/flint/core/examples/relyingparty"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/core/teststore"
)

// Two independent HTTPS apps, each with one browser and its own local rows.
// The lifecycle fixture simulates WebAuthn, mail and storage.
type application struct {
	mu                       sync.Mutex
	server                   *httptest.Server
	client, secret, callback string
	auth                     *rp.Session
	memberships              map[rp.Principal]rp.Membership
	names                    map[rp.Principal]string
}

func newApp(t *testing.T, name string) *application {
	a := &application{client: name, secret: identity.Random(), memberships: map[rp.Principal]rp.Membership{}, names: map[rp.Principal]string{}}
	a.server = httptest.NewTLSServer(a)
	// The public callback is stable even when the app's test listener restarts.
	a.callback = a.server.URL + "/callback"
	t.Cleanup(a.server.Close)
	return a
}

func (a *application) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.URL.Path == "/public" {
		w.WriteHeader(200)
		return
	}
	if a.auth == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	p, ok := a.auth.Authorize(r.Context(), r.Method != http.MethodGet)
	if !ok {
		w.WriteHeader(401)
		return
	}
	m := a.memberships[p]
	switch r.Method + " " + r.URL.Path {
	case "POST /join":
		if name := r.FormValue("name"); name != "" && m.Join(true) == rp.Member && m != rp.Member {
			a.names[p] = name
			a.memberships[p] = rp.Member
		}
	case "POST /leave":
		a.memberships[p] = m.Leave()
		a.auth = nil
	case "POST /publish", "GET /private":
		if m != rp.Member {
			w.WriteHeader(403)
			return
		}
		_, _ = w.Write([]byte(a.names[p]))
	default:
		w.WriteHeader(404)
	}
}

func (a *application) expect(t *testing.T, method, path, name string, want int) {
	t.Helper()
	var res *http.Response
	var err error
	if method == "GET" {
		res, err = a.server.Client().Get(a.server.URL + path)
	} else {
		res, err = a.server.Client().PostForm(a.server.URL+path, url.Values{"name": {name}})
	}
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("%s %s: HTTP %d, want %d", a.client, path, res.StatusCode, want)
	}
	if path == "/publish" && want == 200 {
		b, err := io.ReadAll(res.Body)
		if err != nil || string(b) != name {
			t.Fatal("public name changed")
		}
	}
}

func TestTwoApplicationLifecycle(t *testing.T) {
	f := newLifecycle(t)
	mux := http.NewServeMux()
	issuer := httptest.NewTLSServer(mux)
	defer issuer.Close()
	// Start with the intended origin before binding the test store.
	f.s = f.service(teststore.New(), "shared", f.s.PrivacyKey)
	f.s.Issuer = issuer.URL
	f.s.AccessTokenTTL, f.s.IDTokenTTL, f.s.CodeTTL = time.Hour, 5*time.Minute, time.Minute
	f.s.FlowTTL = time.Minute
	f.ok(f.s.BeginBootstrap(f.ctx, ""))
	f.ok(f.s.InitAdminCount(f.ctx))
	blog, social := newApp(t, "blog"), newApp(t, "social")
	var clients []map[string]any
	for _, a := range []*application{blog, social} {
		clients = append(clients, map[string]any{"client_id": a.client, "client_name": a.client, "enabled": true, "scope": "openid", "owner": a.client,
			"redirect_uris": []string{a.callback}, "token_endpoint_auth_method": "client_secret_basic", "client_secret_sha256": identity.Digest([]byte(a.secret))})
	}
	file := func(name string, doc any) string {
		b, err := json.Marshal(doc)
		f.ok(err)
		p := filepath.Join(t.TempDir(), name)
		f.ok(os.WriteFile(p, b, 0600))
		return p
	}
	signing, err := rsa.GenerateKey(rand.Reader, 2048)
	f.ok(err)
	der, err := x509.MarshalPKCS8PrivateKey(signing)
	f.ok(err)
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	provider, err := oidc.New(f.s, file("clients", map[string]any{"revision": 1, "clients": clients}),
		file("signing", map[string]any{"revision": 1, "active_kid": "key", "keys": []map[string]string{{"kid": "key", "pem": key}}}))
	f.ok(err)
	provider.Register(mux)
	f.ok(f.s.ReconcileJobs(f.ctx))
	f.ok(f.s.FinishBootstrap(f.ctx))
	browser := *issuer.Client()
	browser.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	// The test driver handles the callback for each RP. Pin its signing key
	// directly and verify the actual code exchange before starting the RP session.
	connect := func(a *application, sid string, first bool) rp.Principal {
		t.Helper()
		verifier, state, nonce := identity.Random(), identity.Random(), identity.Random()
		callback := a.callback
		q := url.Values{"response_type": {"code"}, "scope": {"openid"}, "prompt": {"none"}, "client_id": {a.client}, "redirect_uri": {callback}, "state": {state}, "nonce": {nonce},
			"code_challenge_method": {"S256"}, "code_challenge": {identity.Digest([]byte(verifier))}}
		if first {
			q.Del("prompt")
		}
		req, err := http.NewRequest("GET", issuer.URL+"/authorize?"+q.Encode(), nil)
		f.ok(err)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
		resp, err := browser.Do(req)
		f.ok(err)
		resp.Body.Close()
		location, err := resp.Location()
		f.ok(err)
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatal("missing authorization redirect")
		}
		if first {
			if location.Path != "/consent" {
				t.Fatal("silent first connection")
			}
			body, err := json.Marshal(map[string]any{"flow": location.Query().Get("flow"), "allow": true})
			f.ok(err)
			req, err = http.NewRequest("POST", issuer.URL+"/api/consent", strings.NewReader(string(body)))
			f.ok(err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", issuer.URL)
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
			req.AddCookie(resp.Cookies()[0])
			resp, err = browser.Do(req)
			f.ok(err)
			var result struct{ Redirect string }
			f.ok(json.NewDecoder(resp.Body).Decode(&result))
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatal("consent failed")
			}
			location, err = url.Parse(result.Redirect)
			f.ok(err)
		}
		if location.Query().Get("state") != state || location.Query().Get("code") == "" || strings.Split(location.String(), "?")[0] != callback {
			t.Fatal("authorization did not return to its RP")
		}
		form := url.Values{"grant_type": {"authorization_code"}, "code": {location.Query().Get("code")}, "code_verifier": {verifier}, "redirect_uri": {callback}}
		req, err = http.NewRequest("POST", issuer.URL+"/token", strings.NewReader(form.Encode()))
		f.ok(err)
		req.SetBasicAuth(a.client, a.secret)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		start := time.Now()
		resp, err = browser.Do(req)
		f.ok(err)
		defer resp.Body.Close()
		var tokens struct {
			ID       string `json:"id_token"`
			Access   string `json:"access_token"`
			Lifetime int    `json:"expires_in"`
		}
		f.ok(json.NewDecoder(resp.Body).Decode(&tokens))
		parts := strings.Split(tokens.ID, ".")
		if resp.StatusCode != 200 || len(parts) != 3 {
			t.Fatal("exchange failed")
		}
		decode := func(x string) []byte {
			b, e := base64.RawURLEncoding.DecodeString(x)
			f.ok(e)
			return b
		}
		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		f.ok(rsa.VerifyPKCS1v15(&signing.PublicKey, crypto.SHA256, digest[:], decode(parts[2])))
		var id struct {
			Iss, Sub, Aud, Nonce string
			Exp                  int64
		}
		f.ok(json.Unmarshal(decode(parts[1]), &id))
		if id.Iss != issuer.URL || id.Sub == "" || id.Aud != a.client || id.Nonce != nonce || f.now.Unix() >= id.Exp {
			t.Fatal("bad identity")
		}
		user := rp.Principal{Issuer: id.Iss, Subject: id.Sub}
		auth, err := rp.Begin(f.ctx, issuer.URL, user, tokens.Access, start.Add(time.Duration(tokens.Lifetime-1)*time.Second), browser.Transport)
		f.ok(err)
		a.mu.Lock()
		a.auth = auth
		a.mu.Unlock()
		return user
	}

	blog.expect(t, "GET", "/public", "", 200)
	blog.expect(t, "GET", "/private", "", 401)
	id := f.signup(address, "primary")
	sid := f.login(id, "primary")
	user := connect(blog, sid, true)
	if connect(social, sid, true) != user {
		t.Fatal("different subjects across approved clients")
	}
	blog.expect(t, "GET", "/private", "", 403)
	blog.expect(t, "POST", "/join", "Author", 200)
	social.expect(t, "POST", "/join", "@fox", 200)
	social.expect(t, "POST", "/leave", "", 200)
	social.expect(t, "GET", "/private", "", 401)
	connect(social, sid, false)
	social.expect(t, "POST", "/publish", "", 403)
	blog.expect(t, "POST", "/publish", "Author", 200)
	social.expect(t, "POST", "/join", "@fox", 200)
	social.mu.Lock()
	social.memberships[user] = rp.Restricted
	social.mu.Unlock()
	connect(social, sid, false)
	social.expect(t, "POST", "/leave", "", 200)
	connect(social, sid, false)
	social.expect(t, "POST", "/join", "@new", 200)
	social.expect(t, "POST", "/publish", "", 403)
	f.operator("suspend", id)
	blog.expect(t, "POST", "/publish", "", 401)
	social.expect(t, "POST", "/publish", "", 401)
	f.operator("reinstate", id)
	sid = f.login(id, "primary")
	if connect(blog, sid, false) != user || connect(social, sid, false) != user {
		t.Fatal("unexpected principal after reinstatement")
	}
	f.addBackup(id, sid)
	backup := f.login(id, "backup")
	f.ok(f.s.ChangeSecurity(f.ctx, backup, identity.SecurityChange{
		Action: "lost-key", ID: "primary", Proof: f.proof(backup, id, "backup"),
	}))
	blog.expect(t, "POST", "/publish", "", 401)
	social.expect(t, "POST", "/publish", "", 401)
	sid = f.login(id, "backup")
	connect(blog, sid, false)
	connect(social, sid, false)
	f.delivered("key-removed")
	grant := f.verify(f.request("recovery", address))
	_, err = f.finish("", f.begin("recovery", "", grant, ""), id, "replacement")
	f.ok(err)
	blog.expect(t, "POST", "/publish", "", 401)
	social.expect(t, "POST", "/publish", "", 401)
	sid = f.login(id, "replacement")
	if connect(blog, sid, false) != user || connect(social, sid, false) != user {
		t.Fatal("unexpected principal after recovery")
	}
	blog.expect(t, "POST", "/publish", "Author", 200)
	// Take the social endpoint offline. Resume with the old session after deletion.
	social.server.Close()
	f.operator("delete", id)
	social.server = httptest.NewTLSServer(social)
	defer social.server.Close()
	social.expect(t, "POST", "/publish", "", 401)
	blog.expect(t, "POST", "/publish", "", 401)
	blog.expect(t, "GET", "/public", "", 200)
	fresh := f.signup(address, "new")
	sid = f.login(fresh, "new")
	if connect(blog, sid, true) == user || connect(social, sid, true) == user {
		t.Fatal("identifier reassigned")
	}
	blog.expect(t, "GET", "/private", "", 403)
	social.expect(t, "GET", "/private", "", 403)
	blog.expect(t, "POST", "/join", "Another author", 200)
	social.expect(t, "POST", "/join", "@new", 200)
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Disconnect(sid, f.proof(sid, fresh, "new"), social.client))
	f.ok(tx.Commit())
	social.expect(t, "POST", "/publish", "", 401)
	blog.expect(t, "POST", "/publish", "Another author", 200)
}
