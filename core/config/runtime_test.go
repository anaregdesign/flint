package config

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWorkerRole(t *testing.T) {
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	env := map[string]string{
		"FLINT_ISSUER": "https://id.example", "FLINT_HISTORY": "one", "FLINT_RP_NAME": " Example ",
		"FLINT_FLASHLIGHT_DATABASE": "local.flint.flashlight.main",
		"FLINT_CARABINER_URL":       "https://carabiner.example", "FLINT_CARABINER_CA_FILE": "/ca",
		"FLINT_FLASHLIGHT_CERT_FILE": "/cert", "FLINT_FLASHLIGHT_KEY_FILE": "/key",
		"FLINT_DATA_KEY_FILE": write("data", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))),
		"FLINT_CLIENTS_FILE":  "/clients", "FLINT_SIGNING_KEYS_FILE": "/keys",
		"FLINT_SMTP_ADDR": "smtp.example:587", "FLINT_SMTP_FROM": "notify@example.org",
		"FLINT_ID_TOKEN_TTL": "5m", "FLINT_NOTIFICATION_TTL": "24h", "FLINT_RECEIPT_TTL": "1m",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if _, err := workerSettings([]string{"private"}, func(string) (string, bool) { t.Fatal("read settings before rejecting arguments"); return "", false }); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal("invalid argument accepted or disclosed")
	}
	for key := range env {
		c, err := workerSettings(nil, func(k string) (string, bool) {
			if k == key {
				return "", false
			}
			return lookup(k)
		})
		if err == nil || !strings.Contains(err.Error(), key) || !reflect.ValueOf(c).IsZero() {
			t.Fatal("missing required worker input", key, err)
		}
	}
	for key, value := range map[string]string{"FLINT_SMTP_USER": "mailer", "FLINT_SMTP_PASSWORD_FILE": write("password", "secret"), "FLINT_RESTORE_CHECKPOINT_FILE": "private", "FLINT_PREVIOUS_HISTORY": "prior"} {
		env[key] = value
		if _, err := workerSettings(nil, lookup); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatal("worker accepted invalid input", key)
		}
		delete(env, key)
	}
	env["FLINT_SMTP_USER"] = "mailer"
	env["FLINT_SMTP_PASSWORD_FILE"] = write("pass", "password\r\n")
	env["FLINT_SMTP_CA_FILE"] = "/smtp-ca"
	env["FLINT_INVITATION_ONLY"] = "true"
	c, err := workerSettings(nil, lookup)
	if err != nil || c.RPName != "Example" || !c.InvitationOnly || c.IDTokenTTL != 5*time.Minute || c.SMTPCA != "/smtp-ca" {
		t.Fatal("unexpected worker settings", err)
	}
	d, err := c.SMTPDefaults()
	if err != nil || d.Username != "mailer" || d.Password != "password" || d.Host != "smtp.example" || d.Port != 587 || d.TLSMode != "starttls" {
		t.Fatal("unexpected worker SMTP defaults")
	}
}
