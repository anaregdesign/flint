package httpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestAccountCenterHTTP(t *testing.T) {
	s := service(t)
	s.SupportURL = "https://help.example/contact"
	app := adminApp(t, s)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := s.Now().UTC()
	seed := s.Begin(t.Context())
	seedUser := func(admin bool) (string, string, string) {
		id, raw, proof := identity.Random(), identity.Random(), identity.Random()
		a := identity.Account{ID: id, Email: fmt.Sprintf("user%t@example.org", admin), Revision: identity.Random(), Status: "active", Admin: admin,
			Keys: []identity.Credential{{ID: "never-export", Data: json.RawMessage(`{}`)}}}
		sess := identity.Session{ID: identity.Key("session", raw), AccountID: id, History: s.History, AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
		check(seed.Create(identity.AccountRef(id), a, time.Time{}))
		check(seed.Create(sess.ID, sess, now.Add(s.Idle)))
		expiry := now.Add(s.ProofTTL)
		check(seed.Create(identity.Key("proof", proof), map[string]any{
			"Account": id, "Revision": a.Revision, "Session": sess.ID, "Purpose": "reauth", "History": s.History, "Expires": expiry,
		}, expiry))
		return id, raw, proof
	}
	uid, user, userProof := seedUser(false)
	aid, admin, adminProof := seedUser(true)
	check(seed.Create("terms", map[string]any{"Revision": "x", "default_language": "en", "texts": map[string]string{"en": "Terms"}}, time.Time{}))
	check(seed.Commit())
	do := func(path, cookie, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		method := http.MethodPost
		if body == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, s.Issuer+"/api/"+path, strings.NewReader(body))
		req.Header.Set("Origin", s.Issuer)
		req.Header.Set("Content-Type", "application/json")
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: cookie})
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s status %d, want %d", path, w.Code, status)
		}
		for _, private := range []string{uid, aid, admin, user, userProof, adminProof, "never-export"} {
			if strings.Contains(w.Body.String(), private) {
				t.Fatalf("%s exposes private value", path)
			}
		}
		return w
	}
	if !strings.Contains(do("support", "", "", 200).Body.String(), s.SupportURL) {
		t.Fatal("missing public support channel")
	}
	do("center", "", "", 401)
	do("admin/announcement", user, "", 403)
	do("admin/deletions/read", user, "{}", 403)
	do("withdraw-claims", user, `{"client_id":"app","claims":[]}`, 400)
	var notice identity.TermsView
	check(json.Unmarshal(do("admin/announcement", admin, "", 200).Body.Bytes(), &notice))
	save := fmt.Sprintf(`{"default_language":"en","texts":{"en":"A notice"},"version":%q,"proof":%q}`, notice.Version, adminProof)
	do("admin/announcement", admin, save, 200)
	do("admin/announcement", admin, save, 401)
	var center identity.AccountCenter
	check(json.Unmarshal(do("center", user, "", 200).Body.Bytes(), &center))
	if center.Notice.Texts["en"] != "A notice" || !center.Required {
		t.Fatal("missing terms or announcement")
	}
	accept := fmt.Sprintf(`{"version":%q,"account":%q,"language":"en"}`, center.Terms.Version, center.Account)
	do("accept-terms", admin, accept, 401)
	do("accept-terms", user, accept, 200)
	do("accept-terms", user, accept, 409)
	export := fmt.Sprintf(`{"account":%q,"proof":%q}`, center.Account, userProof)
	do("export", admin, export, 401)
	if h := do("export", user, export, 200).Header().Get("Content-Disposition"); !strings.Contains(h, "attachment") {
		t.Fatal("unexpected download disposition")
	}
	do("request-deletion", user, export, 401)
}
