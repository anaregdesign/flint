// Package metrics exposes only bounded, aggregate process counters.
package metrics

import (
	"fmt"
	"net/http"
	"sync/atomic"
)

type Counters struct{ requests atomic.Uint64 }

func (c *Counters) Observe() { c.requests.Add(1) }
func (c *Counters) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE flint_http_requests_total counter\nflint_http_requests_total %d\n", c.requests.Load())
}
