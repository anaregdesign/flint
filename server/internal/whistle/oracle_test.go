package whistle

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Compare the production cutoff on a confirmed miss. TestPublishLookup
// separately verifies that neither an ID hit nor a conflict grants a retry.
func TestResendOracle(t *testing.T) {
	path := os.Getenv("FLINT_COMMAND_ORACLE")
	if path == "" {
		t.Skip("use scripts/check-commands.sh to generate the Lean traces")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows := bufio.NewScanner(f)
	n := 0
	for rows.Scan() {
		if !strings.HasPrefix(rows.Text(), "resend ") {
			continue
		}
		var first, now int64
		var expected bool
		if _, err := fmt.Sscanf(rows.Text(), "resend %d %d %t", &first, &now, &expected); err != nil {
			t.Fatal(err)
		}
		if resend(time.Unix(first, 0), time.Unix(now, 0)) != expected {
			t.Fatal(rows.Text())
		}
		n++
	}
	if n != 32 || rows.Err() != nil {
		t.Fatal(n, rows.Err())
	}
}
