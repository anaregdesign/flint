package httpserver_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/core/webauthn"
	"github.com/anaregdesign/flint/server/internal/httpserver"
)

type mailbox struct{ messages sync.Map }

func (m *mailbox) Send(_ context.Context, msg identity.Message) error {
	m.messages.Store(msg.Purpose, msg.Token)
	return nil
}
func service(t *testing.T) *identity.Service {
	t.Helper()
	const origin = "https://localhost:48572"
	const displayName = "Anareg ID"
	auth, err := webauthn.New(origin, displayName, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	db, err := identity.SealStore(teststore.New(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &identity.Service{DefaultSMTP: identity.SMTPTransport{SMTPFields: identity.SMTPFields{Host: "relay.example.org", Port: 587, MinimumTLS: "1.2", From: "noreply@example.org"}}, Store: db, PrivacyKey: []byte(identity.Random()), Auth: auth, Issuer: origin, DefaultDisplayName: displayName, History: "test", Now: time.Now, Idle: time.Minute * 15, Lifetime: time.Hour * 8,
		FlowTTL: 10 * time.Minute, CodeTTL: time.Minute, IDTokenTTL: 5 * time.Minute, AccessTokenTTL: 5 * time.Minute,
		LinkTTL: time.Minute * 10, GrantTTL: time.Minute * 5, ChallengeTTL: time.Minute, ProofTTL: time.Minute, AuditTTL: time.Hour, ReceiptTTL: time.Hour,
		NotificationTTL: time.Hour, RetryInterval: time.Minute, RateWindow: time.Minute, RateLimit: 100, MaxKeys: 8, SendLimit: 200, RecoveryReserve: 100, SendCooldown: time.Millisecond}
	if err = s.BeginBootstrap(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if err = s.InitAdminCount(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// Use one third-party client. Its callback runs on a separate loopback origin.
// The Playwright test process acts as the confidential client.
func browserProvider(t *testing.T, s *identity.Service) *oidc.Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, value any) string {
		path := filepath.Join(dir, name)
		b, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	keys := write("signing.json", map[string]any{
		"revision": 1, "active_kid": "browser", "keys": []map[string]string{{
			"kid": "browser", "pem": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		}},
	})
	defer os.Remove(keys)
	clients := write("clients.json", map[string]any{
		"revision": 1, "clients": []map[string]any{{
			"client_id": "journal", "client_name": "Field notes", "enabled": true,
			"redirect_uris": []string{"https://journal.localhost:48572/callback"}, "owner": "journal",
			"scope": "openid email profile", "claims": []string{"email", "nickname"},
			"token_endpoint_auth_method": "client_secret_basic",
			"client_secret_sha256":       identity.Digest([]byte("browser-fixture")),
		}},
	})
	defer os.Remove(clients)
	provider, err := oidc.New(s, clients, keys)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishBootstrap(t.Context()); err != nil {
		t.Fatal(err)
	}
	return provider
}

// Only exists in a test binary. The browser exercises the production SPA,
// handlers and WebAuthn verification against an isolated loopback issuer.
func TestBrowserServer(t *testing.T) {
	if os.Getenv("FLINT_BROWSER_TEST") != "1" {
		t.Skip("only started by the integrated Playwright suite")
	}
	s := service(t)
	provider := browserProvider(t, s)
	app, err := httpserver.New(s, provider, "../../../web/build/client", "", "")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	box := &mailbox{}
	// Test-only trusted provisioning. Never mounted in the server command.
	mux.HandleFunc("GET /__setup", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "localhost:48572" {
			http.NotFound(w, r)
			return
		}
		const email = "operator@example.test"
		result, e := s.Operator(r.Context(), identity.OperatorRequest{Action: "bootstrap", Email: email})
		if e != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"grant": result.Grant, "email": email})
	})
	for _, host := range []string{"journal.localhost", "reports.localhost"} {
		mux.HandleFunc("GET "+host+"/callback", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
		})
	}
	mux.HandleFunc("GET /__mail/{purpose}", func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "localhost:48572" {
			http.NotFound(w, r)
			return
		}
		if err := teststore.Sweep(r.Context(), s, box); err != nil {
			t.Error(err)
		}
		token, ok := box.messages.LoadAndDelete(r.PathValue("purpose"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"token":"` + token.(string) + `"}`))
	})
	mux.Handle("/", app)
	l, err := net.Listen("tcp4", "127.0.0.1:48572")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(mux)
	ts.Listener.Close()
	ts.Listener = l
	ts.StartTLS()
	defer ts.Close()
	<-t.Context().Done()
}
