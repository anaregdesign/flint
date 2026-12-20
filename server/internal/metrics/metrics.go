// Package metrics exposes only bounded, aggregate process counters.
package metrics

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

type Counters struct {
	protocol                                         protocolCounters
	requests, success, failure, limited, auditFailed atomic.Uint64
}

func (c *Counters) Observe() { c.requests.Add(1) }
func (c *Counters) Login(ok bool) {
	if ok {
		c.success.Add(1)
	} else {
		c.failure.Add(1)
		c.protocol.failedLogin(time.Now())
	}
}
func (c *Counters) Limit()        { c.limited.Add(1) }
func (c *Counters) AuditFailure() { c.auditFailed.Add(1) }

type Snapshot struct {
	LoginSuccess  uint64 `json:"login_success"`
	LoginFailure  uint64 `json:"login_failure"`
	RateLimited   uint64 `json:"rate_limited"`
	AuditFailures uint64 `json:"audit_failures"`
}

func (c *Counters) Snapshot() Snapshot {
	return Snapshot{c.success.Load(), c.failure.Load(), c.limited.Load(), c.auditFailed.Load()}
}
func (c *Counters) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	report := func(name string, value uint64) {
		fmt.Fprintf(w, "# TYPE flint_%s_total counter\nflint_%s_total %d\n", name, name, value)
	}
	report("http_requests", c.requests.Load())
	report("login_success", c.success.Load())
	report("login_failure", c.failure.Load())
	report("rate_limited", c.limited.Load())
	report("audit_failure", c.auditFailed.Load())
	c.protocol.report(w)
}
