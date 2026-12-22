package config

import (
	"crypto/tls"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestPublisherIdentity(t *testing.T) {
	env := runtimeEnv(t)
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c, err := runtimeSettings(nil, lookup)
	if err != nil || c.Document.URI() != "spiffe://flint/document" || c.Publisher.URI() != "spiffe://flint/publisher" ||
		c.Document.TLS().MinVersion != tls.VersionTLS13 || c.Publisher.TLS().MinVersion != tls.VersionTLS13 {
		t.Fatalf("invalid Server identities: %v", err)
	}
	// Even an independent key pair cannot share the Document URI SAN.
	for _, uris := range [][]string{nil, {"spiffe://flint/document"}, {"spiffe://flint/publisher", "spiffe://flint/publisher"}, {"spiffe://flint/*"}, {"spiffe://flint/publisher?role=auth"}} {
		env["FLINT_WHISTLE_CERT_FILE"], env["FLINT_WHISTLE_KEY_FILE"] = certificate(t, uris...)
		if _, err := runtimeSettings(nil, lookup); err == nil {
			t.Fatalf("allowed %q", uris)
		}
	}
}

// The six input bits are defined in formal/CarabinerOracle.lean. Vary
// the Push settings as well, since they must never affect the Server.
func TestCarabinerOracle(t *testing.T) {
	path := os.Getenv("FLINT_CARABINER_ORACLE")
	if path == "" {
		t.Skip("use scripts/check-carabiner.sh to generate the Lean traces")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	base := runtimeEnv(t)
	dir := t.TempDir()
	for _, lane := range []string{"mail.auth", "mail.notification", "events", "purge"} {
		token := []byte(strings.Repeat(lane+".push", 4))
		if err := os.WriteFile(filepath.Join(dir, lane+".push"), token, 0600); err != nil {
			t.Fatal(err)
		}
	}
	count := 0
	for line := range strings.Lines(string(raw)) {
		row := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(row) != 5 || row[0] != strconv.Itoa(count) {
			t.Fatal(line)
		}
		s := maps.Clone(base)
		s["FLINT_NAMESPACE"] = row[1]
		if count&1 == 0 {
			s["FLINT_CARABINER_URL"] = "http://127.0.0.1"
		}
		if count&8 == 0 {
			s["FLINT_WHISTLE_CERT_FILE"] = s["FLINT_FLASHLIGHT_CERT_FILE"]
			s["FLINT_WHISTLE_KEY_FILE"] = s["FLINT_FLASHLIGHT_KEY_FILE"]
		}
		if count&2 == 0 {
			delete(s, "FLINT_FLASHLIGHT_CERT_FILE")
		}
		if count&4 == 0 {
			delete(s, "FLINT_WHISTLE_CERT_FILE")
		}
		if count&16 != 0 {
			s["FLINT_PUSH_AUTH"] = "ingress"
		}
		if count&32 != 0 {
			s["FLINT_WHISTLE_CREDENTIAL_DIR"] = dir
		}
		_, err := runtimeSettings(nil, func(k string) (string, bool) { v, ok := s[k]; return v, ok })
		if strconv.FormatBool(err == nil) != row[3] {
			t.Fatalf("case %s Server=%v", line, err)
		}
		count++
	}
	if count != 640 {
		t.Fatal(count)
	}
}
