package identity_test

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func TestCommandOracle(t *testing.T) {
	path := os.Getenv("FLINT_COMMAND_ORACLE")
	if path == "" {
		t.Skip("use scripts/check-commands.sh to generate the Lean traces")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	input := bufio.NewScanner(file)
	n := 0
	for input.Scan() {
		if !strings.HasPrefix(input.Text(), "push ") {
			continue
		}
		n++
		var now, applied int
		var live, rejected, ack, again bool
		var attempt uint32
		var progress uint64
		if _, err := fmt.Sscanf(input.Text(), "push %d %t %d %d %d %t %t %t", &now, &live, &attempt, &progress, &applied, &rejected, &ack, &again); err != nil {
			t.Fatal(err)
		}
		f := newLifecycle(t)
		c := f.commandWithEffects()
		c.Deadline = f.now.Add(10 * time.Second)
		x := identity.Change{Kind: "put", Key: "account-change", Data: []byte("true")}
		if !live {
			x.Version = f.now
		}
		c.Changes = append(c.Changes, x)
		f.now = f.now.Add(time.Duration(now) * time.Second)
		d := effectDelivery(attempt, progress)
		for _, want := range []bool{ack, again} {
			replica := *f.s
			_, ok, err := replica.RunCommand(f.ctx, c, d, nil)
			var op identity.Operation
			found, readErr := replica.Begin(f.ctx).Get(c.ID, &op)
			if ok != want || ok != (err == nil) || readErr != nil || op.Rejected != rejected || found != (rejected || applied == 1) || f.exists(x.Key) != (applied == 1) {
				t.Fatalf("mismatch %s ack=%t err=%v op=%s", input.Text(), ok, err, op.Status())
			}
		}
	}
	if input.Err() != nil || n != 96 {
		t.Fatal(n, input.Err())
	}
}
