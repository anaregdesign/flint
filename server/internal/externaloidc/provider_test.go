package externaloidc

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	jose "github.com/go-jose/go-jose/v4"
)

func TestConfiguration(t *testing.T) {
	for _, bad := range []string{
		`{"issuer":"http://example.org","client_id":"client","client_secret":"x"}`,
		`{"issuer":"https://issuer.example","client_id":"client","client_secret":"x"}`,
		`{"issuer":"https://op.example","client_id":"client","client_secret":"x","client_id":"other"}`,
		`{"issuer":"https://op.example","client_id":"client","client_secret":"x","token_endpoint_auth_method":"none"}`,
		`{"issuer":"https://op.example","client_id":"client"}`,
	} {
		if _, err := New([]byte(bad), "https://issuer.example"); err == nil {
			t.Fatal("invalid provider accepted")
		}
	}
}

// Local HTTPS endpoints exercise discovery, PKCE, client auth, JWKS and
// ID-token verification without a live provider account or external calls.
func TestProviderCodeFlow(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	verifier := identity.Random()
	op := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := "https://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fmt.Fprintf(w, `{"issuer":"%[1]s","authorization_endpoint":"%[1]s/auth","token_endpoint":"%[1]s/token","jwks_uri":"%[1]s/keys"}`, origin)
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test", Algorithm: "RS256", Use: "sig"}}})
		case "/token":
			client, secret, ok := r.BasicAuth()
			if !ok || client != "flint" || secret != "secret" || r.PostFormValue("code_verifier") != verifier || r.PostFormValue("redirect_uri") != "https://id.example/external/callback" {
				w.WriteHeader(401)
				return
			}
			claims := map[string]any{"iss": origin, "aud": "flint", "iat": now.Unix(), "auth_time": now.Unix(), "exp": now.Add(time.Minute).Unix(), "sub": "subject", "nonce": "nonce"}
			switch r.PostFormValue("code") {
			case "other":
				claims["aud"] = "unknown"
			case "stale":
				claims["auth_time"] = now.Add(-time.Minute).Unix()
			case "wrong-party":
				claims["azp"] = "other"
			}
			raw, _ := json.Marshal(claims)
			signed, err := signer.Sign(raw)
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			token, err := signed.CompactSerialize()
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": "token", "token_type": "Bearer", "id_token": token})
		default:
			w.WriteHeader(404)
		}
	}))
	defer op.Close()
	external, err := New([]byte(fmt.Sprintf(`{"issuer":%q,"client_id":"flint","client_secret":"secret"}`, op.URL)), "https://id.example")
	if err != nil {
		t.Fatal(err)
	}
	external.(*provider).client.Transport = boundedHTTP{op.Client().Transport}
	redirect, err := external.Start(t.Context(), "state", "nonce", verifier)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("state") != "state" || q.Get("nonce") != "nonce" || q.Get("scope") != "openid" || q.Get("code_challenge") != identity.Digest([]byte(verifier)) || q.Get("code_challenge_method") != "S256" ||
		q.Get("prompt") != "login" || q.Get("max_age") != "0" || strings.Contains(redirect, "secret") {
		t.Fatal("unexpected authentication request")
	}
	sub, err := external.Exchange(t.Context(), "ok", "nonce", verifier, now)
	if err != nil || sub != "subject" {
		t.Fatalf("subject = %q err = %v", sub, err)
	}
	for _, bad := range []struct{ code, nonce string }{{"ok", "wrong"}, {"other", "nonce"}, {"stale", "nonce"}, {"wrong-party", "nonce"}} {
		if sub, err := external.Exchange(t.Context(), bad.code, bad.nonce, verifier, now); err == nil || sub != "" {
			t.Fatal("invalid assertion accepted")
		}
	}
}
