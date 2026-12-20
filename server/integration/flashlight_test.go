package integration_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/flashlightstore"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/server/internal/config"
)

func openFlashlight(t *testing.T, endpoint, database string) (*flashlightstore.Store, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, err := flashlightstore.Open(ctx, endpoint, database, os.Getenv("FLINT_FLASHLIGHT_CA_FILE"),
		os.Getenv("FLINT_FLASHLIGHT_CERT_FILE"), os.Getenv("FLINT_FLASHLIGHT_KEY_FILE"))
	if err == nil {
		t.Cleanup(func() { s.Close() })
	}
	return s, err
}

// The fixture publishes only loopback endpoints, each with the same private
// test CA. Never implicitly run these write tests on a configured issuer.
func openFlashlightPair(t *testing.T) (*flashlightstore.Store, *flashlightstore.Store) {
	t.Helper()
	peer := os.Getenv("FLINT_TEST_FLASHLIGHT_PEER_URL")
	if peer == "" {
		t.Skip("run scripts/flashlight-test.sh to start a disposable Flashlight cluster")
	}
	primary := os.Getenv("FLINT_FLASHLIGHT_URL")
	if primary == peer || !strings.HasPrefix(primary, "https://127.0.0.1:") ||
		!strings.HasPrefix(peer, "https://127.0.0.1:") {
		t.Fatal("expected two different loopback Flashlight endpoints")
	}
	database, err := config.LoadFlashlightDatabase()
	if err != nil {
		t.Fatal(err)
	}
	open := func(endpoint string) *flashlightstore.Store {
		t.Helper()
		s, err := openFlashlight(t, endpoint, database)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	return open(primary), open(peer)
}

// Other tests share the same indexes and may expect every candidate to be
// encrypted. Remove the adapter's own raw rows before returning the cluster.
func cleanIndexedRows(t *testing.T, s *flashlightstore.Store, keys []string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for chunk := range slices.Chunk(keys, 20) {
			var deletes []identity.Change
			for _, key := range chunk {
				r, err := s.Get(ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				if !r.Version.IsZero() {
					deletes = append(deletes, identity.Change{Kind: "delete", Key: key, Version: r.Version})
				}
			}
			if len(deletes) != 0 {
				if err := s.Apply(ctx, deletes); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

func TestFlashlightDatabaseIsolation(t *testing.T) {
	otherName := os.Getenv("FLINT_TEST_FLASHLIGHT_OTHER_DATABASE")
	if otherName == "" {
		t.Skip("set FLINT_TEST_FLASHLIGHT_OTHER_DATABASE for the isolation test")
	}
	first, peer := openFlashlightPair(t)
	ctx := t.Context()
	endpoint := os.Getenv("FLINT_FLASHLIGHT_URL")
	other, err := openFlashlight(t, endpoint, otherName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := openFlashlight(t, endpoint, "missing-"+identity.Random()); err == nil {
		t.Fatal("opened an unregistered database")
	}

	// The same collection and document ID must be independently reservable.
	key := identity.Key("scope", identity.Random())
	marker := identity.Key("marker", identity.Random())
	cleanIndexedRows(t, first, []string{key})
	cleanIndexedRows(t, other, []string{key, marker})
	cutoff := time.Unix(1000, 0)
	if err := first.Apply(ctx, []identity.Change{
		{Kind: "put", Key: key, Data: []byte("selected"), Expires: cutoff.Add(-time.Second)},
	}); err != nil {
		t.Fatal(err)
	}
	if r, err := other.Get(ctx, key); err != nil || !r.Version.IsZero() {
		t.Fatalf("read crossed databases: %v", err)
	}
	absent := []identity.Change{{Kind: "check", Key: key}}
	if err := peer.Apply(ctx, absent); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("peer did not observe the selected database's write: %v", err)
	}
	if err := other.Apply(ctx, absent); err != nil {
		t.Fatalf("absence guard crossed databases: %v", err)
	}
	if err := other.Apply(ctx, []identity.Change{
		{Kind: "put", Key: key, Data: []byte("other"), Expires: cutoff.Add(time.Second)},
		{Kind: "put", Key: marker, Data: []byte("other only")},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		store *flashlightstore.Store
		data  string
		due   bool
	}{{peer, "selected", true}, {other, "other", false}} {
		r, err := tc.store.Get(ctx, key)
		if err != nil || r.Version.IsZero() || string(r.Data) != tc.data {
			t.Fatalf("wrong %s document: %v", tc.data, err)
		}
		keys, err := tc.store.Expired(ctx, cutoff, 10)
		if err != nil || slices.Contains(keys, key) != tc.due {
			t.Fatalf("wrong %s expiry index: %v", tc.data, err)
		}
	}
	// Force a continuation in the second database and check that the same
	// collection on the peer cannot continue it in the first database.
	keys, token, err := other.PageKeys(ctx, time.Time{}, "", 1)
	if err != nil || token == "" {
		t.Fatalf("expected a list continuation: %v", err)
	}
	for next := token; next != ""; {
		page, continuation, err := other.PageKeys(ctx, time.Time{}, next, 10)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, page...)
		next = continuation
	}
	if !slices.Contains(keys, key) || !slices.Contains(keys, marker) {
		t.Fatal("missing documents in the second database")
	}
	if _, _, err := peer.PageKeys(ctx, time.Time{}, token, 1); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("list continuation crossed databases: %v", err)
	}
}

func TestFlashlightSingleUseAcrossReplicas(t *testing.T) {
	first, second := openFlashlightPair(t)
	ctx := t.Context()
	grant := identity.Key("grant", identity.Random())
	account := identity.Key("account", identity.Random())
	cleanIndexedRows(t, first, []string{account})
	if err := first.Apply(ctx, []identity.Change{
		{Kind: "put", Key: grant, Data: []byte{0, 255}},
		{Kind: "put", Key: account, Data: []byte("active")},
	}); err != nil {
		t.Fatal(err)
	}
	record, err := second.Get(ctx, grant)
	if err != nil || record.Version.IsZero() || !bytes.Equal(record.Data, []byte{0, 255}) {
		t.Fatalf("peer read failed: %+v, %v", record, err)
	}
	owner, err := second.Get(ctx, account)
	if err != nil || !owner.Version.Equal(record.Version) {
		t.Fatalf("expected one commit timestamp for both documents: %v", err)
	}
	submitted := make(chan struct{})
	var outcomes [2]chan error
	var tokens, receipts [2]string
	for i, replica := range []*flashlightstore.Store{first, second} {
		tokens[i], receipts[i] = identity.Key("token", identity.Random()), identity.Key("receipt", identity.Random())
		outcomes[i] = make(chan error, 1)
		go func() {
			<-submitted
			outcomes[i] <- replica.Apply(ctx, []identity.Change{
				{Kind: "check", Key: account, Version: owner.Version},
				{Kind: "delete", Key: grant, Version: record.Version},
				{Kind: "put", Key: tokens[i], Data: []byte("issued")},
				{Kind: "put", Key: receipts[i], Data: []byte("confirmed")},
			})
		}()
	}
	close(submitted)
	results := [2]error{<-outcomes[0], <-outcomes[1]}
	wins := 0
	for i, err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, identity.ErrConflict) {
			t.Fatalf("exchange %d: %v", i, err)
		}
		for _, key := range []string{tokens[i], receipts[i]} {
			r, readErr := second.Get(ctx, key)
			if readErr != nil || r.Version.IsZero() != (err != nil) {
				t.Fatalf("partial commit on exchange %d: %v", i, readErr)
			}
		}
	}
	if r, err := first.Get(ctx, grant); wins != 1 || err != nil || !r.Version.IsZero() {
		t.Fatalf("wins=%d grant still live=%v read error=%v", wins, !r.Version.IsZero(), err)
	}
}

func TestFlashlightStaleAndAbsentGuards(t *testing.T) {
	first, second := openFlashlightPair(t)
	ctx := t.Context()
	key := identity.Key("profile", identity.Random())
	claim := []identity.Change{{Kind: "put", Key: key, Data: []byte("initial")}}
	absent := []identity.Change{{Kind: "check", Key: key}}
	if err := first.Apply(ctx, absent); err != nil {
		t.Fatal(err)
	}
	if err := second.Apply(ctx, claim); err != nil {
		t.Fatal(err)
	}
	for _, batch := range [][]identity.Change{absent, claim} {
		if err := first.Apply(ctx, batch); !errors.Is(err, identity.ErrConflict) {
			t.Fatalf("missing conflict for now occupied key: %v", err)
		}
	}
	old, err := first.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	remove := []identity.Change{{Kind: "delete", Key: key, Version: old.Version}}
	if err := second.Apply(ctx, remove); err != nil {
		t.Fatal(err)
	}
	if err := first.Apply(ctx, remove); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("version guard on a missing document: %v", err)
	}
	if err := second.Apply(ctx, claim); err != nil {
		t.Fatal(err)
	}
	if err := first.Apply(ctx, remove); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale delete after recreation: %v", err)
	}
	if current, err := first.Get(ctx, key); err != nil || !current.Version.After(old.Version) {
		t.Fatalf("version did not advance after recreation: %v", err)
	}
}

func TestFlashlightExpiryIndex(t *testing.T) {
	first, second := openFlashlightPair(t)
	ctx := t.Context()
	// Place these test records before any contemporary application records.
	cutoff := time.Unix(1_000_000, 0)
	deadline := cutoff.Add(-time.Nanosecond)
	prefix := identity.Random()
	keys := make([]string, 145)
	for i := range keys {
		keys[i] = fmt.Sprintf("cleanup-%s-%03d", prefix, i)
	}
	cleanIndexedRows(t, first, append(keys, "boundary-"+prefix))
	for chunk := range slices.Chunk(keys, 20) {
		var batch []identity.Change
		for _, key := range chunk {
			batch = append(batch, identity.Change{Kind: "put", Key: key, Data: []byte("due"), Expires: deadline})
		}
		if err := first.Apply(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.Apply(ctx, []identity.Change{
		{Kind: "put", Key: "permanent-" + prefix, Data: []byte("keep")},
		{Kind: "put", Key: "boundary-" + prefix, Data: []byte("equal"), Expires: cutoff},
	}); err != nil {
		t.Fatal(err)
	}
	page, token, err := first.DuePage(ctx, cutoff, "", 100)
	if err != nil || token == "" || !slices.Equal(page, keys[:100]) {
		t.Fatalf("due page of %d: %v", len(page), err)
	}
	if _, _, err := second.DuePage(ctx, cutoff.Add(time.Second), token, 100); !errors.Is(err, identity.ErrContinuation) {
		t.Fatalf("unscoped continuation: %v", err)
	}
	rest, next, err := second.DuePage(ctx, cutoff, token, 100)
	if err != nil || next != "" || !slices.Equal(rest, keys[100:]) {
		t.Fatalf("continuation %d: %v", len(rest), err)
	}
	got, err := second.Expired(ctx, cutoff, 150)
	if err != nil || !slices.Equal(got, keys) {
		t.Fatalf("exclusive cutoff with multiple pages returned %d results: %v", len(got), err)
	}
	old, err := second.Get(ctx, keys[0])
	if err != nil || !old.Expires.Equal(deadline) {
		t.Fatalf("loss of timestamp precision: %v %v", old.Expires, err)
	}
	if err := first.Apply(ctx, []identity.Change{{Kind: "put", Key: keys[0], Version: old.Version,
		Data: []byte("extended"), Expires: cutoff.Add(time.Hour)}}); err != nil {
		t.Fatal(err)
	}
	if err := second.Apply(ctx, []identity.Change{{Kind: "delete", Key: keys[0], Version: old.Version}}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("stale sweep candidate: %v", err)
	}
}

func TestFlashlightAuditOrder(t *testing.T) {
	first, second := openFlashlightPair(t)
	ctx := t.Context()
	cutoff := time.Date(9000, 1, 1, 0, 0, 0, 0, time.UTC)
	prefix := identity.Random()
	older, newer := "audit-old-"+prefix, "audit-new-"+prefix
	cleanIndexedRows(t, first, []string{older, newer, "audit-expired-" + prefix, "other-" + prefix})
	if err := first.Apply(ctx, []identity.Change{
		{Kind: "put", Key: older, Data: []byte("old"), Expires: cutoff.Add(time.Nanosecond)},
		{Kind: "put", Key: newer, Data: []byte("new"), Expires: cutoff.Add(time.Hour)},
		{Kind: "put", Key: "audit-expired-" + prefix, Expires: cutoff},
		{Kind: "put", Key: "other-" + prefix, Expires: cutoff.Add(2 * time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := second.AuditKeys(ctx, cutoff, 3)
	if err != nil || !slices.Equal(got, []string{newer, older}) {
		t.Fatalf("unexpected audit keys %v: %v", got, err)
	}
}

func TestFlashlightExpandedBatchRejectedAtomically(t *testing.T) {
	first, second := openFlashlightPair(t)
	// The RPC fits under 4 MiB. Synchronous covering rows push the expanded
	// Hitch request over 4 MiB, so no part may be committed.
	data := make([]byte, 128<<10)
	changes := make([]identity.Change, 16)
	for i := range changes {
		changes[i] = identity.Change{Kind: "put", Key: identity.Key("large", identity.Random()),
			Data: data, Expires: time.Now().Add(time.Hour)}
	}
	if err := first.Apply(t.Context(), changes); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("expanded batch returned %v", err)
	}
	for _, c := range changes {
		if r, err := second.Get(t.Context(), c.Key); err != nil || !r.Version.IsZero() {
			t.Fatalf("partial publication of oversized batch: %v", err)
		}
	}
}

func TestFlashlightInventoryPages(t *testing.T) {
	first, second := openFlashlightPair(t)
	ctx := t.Context()
	cutoff := time.Date(9010, 1, 1, 0, 0, 0, 0, time.UTC)
	account := identity.Key("account", identity.Random())
	a, b := identity.Key("audit", identity.Random()), identity.Key("audit", identity.Random())
	cleanIndexedRows(t, first, []string{account, a, b})
	store, err := identity.SealStore(first, bytes.Repeat([]byte{42}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Apply(ctx, []identity.Change{
		{Key: account, Kind: "put", Data: []byte("private@example.test")},
		{Key: a, Kind: "put", Data: []byte("first"), Expires: cutoff.Add(time.Minute)},
		{Key: b, Kind: "put", Data: []byte("second"), Expires: cutoff.Add(time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	// Refresh on the other server. The server must honor an explicitly
	// empty mask so the discovery reader never receives payload fields.
	var token string
	for {
		keys, next, err := second.PageKeys(ctx, time.Time{}, token, 5)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(keys, account) {
			break
		}
		if next == "" || next == token {
			t.Fatal("missing account candidate")
		}
		token = next
	}
	keys, next, err := second.PageKeys(ctx, cutoff, "", 1)
	if err != nil || !slices.Equal(keys, []string{b}) || next == "" {
		t.Fatalf("unexpected first audit page: %v", err)
	}
	keys, _, err = first.PageKeys(ctx, cutoff, next, 1)
	if err != nil || !slices.Equal(keys, []string{a}) {
		t.Fatalf("unexpected second audit page: %v", err)
	}
}
