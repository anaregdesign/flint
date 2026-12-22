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

// TestCheckpointInterval runs only after all Flint writers have stopped.
// A pair of full-store fingerprints also needs an interval without TTL
// mutations. Deliberately place a live challenge inside the first interval
// so that skipping the precondition cannot silently pass.
func TestCheckpointInterval(t *testing.T) {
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
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	challenge := identity.Change{Kind: "put", Key: identity.Key("challenge", identity.Random()), Expires: time.Now().UTC().Add(2 * time.Second), Data: []byte("{}")}
	if err := store.Apply(ctx, []identity.Change{challenge}); err != nil {
		t.Fatal(err)
	}
	// Only Flashlight may remove the challenge. Do not ignore expired
	// records or extend any configured lifetime to force a match.
	for {
		cutoff := time.Now().UTC().Add(15 * time.Second).Truncate(time.Second)
		var cursor string
		for {
			ids, next, err := second.DuePage(ctx, cutoff, cursor, 100)
			if err != nil {
				t.Fatal(err)
			}
			if len(ids) > 0 {
				break
			}
			if next == "" {
				r, err := first.Get(ctx, challenge.Key)
				if err != nil || !r.Version.IsZero() {
					t.Fatal("TTL candidate missing from checkpoint precondition", err)
				}
				t.Logf("checkpoint interval ends %d", cutoff.Unix())
				return
			}
			cursor = next
		}
		select {
		case <-ctx.Done():
			t.Fatal("no quiescent interval for the two offline reads")
		case <-time.After(250 * time.Millisecond):
		}
	}
}
