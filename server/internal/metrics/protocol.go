package metrics

import (
	"fmt"
	"io"
	"regexp"
	"sync"
	"time"
)

type sample struct {
	Count, Errors uint64
	Seconds       float64
}
type dimensions struct{ Client, Stage string }
type protocolCounters struct {
	mu                         sync.Mutex
	samples                    map[dimensions]sample
	failures                   int
	window                     time.Time
	spikes, delivered, retries uint64
}

var clientLabel = regexp.MustCompile("^[a-zA-Z0-9._~-]{1,128}$")

// Clients are resolved by the issuer before observations. Bound series even
// across registration churn. Do not use raw request parameters as labels.
func (c *Counters) Protocol(client, stage string, ok bool, elapsed time.Duration) {
	switch stage {
	case "authorize", "token", "userinfo", "introspect", "revoke":
	default:
		return
	}
	if !clientLabel.MatchString(client) {
		return
	}
	p := &c.protocol
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.samples == nil {
		p.samples = make(map[dimensions]sample)
	}
	k := dimensions{client, stage}
	v, exists := p.samples[k]
	if !exists && len(p.samples) >= 1024 {
		return
	}
	v.Count++
	if !ok {
		v.Errors++
	}
	v.Seconds += elapsed.Seconds()
	p.samples[k] = v
}
func (c *Counters) Event(ok bool) {
	p := &c.protocol
	p.mu.Lock()
	defer p.mu.Unlock()
	if ok {
		p.delivered++
	} else {
		p.retries++
	}
}
func (p *protocolCounters) failedLogin(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !now.Before(p.window) {
		p.window = now.Add(time.Minute)
		p.failures = 0
	}
	p.failures++
	if p.failures == 10 {
		p.spikes++
	}
}
func (p *protocolCounters) report(w io.Writer) {
	p.mu.Lock()
	data := make(map[dimensions]sample, len(p.samples))
	for k, v := range p.samples {
		data[k] = v
	}
	delivered, retries, spikes := p.delivered, p.retries, p.spikes
	p.mu.Unlock()
	fmt.Fprintf(w, "flint_login_failure_bursts_total %d\nflint_event_success_total %d\nflint_event_failure_total %d\n", spikes, delivered, retries)
	for k, v := range data {
		labels := fmt.Sprintf("{client_id=%q,stage=%q}", k.Client, k.Stage)
		fmt.Fprintf(w, "flint_protocol_requests_total%s %d\nflint_protocol_errors_total%s %d\nflint_protocol_seconds_sum%s %g\nflint_protocol_seconds_count%s %d\n", labels, v.Count, labels, v.Errors, labels, v.Seconds, labels, v.Count)
	}
}
