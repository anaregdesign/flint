package flashlightstore

import (
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// Reclamation never uses expiry_ms. It is a lossy query projection.
// Full Put removes TTL on activation or reopening of a case.
func disposal(x identity.Change) (time.Time, bool) {
	if x.Kind != "put" || x.Expires.IsZero() {
		return time.Time{}, false
	}
	for _, family := range []string{"account", "case", "assertion", "challenge", "external-flow", "flow", "grant", "link", "proof", "recovery-window", "code", "end", "ended", "family", "refresh", "session", "spent", "token", "audit", "rate", "receipt"} {
		if len(x.Key) != len(family)+44 || !strings.HasPrefix(x.Key, family+"-") {
			continue
		}
		deadline := x.Expires.UTC().Truncate(time.Microsecond)
		if deadline.Before(x.Expires) {
			deadline = deadline.Add(time.Microsecond)
		}
		return deadline, deadline.Year() >= 1 && deadline.Year() <= 9999
	}
	return time.Time{}, false
}
