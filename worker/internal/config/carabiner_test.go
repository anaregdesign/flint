package config

import (
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"

	shared "github.com/anaregdesign/flint/core/config"
)

func TestDocumentIdentity(t *testing.T) {
	s := fixture(t, true)
	for _, uris := range [][]string{nil, {"spiffe://flint/document", "spiffe://flint/document"}, {"spiffe://flint/*"}, {"spiffe://flint/document?role=auth"}} {
		s["FLINT_FLASHLIGHT_CERT_FILE"], s["FLINT_FLASHLIGHT_KEY_FILE"] = certificate(t, t.TempDir(), "doc", uris...)
		if _, err := s.load(); err == nil {
			t.Fatalf("allowed %q behind authenticated ingress", uris)
		}
	}
}

// The six input bits are defined in formal/CarabinerOracle.lean. Supplying
// or omitting a publisher certificate must never affect Worker startup.
func TestCarabinerOracle(t *testing.T) {
	path := os.Getenv("FLINT_CARABINER_ORACLE")
	if path == "" {
		t.Skip("use scripts/check-carabiner.sh to generate the Lean traces")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	base := fixture(t, false)
	base["FLINT_WHISTLE_CERT_FILE"], base["FLINT_WHISTLE_KEY_FILE"] = certificate(t, t.TempDir(), "pub", "spiffe://flint/publisher")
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
		if count&32 == 0 {
			delete(s, "FLINT_WHISTLE_CREDENTIAL_DIR")
		}
		c, storageErr := shared.Storage(nil, s.lookup)
		if storageErr == nil {
			_, storageErr = shared.LoadClientIdentity(c.CAFile, c.CertFile, c.KeyFile)
		}
		_, workerErr := s.load()
		if strconv.FormatBool(storageErr == nil) != row[2] || strconv.FormatBool(workerErr == nil) != row[4] {
			t.Fatalf("case %s storage=%v Worker=%v", line, storageErr, workerErr)
		}
		count++
	}
	if count != 640 {
		t.Fatal(count)
	}
}
