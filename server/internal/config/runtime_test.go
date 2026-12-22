package config

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func runtimeFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private-file")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runtimeTLS(t *testing.T, now time.Time) (string, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"id.example.test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return runtimeFile(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}))),
		runtimeFile(t, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
}

func runtimeEnv(t *testing.T) map[string]string {
	t.Helper()
	cert, key := runtimeTLS(t, time.Now())
	secret := func(b byte) string {
		return runtimeFile(t, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))+"\n")
	}
	docCert, docKey := certificate(t, "spiffe://flint/document")
	pubCert, pubKey := certificate(t, "spiffe://flint/publisher")
	return map[string]string{
		"FLINT_WHISTLE_CERT_FILE": pubCert, "FLINT_WHISTLE_KEY_FILE": pubKey,
		"FLINT_ISSUER": "https://id.example.test:8443", "FLINT_HISTORY": "generation-a",
		"FLINT_RP_NAME": "Example", "FLINT_LISTEN": ":8443", "FLINT_WEB_DIR": "/web",
		"FLINT_TLS_CERT_FILE": cert, "FLINT_TLS_KEY_FILE": key,
		"FLINT_NAMESPACE":         "flint",
		"FLINT_CARABINER_URL":     "https://carabiner.example.test:8080",
		"FLINT_CARABINER_CA_FILE": docCert, "FLINT_FLASHLIGHT_CERT_FILE": docCert,
		"FLINT_FLASHLIGHT_KEY_FILE": docKey, "FLINT_CLIENTS_FILE": "/clients.json",
		"FLINT_SIGNING_KEYS_FILE": "/keys.json", "FLINT_DATA_KEY_FILE": secret(1),
		"FLINT_OPERATOR_TOKEN_FILE": secret(2), "FLINT_METRICS_TOKEN_FILE": secret(3),
		"FLINT_SIGNUP_PAUSED": "false", "FLINT_SEND_COOLDOWN": "30s", "FLINT_SEND_LIMIT": "60", "FLINT_RECOVERY_RESERVE": "15",
		"FLINT_SMTP_ADDR": "smtp.example.test:587", "FLINT_SMTP_FROM": "noreply@example.test",
		"FLINT_SESSION_IDLE_TIMEOUT": "15m", "FLINT_SESSION_MAX_LIFETIME": "8h",
		"FLINT_CODE_TTL": "60s", "FLINT_FLOW_TTL": "10m", "FLINT_ID_TOKEN_TTL": "5m",
		"FLINT_ACCESS_TOKEN_TTL": "12m", "FLINT_LINK_TTL": "15m", "FLINT_GRANT_TTL": "6m",
		"FLINT_CHALLENGE_TTL": "3m", "FLINT_PROOF_TTL": "2m", "FLINT_AUDIT_TTL": "168h",
		"FLINT_RECEIPT_TTL": "1m", "FLINT_NOTIFICATION_TTL": "24h",
		"FLINT_RATE_WINDOW": "1m", "FLINT_RATE_LIMIT": "30", "FLINT_MAX_KEYS": "8",
	}
}

func TestLoadRuntime(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"flint"}
	for key, value := range runtimeEnv(t) {
		t.Setenv(key, value)
	}
	t.Setenv("FLINT_RP_NAME", "　Example ID ")
	t.Setenv("FLINT_NAMESPACE", "issuer-prod")
	t.Setenv("FLINT_SMTP_USER", "mailer")
	t.Setenv("FLINT_SMTP_PASSWORD_FILE", runtimeFile(t, "private-password\r\n"))
	t.Setenv("FLINT_SMTP_CA_FILE", "/smtp/ca")
	got, err := LoadRuntime()
	if err != nil {
		t.Fatal(err)
	}
	if db, err := LoadNamespace(); err != nil || db != "issuer-prod" || got.Namespace != db {
		t.Fatal("runtime and standalone checks must preserve the configured namespace name")
	}
	if got.RPName != "Example ID" || got.History != "generation-a" ||
		got.TLS.Leaf == nil || got.User != "mailer" || got.Password != "" || got.SMTPCA != "" ||
		!bytes.Equal(got.DataKey, bytes.Repeat([]byte{1}, 32)) ||
		got.OperatorToken != base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)) {
		t.Fatal("unexpected issuer history, TLS or secret material")
	}
	if got.CodeTTL != time.Minute || got.FlowTTL != 10*time.Minute || got.IDTokenTTL != 5*time.Minute ||
		got.AccessTokenTTL != 12*time.Minute || got.LinkTTL != 15*time.Minute || got.GrantTTL != 6*time.Minute ||
		got.ChallengeTTL != 3*time.Minute || got.ProofTTL != 2*time.Minute || got.AuditTTL != 168*time.Hour ||
		got.ReceiptTTL != time.Minute || got.NotificationTTL != 24*time.Hour ||
		got.RateWindow != time.Minute || got.RateLimit != 30 || got.MaxKeys != 8 {
		t.Fatal("unexpected runtime limits")
	}
	os.Args = append(os.Args, "--private-argument")
	if _, err := LoadRuntime(); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("application arguments must be rejected without echoing their values")
	}
}

func TestRuntimeNamespace(t *testing.T) {
	env := runtimeEnv(t)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	delete(env, "FLINT_NAMESPACE")
	if _, err := runtimeSettings(nil, lookup); err == nil {
		t.Fatal("missing namespace was accepted")
	}
	for _, name := range []string{"a", "tenant-1", strings.Repeat("z", 53)} {
		env["FLINT_NAMESPACE"] = name
		if c, err := runtimeSettings(nil, lookup); err != nil || c.Namespace != name {
			t.Errorf("valid namespace name %q was rejected or changed: %v", name, err)
		}
	}
}

func TestRuntimeRequiredSettings(t *testing.T) {
	env := runtimeEnv(t)
	for name := range env {
		got, err := runtimeSettings(nil, func(k string) (string, bool) {
			if k == name {
				return "", false
			}
			v, ok := env[k]
			return v, ok
		})
		if err == nil || !strings.Contains(err.Error(), name) || !reflect.ValueOf(got).IsZero() {
			t.Errorf("expected a named error and no partial configuration for missing %s", name)
		}
	}
	for _, pair := range [][2]string{{"1", "2"}, {"1000000", "12"}} {
		env["FLINT_RATE_LIMIT"], env["FLINT_MAX_KEYS"] = pair[0], pair[1]
		c, err := runtimeSettings(nil, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil || c.User != "" || c.Password != "" || c.SMTPCA != "" {
			t.Fatalf("valid limits and no optional settings returned %v", err)
		}
	}
}

func TestRuntimeInvalidSettings(t *testing.T) {
	env := runtimeEnv(t)
	for name, invalid := range map[string][]string{
		"ISSUER": {"http://id.example.test", "https://id.example.test/", "https://private@id.example.test",
			"https://id.example.test:443", "https://id.example.test:0", "https://id.example.test:65536",
			"https://id.example.test:01", "https://id.example.test:", "https://ID.example.test", "https://id.example.test?private"},
		"RP_NAME": {"private\u2067", "\u200b", strings.Repeat("名", 65)},
		"NAMESPACE": {"", " ", " private", "private ", "private\n", "private:value", "private名",
			"0", "A", "flashlight.flint", "two_words", strings.Repeat("a", 54), "_private", ".private", "-private", "/private", strings.Repeat("a", 65)},
		"HISTORY": {" ", "private\nvalue", " private"}, "HEALTH_ADDR": {"", ":0", "localhost", ":65536"}, "LISTEN": {":0", ":123456", "private"},
		"PREVIOUS_HISTORY": {"generation-a", "private\rvalue", "private "},
		"SMTP_ADDR":        {":587", "private:abc"}, "SMTP_FROM": {"private <user@example.test>"},
		"RATE_LIMIT": {"0", "1000001", "1.5"}, "MAX_KEYS": {"1", "13"},
		"CODE_TTL": {"0s", "1.5m"}, "RECEIPT_TTL": {"59s"},
		"TLS_CERT_FILE": {"private-missing-file"}, "TLS_KEY_FILE": {"private-missing-file"},
		"DATA_KEY_FILE":       {"private-missing-file", runtimeFile(t, strings.Repeat("A", 42)), runtimeFile(t, strings.Repeat("A", 43)+"=")},
		"WHISTLE_CERT_FILE":   {"private-missing-file", env["FLINT_FLASHLIGHT_CERT_FILE"]},
		"WHISTLE_KEY_FILE":    {"private-missing-file"},
		"OPERATOR_TOKEN_FILE": {env["FLINT_DATA_KEY_FILE"], runtimeFile(t, "private!")},
	} {
		name = "FLINT_" + name
		for _, bad := range invalid {
			c, err := runtimeSettings(nil, func(k string) (string, bool) {
				if k == name {
					return bad, true
				}
				v, ok := env[k]
				return v, ok
			})
			if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private") || !reflect.ValueOf(c).IsZero() {
				t.Errorf("expected a redacted error for invalid %s", name)
			}
		}
	}
}

func TestRuntimeRejectsWrongIssuerCertificate(t *testing.T) {
	env := runtimeEnv(t)
	load := func() {
		t.Helper()
		_, err := runtimeSettings(nil, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err == nil || !strings.Contains(err.Error(), "FLINT_TLS_CERT_FILE") {
			t.Errorf("expected an issuer TLS error, got %v", err)
		}
	}
	env["FLINT_ISSUER"] = "https://other.example.test"
	load()
	env["FLINT_ISSUER"] = "https://id.example.test"
	for _, delta := range []time.Duration{-2 * time.Hour, 2 * time.Hour} {
		env["FLINT_TLS_CERT_FILE"], env["FLINT_TLS_KEY_FILE"] = runtimeTLS(t, time.Now().Add(delta))
		load()
	}
}

func TestAdmissionAndCollectorSettings(t *testing.T) {
	env := runtimeEnv(t)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	env["FLINT_SIGNUP_PAUSED"] = "true"
	c, err := runtimeSettings(nil, lookup)
	if err != nil || !c.SignupPaused || c.SendLimit != 60 || c.RecoveryReserve != 15 || c.SendCooldown != 30*time.Second || c.MetricsToken == "" || c.MetricsToken == c.OperatorToken {
		t.Fatalf("invalid admission configuration: %v", err)
	}
	for k, vals := range map[string][]string{
		"FLINT_SIGNUP_PAUSED":      {"TRUE", "", "0", "off", "false "},
		"FLINT_SEND_LIMIT":         {"1", "15", "1000001"},
		"FLINT_RECOVERY_RESERVE":   {"0", "60", "61"},
		"FLINT_SEND_COOLDOWN":      {"0s", "-1m", "1.1s", "20"},
		"FLINT_METRICS_TOKEN_FILE": {env["FLINT_DATA_KEY_FILE"], env["FLINT_OPERATOR_TOKEN_FILE"], runtimeFile(t, "not-a-key")},
	} {
		old := env[k]
		for _, value := range vals {
			env[k] = value
			if got, err := runtimeSettings(nil, lookup); err == nil || !strings.Contains(err.Error(), k) || !reflect.ValueOf(got).IsZero() {
				t.Errorf("invalid %s accepted or misreported: %v", k, err)
			}
		}
		env[k] = old
	}
}

func TestPlatformSettings(t *testing.T) {
	env := runtimeEnv(t)
	read := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	for k, v := range map[string]string{
		"FLINT_LOGIN_ALERTS": "yes", "FLINT_INVITATION_ONLY": "1", "FLINT_SUPPORT_URL": "http://example.com",
		"FLINT_MANAGEMENT_TOKEN_FILE": env["FLINT_OPERATOR_TOKEN_FILE"],
		"FLINT_EXTERNAL_OIDC_FILE":    runtimeFile(t, ""), "FLINT_RESTORE_CHECKPOINT_FILE": env["FLINT_OPERATOR_TOKEN_FILE"],
	} {
		env[k] = v
		if _, err := runtimeSettings(nil, read); err == nil || !strings.Contains(err.Error(), k) {
			t.Fatal(k, err)
		}
		delete(env, k)
	}
	env["FLINT_MANAGEMENT_TOKEN_FILE"] = runtimeFile(t, base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32)))
	env["FLINT_LOGIN_ALERTS"] = "true"
	env["FLINT_INVITATION_ONLY"] = "true"
	env["FLINT_SUPPORT_URL"] = "https://example.com/help"
	c, err := runtimeSettings(nil, read)
	if err != nil || !c.LoginAlerts || !c.InvitationOnly || c.SupportURL == "" || c.ManagementToken == "" {
		t.Fatal("platform config", err)
	}
}

func TestOfflineSettings(t *testing.T) {
	env := runtimeEnv(t)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	env["FLINT_PREVIOUS_HISTORY"] = "prior"
	env["FLINT_RESTORE_CHECKPOINT_FILE"] = env["FLINT_OPERATOR_TOKEN_FILE"]
	if _, err := runtimeSettings(nil, lookup); err == nil {
		t.Fatal("server accepted restore evidence")
	}
	for _, key := range []string{"SMTP_ADDR", "SMTP_FROM", "TLS_CERT_FILE", "TLS_KEY_FILE", "RP_NAME", "WEB_DIR", "LISTEN", "OPERATOR_TOKEN_FILE", "METRICS_TOKEN_FILE", "SESSION_IDLE_TIMEOUT"} {
		delete(env, "FLINT_"+key)
	}
	c, err := bootstrapSettings(nil, lookup)
	if err != nil || c.PreviousHistory != "prior" || c.RestoreCheckpoint == "" || c.AuditTTL != 168*time.Hour || c.IDTokenTTL != 5*time.Minute || c.ReceiptTTL != time.Minute {
		t.Fatalf("offline settings: %v", err)
	}
	if _, err := bootstrapSettings([]string{"--help"}, func(string) (string, bool) { t.Fatal("read environment before rejecting arguments"); return "", false }); err == nil {
		t.Fatal("initializer accepted an argument")
	}
	for _, bad := range []string{"", "generation-a", "private\rvalue", "private "} {
		env["FLINT_PREVIOUS_HISTORY"] = bad
		c, err := bootstrapSettings(nil, lookup)
		if err == nil || !strings.Contains(err.Error(), "FLINT_PREVIOUS_HISTORY") || !reflect.ValueOf(c).IsZero() {
			t.Fatal("invalid restore settings", err)
		}
	}
}

func certificate(t *testing.T, identities ...string) (string, string) {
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
	return runtimeFile(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))), runtimeFile(t, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))
}

func TestManagedIngress(t *testing.T) {
	env := runtimeEnv(t)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	env["FLINT_TLS_TERMINATION"] = "ingress"
	env["PORT"] = "8443"
	if _, err := runtimeSettings(nil, lookup); err == nil {
		t.Fatal("ambiguous TLS termination")
	}
	delete(env, "FLINT_TLS_CERT_FILE")
	delete(env, "FLINT_TLS_KEY_FILE")
	if c, err := runtimeSettings(nil, lookup); err != nil || c.TLS.Leaf != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"127.0.0.1:8443", ":8080"} {
		env["FLINT_LISTEN"] = addr
		if _, err := runtimeSettings(nil, lookup); err == nil {
			t.Fatal("wrong listener accepted")
		}
	}
}
