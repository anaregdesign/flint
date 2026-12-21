package identity

import (
	"bufio"
	"errors"
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

func TestAdvanceStepOverflow(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	job := Job{JobHistory: "current", Step: math.MaxUint64 - 1, DueAt: now}
	if err := job.advanceStep(now.Add(time.Second)); err != nil || job.Step != math.MaxUint64 {
		t.Fatal("last representable step rejected", err, job)
	}
	job.FirstPublish, job.PublishState, job.Publication = job.DueAt, PublishAccepted, "last"
	before := job
	if err := job.advanceStep(now.Add(2 * time.Second)); !errors.Is(err, ErrInvalid) || job != before {
		t.Fatal("overflow changed the final publication", err, job)
	}
}

// Regenerate with formal/OutboxOracle.lean. The adapter parses inputs and
// compares the actual decision used immediately before publication.
func TestOutboxOracle(t *testing.T) {
	f, err := os.Open("testdata/outbox.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	states := map[string]PublishState{
		"pending": PublishPending, "lookup-only": PublishLookupOnly,
		"accepted": PublishAccepted, "quarantined": PublishQuarantined,
	}
	evidence := map[string]admissionEvidence{
		"fresh": firstSend, "unknown": needLookup, "missing": confirmedMissing,
	}
	scanner := bufio.NewScanner(f)
	rows := 0
	for scanner.Scan() {
		var state, proof, want string
		var first, now int64
		if _, err := fmt.Sscan(scanner.Text(), &state, &first, &now, &proof, &want); err != nil {
			t.Fatal(err)
		}
		s, known := states[state]
		e, valid := evidence[proof]
		if !known || !valid {
			t.Fatalf("unexpected vector %q", scanner.Text())
		}
		got := admissionPlan(s, time.Unix(0, first), time.Unix(0, now), e)
		if string(got) != want {
			t.Errorf("vector %q produced %s", scanner.Text(), got)
		}
		rows++
	}
	if scanner.Err() != nil || rows != 120 {
		t.Fatalf("read %d vectors: %v", rows, scanner.Err())
	}
}
