package flashlightstore

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

func TestDisposalOracle(t *testing.T) {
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
		if !strings.HasPrefix(input.Text(), "ttl ") {
			continue
		}
		n++
		var family string
		var ns, want int64
		if _, err := fmt.Sscanf(input.Text(), "ttl %s %d %d", &family, &ns, &want); err != nil {
			t.Fatal(err)
		}
		c := identity.Change{Kind: "put", Key: identity.Key(family, "test"), Expires: time.Unix(0, ns)}
		got, ok := disposal(c)
		if ok != (want != 0) || ok && (got.UnixMicro() != want || got.Before(c.Expires)) {
			t.Fatal(input.Text(), ok, got)
		}
		if _, err := operation(c); err != nil {
			t.Fatal(input.Text(), err)
		}
	}
	if input.Err() != nil || n != 175 {
		t.Fatal(n, input.Err())
	}
}

func TestDisposalReactivationAndOverflow(t *testing.T) {
	c := identity.Change{Kind: "put", Key: identity.Key("account", "test")}
	for _, d := range []time.Time{{}, time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)} {
		c.Expires = d
		if _, ok := disposal(c); ok {
			t.Fatal("unsafe disposal")
		}
	}
}
