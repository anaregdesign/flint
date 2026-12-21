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

// Each row is an independent two-attempt trace from formal/JobsOracle.lean.
// Persist a claim, then simulate a lost completion by failing only the
// storage boundary after the sender ran. Read the durable state afresh.
func TestJobsOracle(t *testing.T) {
	file, err := os.Open("testdata/jobs.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	seen := map[string]bool{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var first, second, wantFirst, wantSecond string
		var delta, rank int
		if n, err := fmt.Sscan(lines.Text(), &first, &delta, &rank, &second, &wantFirst, &wantSecond); err != nil || n != 6 {
			t.Fatalf("invalid oracle row %q", lines.Text())
		}
		name := fmt.Sprintf("%s/%d/%d/%s", first, delta, rank, second)
		if seen[name] {
			t.Fatal("duplicate", name)
		}
		seen[name] = true
		t.Run(name, func(t *testing.T) {
			f := newLifecycle(t)
			f.s.NotificationTTL = time.Minute
			ref := f.pendingMail()
			run := func(result, want string) {
				t.Helper()
				sent := 0
				db := f.s.Store
				err := f.s.RunJob(f.ctx, ref, deliveryFunc(func(context.Context, identity.Message) error {
					sent++
					switch result {
					case "ok":
						return nil
					case "rejected":
						return identity.ErrRejectedDelivery
					case "temporary":
						return errors.New("temporary")
					case "lost":
						f.s.Store = &uncertain{Store: db, mode: "lost"}
						return nil
					default:
						t.Fatalf("unknown sender result %q", result)
						return nil
					}
				}))
				f.s.Store = db
				status := "ack"
				if errors.Is(err, identity.ErrUnavailable) || errors.Is(err, identity.ErrUnknown) {
					status = "retry"
				} else if err != nil {
					t.Fatal(err)
				}
				var job identity.Job
				exists, err := f.s.Begin(f.ctx).Get(ref.Key, &job)
				f.ok(err)
				state := "closed"
				if exists {
					if job.Step != 0 || job.Publication != ref.PublicationID || !job.DueAt.Equal(ref.DueAt) || job.PublishState != identity.PublishAccepted {
						t.Fatal("delivery changed publication")
					}
					state = "open"
					if job.Claim != nil {
						state = "claimed"
					}
				}
				if got := fmt.Sprintf("%s/%d/%s", status, sent, state); got != want {
					t.Fatalf("got %s, Lean expects %s", got, want)
				}
			}
			run(first, wantFirst)
			f.now = f.now.Add(time.Duration(delta) * time.Millisecond)
			if rank != 1 {
				ref.DeliveryID = identity.Random()
			}
			ref.Cycle = uint64((rank - 1) / 32)
			ref.Attempt = uint32((rank-1)%32 + 1)
			run(second, wantSecond)
		})
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 528 {
		t.Fatalf("got %d traces, want 528", len(seen))
	}
}
