package httpserver_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anaregdesign/flint/server/internal/identity"
)

type registrationAssertion struct{ identity.Authenticator }

func (registrationAssertion) Finish(_ string, _ *identity.Account, _, _ json.RawMessage) (identity.Credential, error) {
	return identity.Credential{ID: "first", Data: json.RawMessage("{}")}, nil
}

func TestSignupProfileHTTP(t *testing.T) {
	s := service(t)
	s.Auth = registrationAssertion{s.Auth}
	app := adminApp(t, s)
	setup, err := s.Operator(t.Context(), identity.OperatorRequest{Action: "bootstrap", Email: "admin@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	begin, err := s.BeginPasskey(t.Context(), "signup", "", setup.Grant, "")
	if err != nil {
		t.Fatal(err)
	}
	post := func(profile string, status int) {
		t.Helper()
		body := fmt.Sprintf(`{"challenge":%q,"credential":{},"initial_profile":%s}`, begin.Challenge, profile)
		r := httptest.NewRequest("POST", s.Issuer+"/api/passkeys/finish", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", s.Issuer)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Set-Cookie") != "" {
			t.Fatalf("unexpected registration result %d", w.Code)
		}
	}
	post(`{"nickname":"forbidden"}`, 400)
	post(`{"picture":"https://example.org/pic"}`, 400)
	post(`{"locale":"en","Locale":"fr"}`, 400)
	post(`{"locale":false,"zoneinfo":"Asia/Tokyo"}`, 200)
	var profile map[string]string
	found, err := s.Begin(t.Context()).Get(identity.Key("profile", setup.ID), &profile)
	if err != nil || !found || len(profile) != 1 || profile["zoneinfo"] != "Asia/Tokyo" {
		t.Fatalf("invalid language must not override a valid time zone: %v %v", profile, err)
	}
}
