package integration_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/config"
	"github.com/anaregdesign/flint/core/identity"
)

// Only Compose runs this test, with both Servers stopped. Write through the
// isolated Document API, then let Flashlight reclaim it with Flint offline.
func TestIndependentCleanup(t *testing.T) {
	if !regexp.MustCompile("^flint-test-[a-f0-9]{16}$").MatchString(os.Getenv("FLINT_TEST_FLASHLIGHT_NETWORK")) {
		t.Skip("requires the isolated Compose fixture")
	}
	first, second := openFlashlightPair(t)
	key, err := config.KeyFile(filepath.Join(os.Getenv("FLINT_TEST_SECRETS_DIR"), "data-key"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := identity.SealStore(first, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	now := time.Now().UTC()
	due := make([]identity.Change, 145)
	for i := range due {
		due[i] = identity.Change{Kind: "put", Key: identity.Key("challenge", identity.Random()), Expires: now.Add(-time.Second), Data: []byte("{}")}
	}
	live := identity.Change{Kind: "put", Key: identity.Key("challenge", identity.Random()), Expires: now.Add(time.Hour), Data: []byte("{}")}
	if err := store.Apply(ctx, []identity.Change{live}); err != nil {
		t.Fatal(err)
	}
	for batch := range slices.Chunk(due, 20) {
		if err := store.Apply(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	for len(due) > 0 {
		r, err := second.Get(ctx, due[0].Key)
		if err != nil {
			t.Fatal(err)
		}
		if !r.Version.IsZero() {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		due = due[1:]
	}
	if r, err := second.Get(ctx, live.Key); err != nil || r.Version.IsZero() {
		t.Fatal("live challenge lost")
	}
	t.Logf("145 expired challenges cleared with both Server and Worker stopped in %s", time.Since(now).Round(time.Millisecond))
}
