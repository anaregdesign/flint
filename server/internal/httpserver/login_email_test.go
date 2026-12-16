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

// Keep the real WebAuthn options. Substitute only the verified assertion.
type loginAssertion struct {
	identity.Authenticator
	id string
}

func (a loginAssertion) UserHandle(json.RawMessage) (string, error) {
	return a.id, nil
}

func (a loginAssertion) Finish(_ string, account *identity.Account, _, response json.RawMessage) (identity.Credential, error) {
	if string(response) != `{"valid":true}` {
		return identity.Credential{}, identity.ErrUnauthorized
	}
	return account.Keys[0], nil
}

func TestOptionalLoginEmailHTTP(t *testing.T) {
	s := service(t)
	const address = "User@example.org"
	id := identity.Random()
	s.Auth = loginAssertion{s.Auth, id}
	app := adminApp(t, s)
	seed := s.Begin(t.Context())
	account := identity.Account{ID: id, Revision: identity.Random(), Email: address, Status: "active",
		Keys: []identity.Credential{{ID: "AQID", Data: json.RawMessage(`{"id":"AQID"}`)}}}
	if err := seed.Create(identity.Key("account", id), account, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := seed.Commit(); err != nil {
		t.Fatal(err)
	}

	var sid string
	post := func(path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", s.Issuer+"/api/passkeys/"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", s.Issuer)
		if sid != "" {
			r.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
		}
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected %s response, status %d", path, w.Code)
		}
		if path == "begin" || status != 200 {
			if strings.Contains(w.Body.String(), "@") || strings.Contains(w.Body.String(), id) || w.Header().Get("Set-Cookie") != "" {
				t.Fatal("disclosed account or session before login")
			}
		}
		return w
	}
	for _, bad := range []string{
		`{"mode":"login","email":"not-an-address"}`,
		`{"mode":"login","email":null}`,
		`{"mode":"login","email":"User@example.org","Email":""}`,
		`{"mode":"reauth","email":"User@example.org"}`,
		`{"mode":"signup","email":"User@example.org"}`,
	} {
		post("begin", bad, 400)
	}
	post("finish", `{"email":"User@example.org"}`, 400)
	begin := func(body string) string {
		t.Helper()
		w := post("begin", body, 200)
		var options identity.Options
		if err := json.Unmarshal(w.Body.Bytes(), &options); err != nil || options.Challenge == "" {
			t.Fatal("missing challenge")
		}
		if strings.Contains(body, `"login"`) && strings.Contains(string(options.PublicKey), "allowCredentials") {
			t.Fatal("address restricted the discoverable assertion")
		}
		return fmt.Sprintf(`{"challenge":%q,"credential":{"valid":true}}`, options.Challenge)
	}
	for _, body := range []string{`{"mode":"login"}`, `{"mode":"login","email":""}`, `{"mode":"login","email":"User@EXAMPLE.ORG"}`} {
		request := begin(body)
		w := post("finish", request, 200)
		response := w.Result()
		cookies := response.Cookies()
		response.Body.Close()
		if strings.TrimSpace(w.Body.String()) != `{"email":"User@example.org"}` || len(cookies) != 1 || cookies[0].Name != identity.SessionCookie || !cookies[0].Secure || !cookies[0].HttpOnly {
			t.Fatal("unexpected login projection or session cookie")
		}
		sid = cookies[0].Value
		post("finish", request, 401)
	}
	mismatch := post("finish", begin(`{"mode":"login","email":"other@example.org"}`), 401)
	invalid := post("finish", strings.Replace(begin(`{"mode":"login","email":"User@example.org"}`), `"valid":true`, `"valid":false`, 1), 401)
	if mismatch.Body.String() != invalid.Body.String() {
		t.Fatal("distinguishable login rejection")
	}
	proof := post("finish", begin(`{"mode":"reauth"}`), 200)
	var fields map[string]string
	if json.Unmarshal(proof.Body.Bytes(), &fields) != nil || len(fields) != 1 || fields["proof"] == "" || proof.Header().Get("Set-Cookie") != "" {
		t.Fatal("reauthentication lost the previous session or disclosed the wrong fields")
	}
}
