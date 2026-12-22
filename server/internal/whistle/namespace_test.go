package whistle

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/anaregdesign/flint/core/config"
	"github.com/anaregdesign/flint/core/identity"
)

// The fixture reopens one RPC replica between publish and recover. Both
// Namespaces deliberately use the same topic, job, publisher and producer ID.
func TestNamespacePublication(t *testing.T) {
	phase := os.Getenv("FLINT_TEST_PUBLICATION_PHASE")
	if phase == "" {
		t.Skip("run through scripts/flashlight-test.sh with FLINT_TEST_OTHER_NAMESPACE")
	}
	first, second := os.Getenv("FLINT_NAMESPACE"), os.Getenv("FLINT_TEST_OTHER_NAMESPACE")
	if !shared.ValidNamespace(first) || !shared.ValidNamespace(second) || first == second {
		t.Fatal("expected two independent Namespaces")
	}
	dir := filepath.Join(os.Getenv("WHISTLE_FIXTURE_DIR"), "publisher")
	id, err := shared.LoadClientIdentity(os.Getenv("FLINT_CARABINER_CA_FILE"), filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	dial := func(name, endpoint string) *Client {
		c, err := New(os.Getenv(endpoint), name, id.TLS(), make([]byte, 32), "https://issuer.example", "history-one")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Close)
		return c
	}
	source := dial(first, "FLINT_CARABINER_URL")
	peer := dial(first, "FLINT_TEST_FLASHLIGHT_PEER_URL")
	other := dial(second, "FLINT_TEST_FLASHLIGHT_PEER_URL")
	ref := identity.Command{ID: identity.Key("operation", "shared"), Issuer: "https://issuer.example", History: "history-one", Issued: time.Now().UTC()}
	ctx := t.Context()
	path := filepath.Join(os.Getenv("WHISTLE_FIXTURE_DIR"), "publication")
	switch phase {
	case "publish":
		pub, err := source.PublishCommand(ctx, ref)
		if err != nil || pub == "" {
			t.Fatalf("expected publication, got %q, %v", pub, err)
		}
		if err := os.WriteFile(path, []byte(pub), 0600); err != nil {
			t.Fatal(err)
		}
	case "recover":
		pub, err := os.ReadFile(path)
		if err != nil || len(pub) == 0 {
			t.Fatalf("missing fixture receipt: %v", err)
		}
		for _, c := range []*Client{peer, source} {
			if got, err := c.lookup(ctx, ref); err != nil || got != string(pub) {
				t.Fatalf("lost publication after restart: %q, %v", got, err)
			}
		}
		if got, err := other.lookup(ctx, ref); err != nil || got != "" {
			t.Fatalf("publication crossed Namespaces: %q, %v", got, err)
		}
		got, err := other.PublishCommand(ctx, ref)
		if err != nil || got == "" {
			t.Fatalf("independent publish: %q, %v", got, err)
		}
		if got2, err := other.lookup(ctx, ref); err != nil || got2 != got {
			t.Fatalf("missing independent publication: %q, %v", got2, err)
		}
		if got, err := source.lookup(ctx, ref); err != nil || got != string(pub) {
			t.Fatalf("source receipt changed: %q, %v", got, err)
		}
	default:
		t.Fatal("unexpected fixture phase")
	}
}
