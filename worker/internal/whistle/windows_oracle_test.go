package whistle

import (
	"bufio"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func TestWindowsOracle(t *testing.T) {
	file, err := os.Open("testdata/windows.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	c := client("")
	seen := map[[2]int64]bool{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var due, stop int64
		var want string
		if _, err := fmt.Sscan(lines.Text(), &due, &stop, &want); err != nil || seen[[2]int64{due, stop}] {
			t.Fatalf("invalid window vector %q", lines.Text())
		}
		seen[[2]int64{due, stop}] = true
		ref := job("purge")
		if stop != 0 {
			ref = job("mail")
			ref.Deadline = time.Unix(0, stop).UTC()
		}
		ref.DueAt = time.Unix(0, due).UTC()
		m, err := c.message(ref)
		got := "reject"
		if err == nil {
			parsed, current, err := c.parseJob(m)
			if err != nil || !current || parsed.Key != ref.Key || parsed.DueAt.UnixMilli() != m.NotBefore ||
				(stop == 0 && !parsed.Deadline.IsZero()) || (stop != 0 && parsed.Deadline.UnixMilli() != m.ExpiresAt) {
				t.Fatalf("failed to decode window %q", lines.Text())
			}
			got = fmt.Sprintf("%d/%d", m.NotBefore, m.ExpiresAt)
		} else if err != identity.ErrInvalid {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("due=%d deadline=%d got %s, Lean expects %s", due, stop, got, want)
		}
	}
	if lines.Err() != nil || len(seen) != 48 {
		t.Fatalf("read %d windows: %v", len(seen), lines.Err())
	}
}
