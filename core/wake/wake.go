// Package wake provides a one-slot hint for a single background consumer.
// Durable work always lives in the Outbox, never in this slot.
package wake

import "context"

type Signal struct{ slot chan struct{} }

func New() *Signal { return &Signal{slot: make(chan struct{}, 1)} }

func (s *Signal) Offer() {
	select {
	case s.slot <- struct{}{}:
	default:
	}
}

// Commit runs on the request path. A nil signal disables this hook on
// replicas which do not originate requests, including the Worker itself.
func (s *Signal) Commit(confirmed, outbox bool) {
	if s != nil && confirmed && outbox {
		s.Offer()
	}
}

// Pending reports a snapshot, without consuming the hint.
func (s *Signal) Pending() bool { return len(s.slot) != 0 }

// Start launches the sole consumer. Its owner must call the returned stop
// function to cancel and join it. Offers remain safe during shutdown.
func (s *Signal) Start(parent context.Context, consume func(context.Context)) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.slot:
				if ctx.Err() != nil {
					return
				}
				consume(ctx)
			}
		}
	}()
	return func() { cancel(); <-done }
}
