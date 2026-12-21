package oidc

import (
	"crypto"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func (f *fixture) postForm(path, clientID string, values url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if clientID != "" {
		r.SetBasicAuth(clientID, url.QueryEscape(secret))
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func (f *fixture) introspection(clientID, token string) map[string]any {
	f.t.Helper()
	return data(f.t, f.postForm("/introspect", clientID, url.Values{"token": {token}}), 200)
}

func enableRefresh(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.doc.Revision++
	f.doc.Clients[0].AllowRefresh = true
	f.doc.Clients[0].CheckRecovery = true
	f.handler = f.open()
	return f
}

func renew(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}
}

func (f *fixture) refreshPair() (string, string, string) {
	f.t.Helper()
	q := f.params("blog")
	q.Set("scope", "openid offline_access")
	code := f.approveCode(q)
	tokens := data(f.t, f.redeem("blog", code, verifier, ""), 200)
	return code, tokens["access_token"].(string), tokens["refresh_token"].(string)
}

func TestRefreshReplayAndRevocation(t *testing.T) {
	f := enableRefresh(t)
	q := f.params("blog")
	q.Set("scope", "openid offline_access")
	q.Set("prompt", "none")
	if got := location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error"); got != "consent_required" {
		t.Fatal(got)
	}
	_, access, refresh := f.refreshPair()
	initial := f.introspection("blog", access)
	if initial["active"] != true || initial["recovery_locked"] != false || initial["aud"] != "blog" {
		t.Fatal(initial)
	}
	if len(f.introspection("social", access)) != 1 {
		t.Fatal("cross-client introspection")
	}
	tx := f.s.Begin(t.Context())
	a, err := f.s.Account(tx, "a", 0)
	must(t, err)
	a.RecoveryLocked = true
	must(t, tx.Put(identity.Key("account", a.ID), a, time.Time{}))
	must(t, tx.Commit())
	if f.introspection("blog", access)["recovery_locked"] != true {
		t.Fatal("stale recovery check")
	}
	data(t, f.postForm("/token", "social", renew(refresh)), 400)
	expanded := renew(refresh)
	expanded.Set("scope", "openid email offline_access")
	data(t, f.postForm("/token", "blog", expanded), 400)
	next := data(t, f.postForm("/token", "blog", renew(refresh)), 200)
	nextAccess := next["access_token"].(string)
	nextRefresh := next["refresh_token"].(string)
	if nextRefresh == refresh || nextAccess == access || next["id_token"] != nil {
		t.Fatal("rotation did not replace handles")
	}
	data(t, f.info(nextAccess), 200)
	data(t, f.postForm("/token", "blog", renew(refresh)), 400)
	data(t, f.info(nextAccess), 401)
	data(t, f.info(access), 401)
	data(t, f.postForm("/token", "blog", renew(nextRefresh)), 400)

	for _, byRefresh := range []bool{false, true} {
		_, access, refresh = f.refreshPair()
		token := access
		if byRefresh {
			token = refresh
		}
		for _, clientID := range []string{"social", "blog", "blog"} {
			w := f.postForm("/revoke", clientID, url.Values{"token": {token}})
			if w.Code != 200 || w.Body.Len() != 0 {
				t.Fatal("revocation response disclosed state", w.Code)
			}
			if (f.introspection("blog", access)["active"] == true) != (clientID == "social") {
				t.Fatal("incorrect revocation owner")
			}
		}
		data(t, f.postForm("/token", "blog", renew(refresh)), 400)
	}
}

func TestConcurrentRefreshRetiresWinnerAcrossReplicas(t *testing.T) {
	f := enableRefresh(t)
	_, _, refresh := f.refreshPair()
	replica := *f
	replica.handler = replica.open()
	answers := make(chan *httptest.ResponseRecorder, 2)
	for _, rep := range []*fixture{f, &replica} {
		go func() { answers <- rep.postForm("/token", "blog", renew(refresh)) }()
	}
	first, second := <-answers, <-answers
	if first.Code != 200 {
		first, second = second, first
	}
	winner := data(t, first, 200)
	if data(t, second, 400)["error"] != "invalid_grant" {
		t.Fatal("two accepted rotations")
	}
	data(t, f.info(winner["access_token"].(string)), 401)
	data(t, f.postForm("/token", "blog", renew(winner["refresh_token"].(string))), 400)
}

func TestFamilyDeadlineAndCodeReplay(t *testing.T) {
	f := enableRefresh(t)
	code, _, refresh := f.refreshPair()
	f.now = f.now.Add(f.s.AccessTokenTTL)
	fresh := data(t, f.postForm("/token", "blog", renew(refresh)), 200)
	access := fresh["access_token"].(string)
	data(t, f.info(access), 200)
	data(t, f.redeem("blog", code, verifier, ""), 400)
	data(t, f.info(access), 401)
	_, _, refresh = f.refreshPair()
	f.now = f.now.Add(f.s.Lifetime - f.s.AccessTokenTTL - 2*time.Second)
	last := data(t, f.postForm("/token", "blog", renew(refresh)), 200)
	if last["expires_in"] != float64(2) {
		t.Fatal("access token outlived family")
	}
	f.now = f.now.Add(2 * time.Second)
	data(t, f.info(last["access_token"].(string)), 401)
	data(t, f.postForm("/token", "blog", renew(last["refresh_token"].(string))), 400)
}

func TestNativeAudienceAndPKCE(t *testing.T) {
	f := setup(t)
	f.doc.Revision++
	mobile := *f.doc.Clients[1]
	mobile.AuthMethod, mobile.SecretHash = publicNative, ""
	mobile.ResourceClientID, mobile.AllowRefresh = "blog", true
	mobile.ID = "mobile"
	mobile.Redirects = []string{"https://group.example/app/callback"}
	f.doc.Clients = append(f.doc.Clients, &mobile)
	f.handler = f.open()
	q := f.params("mobile")
	q.Set("scope", "openid api offline_access")
	q.Set("resource", issuer+"/resources/blog")
	invalid := func(name, value, code string) {
		t.Helper()
		before := q.Get(name)
		q.Set(name, value)
		if got := location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error"); got != code {
			t.Fatal(name, got)
		}
		q.Set(name, before)
	}
	invalid("resource", issuer+"/resources/partner", "invalid_target")
	invalid("scope", "openid api profile", "invalid_scope")
	invalid("code_challenge_method", "plain", "invalid_request")
	invalid("prompt", "none", "consent_required")
	q.Del("prompt")
	code := f.approveCode(q)
	exchange := url.Values{"grant_type": {"authorization_code"}, "client_id": {"mobile"}, "code": {code},
		"redirect_uri": {q.Get("redirect_uri")}, "code_verifier": {"x" + verifier}}
	data(t, f.postForm("/token", "", exchange), 400)
	exchange.Set("code_verifier", verifier)
	exchange.Set("resource", issuer+"/resources/partner")
	data(t, f.postForm("/token", "", exchange), 400)
	exchange.Set("resource", q.Get("resource"))
	data(t, f.postForm("/token", "mobile", exchange), 401)
	tokens := data(t, f.postForm("/token", "", exchange), 200)
	raw := tokens["access_token"].(string)
	data(t, f.info(raw), 401)
	data(t, f.postForm("/introspect", "", url.Values{"client_id": {"mobile"}, "token": {raw}}), 401)
	if v := f.introspection("blog", raw); v["active"] != true || v["client_id"] != "mobile" || v["aud"] != "blog" || v["recovery_locked"] != nil {
		t.Fatal(v)
	}
	if v := f.introspection("partner", raw); v["active"] != false || len(v) != 1 {
		t.Fatal(v)
	}
	again := renew(tokens["refresh_token"].(string))
	again.Set("client_id", "mobile")
	next := data(t, f.postForm("/token", "", again), 200)
	active := next["access_token"].(string)
	if f.introspection("blog", active)["active"] != true {
		t.Fatal("rotated API token missing")
	}
	f.change(f.admin(), ClientCommand{Action: "revoke", ClientID: "blog", Version: "1"})
	if f.introspection("blog", active)["active"] != false {
		t.Fatal("resource revocation failed")
	}
	again.Set("refresh_token", next["refresh_token"].(string))
	data(t, f.postForm("/token", "", again), 400)
}

func TestSelectiveConsentAndServiceLinks(t *testing.T) {
	f := setup(t)
	f.doc.Revision++
	c := f.doc.Clients[0]
	c.ManagementURI = "https://blog.example/manage"
	c.SupportURI = "https://blog.example/contact"
	c.EventsURI = "https://private.example/events"
	f.handler = f.open()
	handle, cookie := f.consentPrompt(f.params("blog"))
	approve := func(claims any) *httptest.ResponseRecorder {
		return f.do("POST", "/api/consent", "first", map[string]any{"flow": handle, "allow": true, "claims": claims}, cookie)
	}
	for _, bad := range []any{nil, []string{"picture"}, []string{"email", "email"}} {
		data(t, approve(bad), 400)
	}
	callback, err := url.Parse(data(t, approve([]string{"nickname"}), 200)["redirect"].(string))
	must(t, err)
	raw := f.token("blog", callback.Query().Get("code"))
	if got := data(t, f.info(raw), 200); len(got) != 2 || got["nickname"] != "Test" {
		t.Fatal(got)
	}
	services := data(t, f.do("GET", "/api/consents", "first", nil), 200)["clients"].([]any)
	row := services[0].(map[string]any)
	if row["management_uri"] != c.ManagementURI || row["support_uri"] != c.SupportURI || row["events_uri"] != nil || len(row["claims"].([]any)) != 1 {
		t.Fatal(row)
	}
	if f.introspection("blog", raw)["recovery_locked"] != nil {
		t.Fatal("unapproved recovery disclosure")
	}
	handle, cookie = f.consentPrompt(f.params("blog"))
	callback, err = url.Parse(data(t, approve([]string{}), 200)["redirect"].(string))
	must(t, err)
	raw = f.token("blog", callback.Query().Get("code"))
	if len(data(t, f.info(raw), 200)) != 1 {
		t.Fatal("empty subset exposed personal claims")
	}
}

func TestLogoutShowsUnverifiedRequesterOrigin(t *testing.T) {
	f := setup(t)
	cmd := createOwned()
	cmd.Registration.ClientName = "<b>Reader</b>"
	cmd.Registration.RedirectURIs = []string{"https://app.example:9443/private/callback"}
	created := f.own(f.admin(), "a", cmd)
	for language, warning := range map[string]string{
		"en": "Unverified app", "ja": "未確認のアプリ", "fr": "Application non vérifiée", "es": "Aplicación no verificada",
	} {
		req := httptest.NewRequest("GET", "/end_session?client_id="+created.Client.ClientID, nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: "first"})
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req.WithContext(identity.WithLanguage(req.Context(), language)))
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, warning) || !strings.Contains(body, "https://app.example:9443") ||
			strings.Contains(body, "/private") || strings.Contains(body, created.ClientSecret) || !strings.Contains(body, "&lt;b&gt;Reader&lt;/b&gt;") {
			t.Fatalf("incorrect %s self-service confirmation", language)
		}
	}
	w := f.do("GET", "/end_session?client_id=blog", "first", nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Unverified app") {
		t.Fatal("operator client incorrectly labelled as unverified")
	}
}

func TestSessionLogoutIsBrowserBoundAndRegistered(t *testing.T) {
	f := enableRefresh(t)
	c := f.doc.Clients[0]
	c.PostLogoutRedirectURIs = []string{"https://group.example/done?lang=ja"}
	f.doc.Revision++
	f.handler = f.open()
	_, access, refresh := f.refreshPair()
	tokens := data(t, f.redeem("blog", f.code("blog", "openid"), verifier, ""), 200)
	q := url.Values{"client_id": {"blog"}, "id_token_hint": {tokens["id_token"].(string)}, "state": {"state+a &b"}}
	q.Set("post_logout_redirect_uri", "https://group.example/other")
	data(t, f.do("GET", "/end_session?"+q.Encode(), "first", nil), 400)
	q.Set("post_logout_redirect_uri", c.PostLogoutRedirectURIs[0])
	w := f.do("GET", "/end_session?"+q.Encode(), "first", nil)
	match := regexp.MustCompile(`name="confirm" value="([a-zA-Z0-9_-]{43})"`).FindStringSubmatch(w.Body.String())
	if w.Code != 200 || len(match) != 2 {
		t.Fatal("missing confirmation", w.Code)
	}
	data(t, f.info(access), 200)
	f.session("other")
	other := location(t, f.do("GET", "/authorize?"+url.Values{"client_id": {"blog"}, "response_type": {"code"}, "redirect_uri": {c.Redirects[0]}, "scope": {"openid"}, "code_challenge_method": {"S256"}, "code_challenge": {digest(verifier)}}.Encode(), "other", nil))
	otherToken := f.token("blog", other.Query().Get("code"))
	confirm := func(session, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/end_session", strings.NewReader(url.Values{"confirm": {match[1]}}.Encode()))
		req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: session})
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		return w
	}
	data(t, confirm("other", issuer), 400)
	data(t, confirm("first", "https://group.example"), 400)
	dest := location(t, confirm("first", issuer))
	if dest.Query().Get("state") != q.Get("state") || dest.Query().Get("lang") != "ja" {
		t.Fatal(dest)
	}
	data(t, f.info(access), 401)
	data(t, f.info(otherToken), 200)
	data(t, f.postForm("/token", "blog", renew(refresh)), 400)
	data(t, confirm("first", issuer), 400)
}

func TestSignedEventsAndClientOptions(t *testing.T) {
	f := setup(t)
	srv := f.admin()
	r := registration()
	create := ClientCommand{Action: "create", ClientID: "reader", Registration: r}
	r.ManagementURI = "javascript:void(0)"
	f.reject(srv, create, identity.ErrInvalid)
	r.ManagementURI = "https://group.example/manage"
	r.PostLogoutRedirectURIs = []string{"https://group.example/done?state=a"}
	f.reject(srv, create, identity.ErrInvalid)
	r.PostLogoutRedirectURIs = []string{"https://group.example/done"}
	r.ResourceClientID = "partner"
	f.reject(srv, create, identity.ErrInvalid)
	r.ResourceClientID = "blog"
	r.EventsURI = "https://group.example/events"
	r.BackchannelLogoutURI = "https://group.example/end"
	created := f.change(srv, create)
	if created.Client.ManagementURI != r.ManagementURI {
		t.Fatal("management URI not stored")
	}
	tx := f.s.Begin(t.Context())
	routes, err := srv.EventRoutes(tx)
	must(t, err)
	must(t, tx.Commit())
	if routes["reader"].EventsURI != r.EventsURI || routes["reader"].BackchannelLogoutURI != r.BackchannelLogoutURI {
		t.Fatal("wrong routes")
	}
	raw, err := srv.SignLogout("reader", "subject", "unique")
	must(t, err)
	a := parseAssertion(raw)
	if a == nil || jwtString(a.header["typ"]) != "logout+jwt" || jwtString(a.payload["sub"]) != "subject" ||
		jwtString(a.payload["aud"]) != "reader" || a.payload["nonce"] != nil {
		t.Fatal("unexpected logout JWT")
	}
	must(t, rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, a.hash[:], a.signature))
	var events map[string]any
	must(t, json.Unmarshal(a.payload["events"], &events))
	if events["http://schemas.openid.net/event/backchannel-logout"] == nil {
		t.Fatal("logout event missing")
	}
	signed, err := srv.SignEvent(map[string]any{"events": events})
	must(t, err)
	if jwtString(parseAssertion(signed).header["typ"]) != "secevent+jwt" {
		t.Fatal("wrong event type")
	}
}

func TestTermsRequiredAtAuthorizationExchangeAndRotation(t *testing.T) {
	f := enableRefresh(t)
	_, access, refresh := f.refreshPair()
	pending := f.code("blog", "openid")
	tx := f.s.Begin(t.Context())
	must(t, tx.Create("terms", map[string]any{"Revision": "publication", "default_language": "en", "texts": map[string]string{"en": "New terms"}}, time.Time{}))
	must(t, tx.Commit())
	q := f.params("blog")
	q.Set("scope", "openid")
	q.Set("prompt", "none")
	if got := location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error"); got != "consent_required" {
		t.Fatal("silent terms bypass")
	}
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	data(t, f.postForm("/token", "blog", renew(refresh)), 400)
	// The old token still has its original lifetime.
	data(t, f.info(access), 200)
	q.Del("prompt")
	handle, browser := f.consentPrompt(q)
	view := data(t, f.do("GET", "/api/consent?flow="+handle, "first", nil, browser), 200)
	ref := identity.AccountRef("a")
	if view["terms_required"] != true || view["terms_account"] != ref {
		t.Fatal("missing account-specific review")
	}
	answer := map[string]any{"flow": handle, "allow": true}
	data(t, f.do("POST", "/api/consent", "first", answer, browser), 400)
	tx = f.s.Begin(t.Context())
	terms, err := f.s.Terms(tx)
	must(t, err)
	must(t, tx.AcceptTerms("first", ref, terms.Version, "en"))
	must(t, tx.Commit())
	data(t, f.do("POST", "/api/consent", "first", answer, browser), 200)
	data(t, f.postForm("/token", "blog", renew(refresh)), 200)
}

func TestPrivateJWTIntrospectionAndRevocation(t *testing.T) {
	f := setup(t)
	ring := signingKeys{active: "client-key", private: f.clientKey}
	assertion := func(path string) string {
		token, err := ring.sign(map[string]any{"iss": "jwt", "sub": "jwt", "aud": issuer + path, "exp": f.now.Add(time.Minute).Unix(), "jti": identity.Random()})
		must(t, err)
		return token
	}
	code := f.code("jwt", "openid")
	access := data(t, f.redeem("jwt", code, verifier, assertion("/token")), 200)["access_token"].(string)
	params := url.Values{"token": {access}, "client_assertion_type": {assertionType}, "client_assertion": {assertion("/token")}}
	data(t, f.postForm("/introspect", "", params), 401)
	params.Set("client_assertion", assertion("/introspect"))
	if !data(t, f.postForm("/introspect", "", params), 200)["active"].(bool) {
		t.Fatal("token rejected")
	}
	data(t, f.postForm("/introspect", "", params), 401)
	params.Set("client_assertion", assertion("/revoke"))
	if f.postForm("/revoke", "", params).Code != 200 {
		t.Fatal("JWT revocation")
	}
	data(t, f.info(access), 401)
}

func TestAPIRequiresTwoOperatorRegistrations(t *testing.T) {
	f := setup(t)
	c, target := f.doc.Clients[0], f.doc.Clients[1]
	c.ResourceClientID = target.ID
	if !c.canTarget(target) {
		t.Fatal("same-owner API target rejected")
	}
	c.selfOwner = "account"
	if c.canTarget(target) {
		t.Fatal("self-service client obtained API access")
	}
	c.selfOwner, target.selfOwner = "", "account"
	if c.canTarget(target) {
		t.Fatal("self-service client accepted as API target")
	}
	c.Owner, target.Owner, target.selfOwner = "", "", ""
	if c.canTarget(target) {
		t.Fatal("two missing owners matched")
	}
}
