package oidc

import (
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func (f *fixture) consentPrompt(q url.Values) (string, *http.Cookie) {
	f.t.Helper()
	w := f.do("GET", "/authorize?"+q.Encode(), "first", nil)
	u := location(f.t, w)
	if u.Path != "/consent" || u.Query().Get("flow") == "" {
		f.t.Fatalf("expected consent prompt, got %s", u)
	}
	return u.Query().Get("flow"), w.Result().Cookies()[0]
}

func (f *fixture) acceptConsent(w *httptest.ResponseRecorder, session string) *url.URL {
	f.t.Helper()
	prompt := location(f.t, w)
	if prompt.Path != "/consent" || prompt.Query().Get("flow") == "" {
		f.t.Fatalf("expected consent prompt, got %s", prompt)
	}
	answer := f.do("POST", "/api/consent", session, map[string]any{
		"flow": prompt.Query().Get("flow"), "allow": true,
	}, w.Result().Cookies()[0])
	u, err := url.Parse(data(f.t, answer, 200)["redirect"].(string))
	must(f.t, err)
	return u
}

func (f *fixture) approveCode(q url.Values) string {
	f.t.Helper()
	u := f.acceptConsent(f.do("GET", "/authorize?"+q.Encode(), "first", nil), "first")
	if u.Query().Get("code") == "" || u.Query().Get("state") != q.Get("state") {
		f.t.Fatalf("unexpected approval redirect %s", u)
	}
	return u.Query().Get("code")
}

func (f *fixture) token(id, code string) string {
	f.t.Helper()
	return data(f.t, f.redeem(id, code, verifier, ""), 200)["access_token"].(string)
}

func (f *fixture) connections(session string) map[string][]any {
	f.t.Helper()
	items := data(f.t, f.do("GET", "/api/consents", session, nil), 200)["clients"].([]any)
	out := map[string][]any{}
	for _, item := range items {
		row := item.(map[string]any)
		out[row["client_id"].(string)] = row["claims"].([]any)
	}
	return out
}

func (f *fixture) proof(session string) string {
	f.t.Helper()
	raw := identity.Random()
	tx := f.s.Begin(f.t.Context())
	s, a, err := f.s.Session(tx, session)
	must(f.t, err)
	expiry := f.now.Add(time.Minute)
	must(f.t, tx.Create(identity.Key("proof", raw), map[string]any{
		"Purpose": "reauth", "Session": s.ID, "Account": a.ID, "History": f.s.History,
		"Revision": a.Revision, "Expires": expiry,
	}, expiry))
	must(f.t, tx.Commit())
	return raw
}

func TestRequesterBoundToBrowserAndClient(t *testing.T) {
	f := setup(t)
	q := f.params("blog")
	w := f.do("GET", "/authorize?"+q.Encode(), "", nil)
	handle := location(t, w).Query().Get("flow")
	cookie := w.Result().Cookies()[0]
	path := "/api/flow?flow=" + handle
	data(t, f.do("GET", path, "", nil), 400)
	data(t, f.do("GET", path+"&flow="+handle, "", nil, cookie), 400)
	data(t, f.do("GET", path+"&client_id=other", "", nil, cookie), 400)
	for range 2 {
		view := data(t, f.do("GET", path, "", nil, cookie), 200)
		if len(view) != 4 || view["redirect_origin"] != "https://group.example" || view["self_service"] != false ||
			view["client_id"] != "blog" || view["client_name"] != "app-blog" {
			t.Fatal("unexpected requester view", view)
		}
	}
	f.now = f.now.Add(f.s.FlowTTL)
	data(t, f.do("GET", path, "", nil, cookie), 400)
	handle, cookie = f.consentPrompt(q)
	path = "/api/flow?flow=" + handle
	data(t, f.do("GET", path, "", nil, cookie), 200)
	f.change(f.admin(), ClientCommand{Action: "disable", ClientID: "blog", Version: "1"})
	data(t, f.do("GET", path, "", nil, cookie), 400)
}

func TestSelfServiceRequesterAndConsent(t *testing.T) {
	f := setup(t)
	const redirect = "https://reader.example:9443/private/callback"
	cmd := createOwned()
	cmd.Registration.RedirectURIs = []string{redirect}
	created := f.own(f.admin(), "a", cmd)
	app := created.Client
	q := f.params("blog")
	q.Set("client_id", app.ClientID)
	q.Set("redirect_uri", redirect)
	q.Set("scope", "openid")
	w := f.do("GET", "/authorize?"+q.Encode(), "", nil)
	path := "/api/flow?flow=" + location(t, w).Query().Get("flow")
	view := data(t, f.do("GET", path, "", nil, w.Result().Cookies()[0]), 200)
	if len(view) != 4 || view["self_service"] != true || view["redirect_origin"] != "https://reader.example:9443" ||
		view["client_name"] != app.ClientName || view["client_id"] != app.ClientID {
		t.Fatal("incorrect public requester metadata")
	}
	handle, cookie := f.consentPrompt(q)
	view = data(t, f.do("GET", "/api/consent?flow="+handle, "first", nil, cookie), 200)
	if len(view) != 7 || view["self_service"] != true || view["redirect_uri"] != redirect ||
		view["client_name"] != app.ClientName || view["client_id"] != app.ClientID ||
		view["email"] != "test@example.org" || len(view["claims"].([]any)) != 0 || len(view["scopes"].([]any)) != 1 {
		t.Fatal("incorrect authenticated consent metadata")
	}
	data(t, f.exchangeBasic(app, created.ClientSecret, f.approveCode(q)), 200)
	list := data(t, f.do("GET", "/api/consents", "first", nil), 200)["clients"].([]any)
	if len(list) != 1 {
		t.Fatal("connection missing")
	}
	item := list[0].(map[string]any)
	if len(item) != 5 || item["self_service"] != true || item["redirect_origin"] != "https://reader.example:9443" ||
		item["client_name"] != app.ClientName || item["client_id"] != app.ClientID || len(item["claims"].([]any)) != 0 {
		t.Fatal("incorrect connected application metadata")
	}
}

func TestPublicSubjectRequiresPerClientConsent(t *testing.T) {
	f := setup(t)
	var subject string
	for _, client := range []string{"blog", "social", "partner"} {
		q := f.params(client)
		q.Set("scope", "openid")
		q.Set("prompt", "none")
		silent := func() url.Values {
			return location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query()
		}
		if reply := silent(); reply.Get("error") != "consent_required" || reply.Has("code") {
			t.Fatal("unconnected application obtained silent access", client)
		}
		q.Del("prompt")
		code := f.approveCode(q)
		q.Set("prompt", "none")
		if reply := silent(); reply.Get("error") != "consent_required" || reply.Has("code") {
			t.Fatal("approval without exchange granted silent access", client)
		}
		token := f.token(client, code)
		info := data(t, f.info(token), 200)
		sub, _ := info["sub"].(string)
		if len(info) != 1 || sub == "" || subject != "" && subject != sub {
			t.Fatal("incorrect common subject", client, info)
		}
		subject = sub
		if reply := silent(); reply.Get("code") == "" || reply.Has("error") {
			t.Fatal("approved application could not reuse session", client)
		}
	}
}

func TestFirstPartyWithdrawalStopsStaleConsentCodeAndToken(t *testing.T) {
	f := setup(t)
	q := f.params("blog")
	q.Set("prompt", "none")
	if location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error") != "consent_required" {
		t.Fatal("first-party claim reuse bypassed consent")
	}
	q.Set("prompt", "consent")
	code := f.approveCode(q)
	data(t, f.redeem("blog", code, "z"+verifier, ""), 400)
	if len(f.connections("first")) != 0 {
		t.Fatal("approval or failed exchange established a connection")
	}
	token := f.token("blog", code)
	if len(f.connections("first")["blog"]) != 3 || len(data(t, f.info(token), 200)) != 4 {
		t.Fatal("missing first-party consent")
	}
	flow, cookie := f.consentPrompt(q)
	pending := f.approveCode(q)
	must(t, f.s.Withdraw(t.Context(), "first", "blog"))
	data(t, f.do("GET", "/api/consent?flow="+flow, "first", nil, cookie), 400)
	data(t, f.do("POST", "/api/consent", "first", map[string]any{"flow": flow, "allow": true}, cookie), 400)
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	if connections := f.connections("first"); len(connections) != 1 || len(connections["blog"]) != 0 {
		t.Fatal("withdrawal changed the connection", connections)
	}
	fresh := f.token("blog", f.approveCode(q))
	if len(data(t, f.info(token), 200)) != 1 || len(data(t, f.info(fresh), 200)) != 4 {
		t.Fatal("new consent revived an earlier grant or failed to allow new grant")
	}
}

func TestDisconnectWithProofAndExplicitReconnect(t *testing.T) {
	f := setup(t)
	blog := f.token("blog", f.code("blog", "openid"))
	social := f.token("social", f.code("social", "openid"))
	sub := data(t, f.info(blog), 200)["sub"]
	if connections := f.connections("first"); len(connections) != 2 || len(connections["blog"]) != 0 {
		t.Fatal("identifier-only exchange missing", connections)
	}
	q := f.params("blog")
	q.Set("scope", "openid")
	q.Set("prompt", "consent")
	flow, cookie := f.consentPrompt(q)
	pending := f.code("blog", "openid")
	proof := f.proof("first")
	f.session("another")
	body := map[string]string{"client_id": "blog", "proof": proof}
	data(t, f.do("POST", "/api/disconnect", "another", body), 401)
	data(t, f.do("POST", "/api/disconnect", "first", body), 200)
	body["client_id"] = "social"
	data(t, f.do("POST", "/api/disconnect", "first", body), 401)
	if connections := f.connections("first"); len(connections) != 1 || connections["social"] == nil {
		t.Fatal("disconnect was not isolated", connections)
	}
	tx := f.s.Begin(t.Context())
	ended, err := tx.Connection("a", "blog")
	must(t, err)
	must(t, tx.Commit())
	if ended.Connected || ended.GrantGeneration != 2 || ended.ConsentGeneration != 2 || len(ended.Claims) != 0 {
		t.Fatal("disconnect must advance both generations once and clear permissions", ended)
	}
	data(t, f.info(blog), 401)
	data(t, f.info(social), 200)
	data(t, f.redeem("blog", pending, verifier, ""), 400)
	data(t, f.do("POST", "/api/consent", "first", map[string]any{"flow": flow, "allow": true}, cookie), 400)
	q.Set("prompt", "none")
	if location(t, f.do("GET", "/authorize?"+q.Encode(), "first", nil)).Query().Get("error") != "consent_required" {
		t.Fatal("silent reconnection")
	}
	q.Del("prompt")
	code := f.approveCode(q)
	if len(f.connections("first")) != 1 {
		t.Fatal("mere approval reconnected app")
	}
	newToken := f.token("blog", code)
	if got := data(t, f.info(newToken), 200); got["sub"] != sub || len(got) != 1 {
		t.Fatal("reconnection changed subject or permissions", got)
	}
	data(t, f.info(blog), 401)
}

func TestGenerationOverflow(t *testing.T) {
	f := setup(t)
	connection := identity.Connection{Connected: true, GrantGeneration: 1, ConsentGeneration: math.MaxUint64, Claims: []string{"email"}}
	tx := f.s.Begin(t.Context())
	must(t, tx.Create(identity.Key("consent", "a", "blog"), connection, time.Time{}))
	connection.GrantGeneration, connection.ConsentGeneration = math.MaxUint64, 1
	must(t, tx.Create(identity.Key("consent", "a", "social"), connection, time.Time{}))
	must(t, tx.Commit())
	if err := f.s.Withdraw(t.Context(), "first", "blog"); err != identity.ErrInvalid {
		t.Fatal("withdrawal wrapped a counter", err)
	}
	for _, client := range []string{"blog", "social"} {
		data(t, f.do("POST", "/api/disconnect", "first", map[string]string{"client_id": client, "proof": f.proof("first")}), 400)
		if len(f.connections("first")[client]) != 1 {
			t.Fatal("failed counter increment altered consent", client)
		}
	}
}

func TestIndependentApprovalsAndAccountIsolation(t *testing.T) {
	f := setup(t)
	replica := *f
	replica.handler = replica.open()
	q := f.params("blog")
	q.Set("scope", "openid profile")
	profile := f.approveCode(q)
	q.Set("scope", "openid email")
	email := replica.approveCode(q)

	// Both codes precede either exchange. A retry after a guarded
	// conflict must retain the winner's permission.
	type result struct {
		code  string
		reply *httptest.ResponseRecorder
	}
	results := make(chan result, 2)
	for target, code := range map[*fixture]string{f: profile, &replica: email} {
		go func() { results <- result{code, target.redeem("blog", code, verifier, "")} }()
	}
	for range 2 {
		r := <-results
		token := data(t, r.reply, 200)["access_token"].(string)
		info := data(t, f.info(token), 200)
		if (info["email"] != nil) != (r.code == email) || (info["nickname"] != nil) != (r.code == profile) {
			t.Fatal("exchange expanded a frozen grant", info)
		}
	}
	if len(f.connections("first")["blog"]) != 3 {
		t.Fatal("lost a concurrent approval")
	}

	tx := f.s.Begin(t.Context())
	must(t, tx.Create(identity.Key("account", "b"), identity.Account{ID: "b", Status: "active", Email: "other@example.org"}, time.Time{}))
	key := identity.Key("session", "other")
	must(t, tx.Create(key, identity.Session{ID: key, AccountID: "b", History: f.s.History, AuthTime: f.now, LastActivity: f.now,
		Idle: time.Hour, Lifetime: 4 * time.Hour}, f.now.Add(time.Hour)))
	must(t, tx.Commit())
	q.Set("prompt", "none")
	u := location(t, replica.do("GET", "/authorize?"+q.Encode(), "other", nil))
	if u.Query().Get("error") != "consent_required" || len(replica.connections("other")) != 0 {
		t.Fatal("second account inherited another user's approval")
	}
	q.Set("scope", "openid")
	q.Del("prompt")
	u = replica.acceptConsent(replica.do("GET", "/authorize?"+q.Encode(), "other", nil), "other")
	token := replica.token("blog", u.Query().Get("code"))
	data(t, f.do("POST", "/api/disconnect", "first", map[string]string{"client_id": "blog", "proof": f.proof("first")}), 200)
	data(t, f.info(token), 200)
	if len(replica.connections("other")) != 1 {
		t.Fatal("disconnect affected another account")
	}
}

func TestMissingGrantAuthorityRejected(t *testing.T) {
	for name, damage := range map[string]func(*grant){
		"generation": func(g *grant) { g.Generation = identity.ConnectionGeneration{} },
		"session":    func(g *grant) { g.Session = "" },
		"subject":    func(g *grant) { g.Subject = identity.Random() },
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			token := f.token("blog", f.approveCode(f.params("blog")))
			code := f.code("blog", "openid")
			tx := f.s.Begin(t.Context())
			var pending codeRecord
			var issued tokenRecord
			codeKey, tokenKey := identity.Key("code", code), identity.Key("token", token)
			_, err := tx.Get(codeKey, &pending)
			must(t, err)
			_, err = tx.Get(tokenKey, &issued)
			must(t, err)
			damage(&pending.Grant)
			damage(&issued.Grant)
			must(t, tx.Put(codeKey, pending, pending.Expires))
			must(t, tx.Put(tokenKey, issued, issued.Expires))
			must(t, tx.Commit())
			data(t, f.info(token), 401)
			data(t, f.redeem("blog", code, verifier, ""), 400)
		})
	}
}
