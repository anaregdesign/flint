package config

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	shared "github.com/anaregdesign/flint/core/config"
)

type settings map[string]string

func (s settings) lookup(k string) (string, bool) { v, ok := s[k]; return v, ok }

func write(t *testing.T, path string, body []byte) string {
	t.Helper()
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixture(t *testing.T, ingress bool) settings {
	t.Helper()
	dir := t.TempDir()
	s := settings{
		"FLINT_LISTEN":                 "127.0.0.1:8080",
		"FLINT_WHISTLE_URL":            "http://[::1]:8443",
		"FLINT_WHISTLE_CREDENTIAL_DIR": dir,
	}
	if ingress {
		s["FLINT_PUSH_AUTH"] = "ingress"
		s["FLINT_LISTEN"] = ":8080"
	}
	for _, name := range []string{"mail.auth", "mail.notification", "events", "purge", "reconcile"} {
		for _, suffix := range []string{".publish", ".push"} {
			if ingress && suffix == ".push" {
				continue
			}
			write(t, filepath.Join(dir, name+suffix), []byte(strings.Repeat(name+suffix, 4)+"\n"))
		}
	}
	return s
}

func TestWorkerAuth(t *testing.T) {
	base := shared.Runtime{History: "example"}
	for _, ingress := range []bool{false, true} {
		s := fixture(t, ingress)
		c, err := load(base, s.lookup)
		if err != nil || c.Whistle.TrustedIngress != ingress || c.TLS != nil || c.Base.History != base.History || len(c.Whistle.Routes) != 5 {
			t.Fatalf("loopback/ingress %v: %v", ingress, err)
		}
		for name, cred := range c.Whistle.Routes {
			if cred.Publish != strings.Repeat(name+".publish", 4) || (cred.Push == "") != ingress {
				t.Fatalf("invalid credential mapping for %s", name)
			}
		}
	}
}

func TestHTTPS(t *testing.T) {
	s := fixture(t, false)
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	pair := server.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(pair.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s["FLINT_LISTEN"] = ":8443"
	s["FLINT_TLS_CERT_FILE"] = write(t, filepath.Join(dir, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}))
	s["FLINT_TLS_KEY_FILE"] = write(t, filepath.Join(dir, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	s["FLINT_WHISTLE_URL"] = "https://whistle:8443"
	s["FLINT_WHISTLE_CA_FILE"] = s["FLINT_TLS_CERT_FILE"]
	c, err := load(shared.Runtime{}, s.lookup)
	if err != nil || c.TLS == nil || c.TLS.MinVersion < tls.VersionTLS12 || c.Whistle.Roots == nil || c.Whistle.TrustedIngress {
		t.Fatalf("HTTPS settings %v", err)
	}
	delete(s, "FLINT_TLS_KEY_FILE")
	if _, err := load(shared.Runtime{}, s.lookup); err == nil {
		t.Error("missing TLS key")
	}
}

func TestRejectTransportSettings(t *testing.T) {
	for key, values := range map[string][]string{
		"LISTEN":                 {"", ":8080", "0.0.0.0:8080", "localhost:8080", "127.0.0.1:0", "127.0.0.1:65536"},
		"PUSH_AUTH":              {"", "google", "none", "Ingress"},
		"WHISTLE_URL":            {"", "http://localhost", "http://public.example", "https://user@whistle", "https://whistle/path", "https://whistle?", "https://whistle#", "https://whistle:", "https://whistle:0", "https://whistle:99999"},
		"WHISTLE_CA_FILE":        {"missing.pem"},
		"WHISTLE_CREDENTIAL_DIR": {"", "missing"},
	} {
		s := fixture(t, false)
		for _, value := range values {
			s["FLINT_"+key] = value
			if _, err := load(shared.Runtime{}, s.lookup); err == nil {
				t.Errorf("accepted %s=%q", key, value)
			}
		}
	}
	s := fixture(t, false)
	file := filepath.Join(s["FLINT_WHISTLE_CREDENTIAL_DIR"], "mail.auth.push")
	for _, v := range []string{"", strings.Repeat("x", 31), strings.Repeat("x", 4097), strings.Repeat("x ", 33), strings.Repeat("mail.auth.publish", 4), strings.Repeat("events.push", 4)} {
		write(t, file, []byte(v))
		if _, err := load(shared.Runtime{}, s.lookup); err == nil || len(v) > 0 && strings.Contains(err.Error(), v) {
			t.Error("accepted or disclosed invalid credential")
		}
	}
}

func TestNoSharedMailRoute(t *testing.T) {
	for _, lane := range []string{"mail.auth", "mail.notification"} {
		s := fixture(t, false)
		dir := s["FLINT_WHISTLE_CREDENTIAL_DIR"]
		for _, suffix := range []string{".publish", ".push"} {
			if err := os.Rename(filepath.Join(dir, lane+suffix), filepath.Join(dir, "mail"+suffix)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := load(shared.Runtime{}, s.lookup); err == nil {
			t.Fatalf("accepted shared mail credentials instead of %s", lane)
		}
	}
}
