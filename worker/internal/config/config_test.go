package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func certificate(t *testing.T, dir, name string, identities ...string) (string, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	for _, identity := range identities {
		uri, err := url.Parse(identity)
		if err != nil {
			t.Fatal(err)
		}
		cert.URIs = append(cert.URIs, uri)
	}
	raw, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return write(t, filepath.Join(dir, name+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})), write(t, filepath.Join(dir, name+".key"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func fixture(t *testing.T, ingress bool) settings {
	t.Helper()
	dir := t.TempDir()
	s := settings{
		"FLINT_LISTEN":        "127.0.0.1:8080",
		"FLINT_CARABINER_URL": "https://carabiner:8443",
		"FLINT_NAMESPACE":     "flint",
		"FLINT_DATA_KEY_FILE": write(t, filepath.Join(dir, "data"), []byte(base64.RawURLEncoding.EncodeToString(make([]byte, 32)))),
	}
	s["FLINT_FLASHLIGHT_CERT_FILE"], s["FLINT_FLASHLIGHT_KEY_FILE"] = certificate(t, dir, "doc", "spiffe://flint/document")
	s["FLINT_CARABINER_CA_FILE"] = s["FLINT_FLASHLIGHT_CERT_FILE"]
	if ingress {
		s["FLINT_PUSH_AUTH"] = "ingress"
		s["FLINT_LISTEN"] = ":8080"
	} else {
		s["FLINT_WHISTLE_CREDENTIAL_DIR"] = dir
		for _, name := range []string{"mail.auth", "mail.notification", "events", "purge"} {
			write(t, filepath.Join(dir, name+".push"), []byte(strings.Repeat(name+".push", 4)+"\n"))
		}
	}
	return s
}

func (s settings) load() (Runtime, error) {
	base, err := shared.Storage(nil, s.lookup)
	if err != nil {
		return Runtime{}, err
	}
	return load(base, s.lookup)
}

func TestWorkerAuth(t *testing.T) {
	for _, ingress := range []bool{false, true} {
		s := fixture(t, ingress)
		c, err := s.load()
		if err != nil || c.Whistle.TrustedIngress != ingress || c.TLS != nil || len(c.Whistle.Routes) != 4 || c.Whistle.Namespace != c.Base.Namespace || c.Document.TLS().MinVersion != tls.VersionTLS13 {
			t.Fatalf("loopback/ingress %v: %v", ingress, err)
		}
		for name, push := range c.Whistle.Routes {
			if (push == "") != ingress || !ingress && push != strings.Repeat(name+".push", 4) {
				t.Fatalf("invalid Push credential for %s", name)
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

	c, err := s.load()
	if err != nil || c.TLS == nil || c.TLS.MinVersion < tls.VersionTLS12 || c.Document.TLS().RootCAs == nil || c.Whistle.TrustedIngress {
		t.Fatalf("HTTPS settings %v", err)
	}
	delete(s, "FLINT_TLS_KEY_FILE")
	if _, err := s.load(); err == nil {
		t.Error("missing TLS key")
	}
}

func TestRejectTransportSettings(t *testing.T) {
	for key, values := range map[string][]string{
		"HEALTH_ADDR": {"", ":0", "localhost", ":65536"}, "LISTEN": {"", ":8080", "0.0.0.0:8080", "localhost:8080", "127.0.0.1:0", "127.0.0.1:65536"},
		"PUSH_AUTH": {"", "google", "none", "Ingress"},

		"CARABINER_CA_FILE": {"", "missing"},
		"CARABINER_URL":     {"", "http://localhost", "http://127.0.0.1", "https://carabiner/", "http://public.example", "https://user@whistle", "https://whistle/path", "https://whistle?", "https://whistle#", "https://whistle:", "https://whistle:0", "https://whistle:99999"},

		"WHISTLE_CREDENTIAL_DIR": {"", "missing"},
	} {
		s := fixture(t, false)
		for _, value := range values {
			s["FLINT_"+key] = value
			if _, err := s.load(); err == nil {
				t.Errorf("accepted %s=%q", key, value)
			}
		}
	}
	s := fixture(t, false)
	file := filepath.Join(s["FLINT_WHISTLE_CREDENTIAL_DIR"], "mail.auth.push")
	for _, v := range []string{"", strings.Repeat("x", 31), strings.Repeat("x", 4097), strings.Repeat("x ", 33), strings.Repeat("events.push", 4), base64.RawURLEncoding.EncodeToString(make([]byte, 32))} {
		write(t, file, []byte(v))
		if _, err := s.load(); err == nil || len(v) > 0 && strings.Contains(err.Error(), v) {
			t.Error("accepted or disclosed invalid credential")
		}
	}
}

func TestNoSharedMailRoute(t *testing.T) {
	for _, lane := range []string{"mail.auth", "mail.notification"} {
		s := fixture(t, false)
		dir := s["FLINT_WHISTLE_CREDENTIAL_DIR"]
		if err := os.Rename(filepath.Join(dir, lane+".push"), filepath.Join(dir, "mail.push")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.load(); err == nil {
			t.Fatalf("accepted shared mail credentials instead of %s", lane)
		}
	}
}
