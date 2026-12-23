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

// Only Compose runs this test, with both Servers and the Flint Worker stopped.
// Write through the isolated Document API, then let Flashlight reclaim it.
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
	t.Logf("145 expired challenges cleared with both Flint Servers and the Flint Worker stopped in %s", time.Since(now).Round(time.Millisecond))
}

func TestCarabinerServeRetainsExpiredDocument(t *testing.T) {
	if os.Getenv("FLINT_TEST_CARABINER_TTL_WORKER") != "true" ||
		!regexp.MustCompile("^flint-test-[a-f0-9]{16}$").MatchString(os.Getenv("FLINT_TEST_FLASHLIGHT_NETWORK")) {
		t.Skip("requires the isolated RPC-only Carabiner fixture")
	}
	prefix := os.Getenv("FLINT_TEST_CARABINER_TTL_PREFIX")
	if !regexp.MustCompile("^[a-f0-9]{16}$").MatchString(prefix) {
		t.Fatal("requires a unique TTL test prefix")
	}
	first, _ := openFlashlightPair(t)
	key, err := config.KeyFile(filepath.Join(os.Getenv("FLINT_TEST_SECRETS_DIR"), "data-key"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := identity.SealStore(first, key)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	expired := identity.Key("challenge", prefix+"-expired")
	live := identity.Key("challenge", prefix+"-live")
	now := time.Now().UTC()
	if err := store.Apply(ctx, []identity.Change{
		{Kind: "put", Key: expired, Expires: now.Add(-time.Second), Data: []byte("{}")},
		{Kind: "put", Key: live, Expires: now.Add(time.Hour), Data: []byte("{}")},
	}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(31 * time.Second)
	for _, candidate := range []string{expired, live} {
		record, err := first.Get(ctx, candidate)
		if err != nil || record.Version.IsZero() {
			t.Fatalf("RPC-only Carabiner serve reclaimed %s without a TTL worker: %v", candidate, err)
		}
	}
	t.Log("RPC-only Carabiner serve retained the expired document and live control without a TTL worker")
}

func TestTTLWorkerRemovesOnlyEligibleDocument(t *testing.T) {
	if os.Getenv("FLINT_TEST_CARABINER_TTL_WORKER") != "true" ||
		!regexp.MustCompile("^flint-test-[a-f0-9]{16}$").MatchString(os.Getenv("FLINT_TEST_FLASHLIGHT_NETWORK")) {
		t.Skip("requires the isolated RPC-only Carabiner fixture")
	}
	prefix := os.Getenv("FLINT_TEST_CARABINER_TTL_PREFIX")
	if !regexp.MustCompile("^[a-f0-9]{16}$").MatchString(prefix) {
		t.Fatal("requires a unique TTL test prefix")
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
	expired := identity.Key("challenge", prefix+"-expired")
	live := identity.Key("challenge", prefix+"-live")
	for {
		a, err := first.Get(ctx, expired)
		if err != nil {
			t.Fatal(err)
		}
		b, err := second.Get(ctx, expired)
		if err != nil {
			t.Fatal(err)
		}
		if a.Version.IsZero() && b.Version.IsZero() {
			break
		}
		if a.Version.IsZero() != b.Version.IsZero() {
			t.Fatal("TTL removal was not visible through both Carabiner replicas")
		}
		select {
		case <-ctx.Done():
			t.Fatal("TTL worker did not remove the expired document")
		case <-time.After(250 * time.Millisecond):
		}
	}
	record, err := first.Get(ctx, live)
	if err != nil || record.Version.IsZero() {
		t.Fatalf("TTL worker removed the live control document on the first replica: %v", err)
	}
	peer, err := second.Get(ctx, live)
	if err != nil || peer.Version.IsZero() {
		t.Fatalf("TTL worker removed the live control document on the second replica: %v", err)
	}
	if err := store.Apply(ctx, []identity.Change{{Kind: "delete", Key: live, Version: record.Version}}); err != nil {
		t.Fatal(err)
	}
	t.Log("selected TTL worker removed only the expired document across both Carabiner replicas")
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
