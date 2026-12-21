package integration_test

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// The smoke test compares these fingerprints with delivery fenced. Check
// both replicas on each side of the restart without printing document IDs.
func TestPendingMail(t *testing.T) {
	if !regexp.MustCompile("^flint-test-[a-f0-9]{16}$").MatchString(os.Getenv("FLINT_TEST_FLASHLIGHT_NETWORK")) {
		t.Skip("requires the isolated Compose fixture")
	}
	first, peer := openFlashlightPair(t)
	ctx := t.Context()
	var ids []string
	for token := ""; ; {
		keys, next, err := first.PageKeys(ctx, time.Time{}, token, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if !strings.HasPrefix(key, "mail-") {
				continue
			}
			a, err := first.Get(ctx, key)
			if err != nil || a.Version.IsZero() {
				t.Fatalf("missing pending mail: %v", err)
			}
			b, err := peer.Get(ctx, key)
			if err != nil || !a.Version.Equal(b.Version) {
				t.Fatalf("replicas disagree about pending mail: %v", err)
			}
			ids = append(ids, key+" "+a.Version.UTC().Format(time.RFC3339Nano))
		}
		if next == "" {
			break
		}
		token = next
	}
	if len(ids) != 5 {
		t.Fatalf("expected five pending jobs, got %d", len(ids))
	}
	slices.Sort(ids)
	t.Logf("outbox fingerprint %s", identity.Digest([]byte(strings.Join(ids, "\n"))))
}
