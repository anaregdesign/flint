package integration_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/config"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/whistle/sdks/go"
)

// While delivery is fenced there must be five broker admissions, no
// business results and no mail rows. Check both RPC replicas on restart.
func TestPendingMail(t *testing.T) {
	if !regexp.MustCompile("^flint-test-[a-f0-9]{16}$").MatchString(os.Getenv("FLINT_TEST_FLASHLIGHT_NETWORK")) {
		t.Skip("requires the isolated Compose fixture")
	}
	first, peer := openFlashlightPair(t)
	ctx := t.Context()
	raw, err := os.ReadFile(os.Getenv("FLINT_TEST_CONFIG_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	var history string
	for line := range strings.Lines(string(raw)) {
		if s, ok := strings.CutPrefix(line, "FLINT_HISTORY="); ok {
			history = strings.TrimSpace(s)
		}
	}
	if history == "" {
		t.Fatal("missing fixture history")
	}
	dir := filepath.Join(os.Getenv("WHISTLE_FIXTURE_DIR"), "publisher")
	cert, err := config.LoadClientIdentity(os.Getenv("FLINT_CARABINER_CA_FILE"), filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, endpoint := range []string{"FLINT_CARABINER_URL", "FLINT_TEST_FLASHLIGHT_PEER_URL"} {
		tr := &http.Transport{TLSClientConfig: cert.TLS(), ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		c, err := sdk.NewClient(&http.Client{Transport: tr, Timeout: 3 * time.Second}, os.Getenv(endpoint), os.Getenv("FLINT_NAMESPACE"))
		if err != nil {
			t.Fatal(err)
		}
		for i := range 5 {
			id := identity.Key("operation", "https://localhost:8443", history, "public", fmt.Sprintf("disposable-mail-%d", i))
			response, err := c.LookupPublish(ctx, "flint.mail.auth", id)
			if err != nil || response.PublicationId == "" {
				t.Fatal("missing Whistle admission", i, err)
			}
			if len(ids) < 5 {
				ids = append(ids, response.PublicationId)
			} else if ids[i] != response.PublicationId {
				t.Fatal("admission mismatch")
			}
			for _, db := range []identity.Store{first, peer} {
				if result, err := db.Get(ctx, id); err != nil || !result.Version.IsZero() {
					t.Fatal("unexpected application while Worker stopped")
				}
			}
		}
	}
	for token := ""; ; {
		keys, next, err := first.PageKeys(ctx, time.Time{}, token, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if strings.HasPrefix(key, "mail-") {
				t.Fatal("unexpected durable Outbox")
			}
		}
		if next == "" {
			break
		}
		token = next
	}
	t.Logf("publication fingerprint %s", identity.Digest([]byte(strings.Join(ids, "\n"))))
}
