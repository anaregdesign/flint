package identity_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// Start from an actual signup. A missing Publish reply can be followed
// by a lookup, a clock rollback or an early authenticated Push.
func claimFixture(t *testing.T, state string) (*lifecycle, identity.JobRef) {
	t.Helper()
	f := pendingMail(t)
	b := uncertainBroker(f)
	ref := pushRef(b.calls[0])
	ref.PublicationID = "7"
	if state == "pending" {
		return f, ref
	}
	f.now = f.now.Add(time.Second)
	b.find = func(identity.JobRef) (string, error) {
		switch state {
		case "lookup-only":
			f.now = f.now.Add(-2 * time.Second)
			return "", nil
		case "quarantined":
			return "", identity.ErrInvalid
		case "accepted", "claimed":
			return ref.PublicationID, nil
		default:
			t.Fatalf("unknown state %q", state)
			return "", nil
		}
	}
	_, err := f.s.Reconcile(f.ctx, b)
	if state == "lookup-only" {
		if !errors.Is(err, identity.ErrUnavailable) {
			t.Fatalf("expected rollback latch, got %v", err)
		}
		f.now = f.now.Add(2 * time.Second)
	} else {
		f.ok(err)
	}
	if b.lookup != 1 || len(b.calls) != 1 {
		t.Fatal("unexpected admission retry")
	}
	return f, ref
}

// Simulate loss of the completion write after an effect. The caller can
// observe the number of sends and the original claim in durable storage.
func (f *lifecycle) sendWithoutCompletion(ref identity.JobRef) bool {
	f.t.Helper()
	db := f.s.Store
	defer func() { f.s.Store = db }()
	sent := 0
	err := f.s.RunJob(f.ctx, ref, deliveryFunc(func(context.Context, identity.Message) error {
		sent++
		f.s.Store = &uncertain{Store: db, mode: "lost"}
		return nil
	}))
	if sent == 1 && errors.Is(err, identity.ErrUnknown) {
		return true
	}
	if sent == 0 && (errors.Is(err, identity.ErrInvalid) || errors.Is(err, identity.ErrUnavailable)) {
		return false
	}
	f.t.Fatalf("unexpected completion with %d sends and error %v", sent, err)
	return false
}

func TestClaimsOracle(t *testing.T) {
	file, err := os.Open("testdata/claims.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seen := map[string]bool{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var state, pid, wantState string
		var rank, ms, wantRank int
		var wantSend bool
		if _, err := fmt.Sscan(lines.Text(), &state, &pid, &rank, &ms, &wantSend, &wantState, &wantRank); err != nil {
			t.Fatal(err)
		}
		name := fmt.Sprintf("%s/%s/%d/%d", state, pid, rank, ms)
		if seen[name] {
			t.Fatal("duplicate", name)
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			f, ref := claimFixture(t, state)
			if state == "claimed" && !f.sendWithoutCompletion(ref) {
				t.Fatal("missing first claim")
			}
			f.now = f.now.Add(time.Duration(ms) * time.Millisecond)
			ref.PublicationID = pid
			if rank != 1 {
				ref.DeliveryID = identity.Random()
			}
			ref.Cycle = uint64((rank - 1) / 32)
			ref.Attempt = uint32((rank-1)%32 + 1)
			sent := f.sendWithoutCompletion(ref)
			j, _ := f.inspectJob(ref.Key)
			gotState := string(j.PublishState)
			if j.Publication != "" {
				gotState += "-" + j.Publication
			}
			gotRank := int(j.LastAttempt.Cycle)*32 + int(j.LastAttempt.Attempt)
			if sent != wantSend || gotState != wantState || gotRank != wantRank || (j.Claim != nil) != (wantRank > 0) || j.Step != ref.Step || !j.DueAt.Equal(ref.DueAt) {
				t.Fatalf("send=%t state=%s rank=%d, Lean expects %t %s %d", sent, gotState, gotRank, wantSend, wantState, wantRank)
			}
		})
	}
	if lines.Err() != nil || len(seen) != 32 {
		t.Fatalf("read %d claims: %v", len(seen), lines.Err())
	}
}
