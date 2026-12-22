package identity

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"
)

// Request tracks one incoming request, never a replica-wide session.
// No value in it is needed after the HTTP response.
type Request struct {
	ID, Key, Receipt   string
	Status             string
	charges            []Charge
	published, written bool
}
type requestKey struct{}

func (s *Service) WithRequest(ctx context.Context, actor, id string) (context.Context, *Request) {
	if id == "" {
		id = Random()
	}
	r := &Request{Key: id, ID: Key("operation", s.Issuer, s.History, actor, id)}
	return context.WithValue(ctx, requestKey{}, r), r
}
func request(ctx context.Context) *Request { r, _ := ctx.Value(requestKey{}).(*Request); return r }

// Account for malformed or denied requests that never reached a transaction.
// Once Publish has been attempted even a lost response forbids local writes.
func (s *Service) FinishRequest(ctx context.Context) error {
	r := request(ctx)
	if r == nil || r.published || r.written || len(r.charges) == 0 {
		return nil
	}
	return s.Begin(ctx).Commit()
}

var ErrAccepted = errors.New("command accepted")

func (t *Tx) route() (bool, error) {
	r := request(t.ctx)
	if r == nil {
		if (t.s.CommandMode || t.s.Commands != nil) && t.queued {
			return true, ErrUnavailable
		}
		return false, nil
	}
	if r.published {
		for _, x := range t.ops {
			if x.Kind != "check" {
				return true, ErrUnavailable
			}
		}
		return false, nil
	}
	if t.queued {
		if r.written || t.s.Commands == nil || t.s.initializing {
			return true, ErrUnavailable
		}
		c, err := t.command(r)
		if err != nil {
			return true, err
		}
		if prior, err := t.s.Store.Get(t.ctx, c.ID); err != nil || !prior.Version.IsZero() {
			if err != nil {
				return true, err
			}
			return true, ErrConflict
		}
		r.published = true
		r.Status = "unknown"
		publication, err := t.s.Commands.PublishCommand(t.ctx, c)
		if err != nil {
			return true, err
		}
		if !publicationID.MatchString(publication) {
			return true, ErrUnknown
		}
		r.Status = "accepted"
		r.Receipt = Key("result", c.digest(), publication)
		if t.anonymous {
			return true, ErrAccepted
		}
		return true, t.awaitApply(r, c, publication)
	}
	if !r.written {
		for _, q := range r.charges {
			if err := q.take(t, t.s.Now().UTC()); err != nil {
				return true, err
			}
		}
	}
	for _, x := range t.ops {
		if x.Kind != "check" {
			r.written = true
			break
		}
	}
	return false, nil
}

// Only the original synchronous HTTP response can release a one-time value.
// Bounded reads exist only inside this request. No watcher runs when idle.
func (t *Tx) awaitApply(r *Request, c Command, publication string) error {
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
	defer cancel()
	digest := c.digest()
	for delay := 20 * time.Millisecond; ; delay = min(delay*2, 400*time.Millisecond) {
		tx := t.s.Begin(ctx)
		var op Operation
		found, err := tx.Get(c.ID, &op)
		if err != nil {
			return ErrUnknown
		}
		if found {
			if digest == "" || op.Digest != digest || op.Publication != publication {
				r.Status = "unknown"
				return ErrUnknown
			}
			r.Status = op.Status()
			if op.Rejected {
				return ErrConflict
			}
			if !op.Applied || !t.s.Now().Before(c.Deadline) {
				return ErrLate
			}
			if t.disclosureSession != "" {
				if err := tx.checkDisclosure(c, t.disclosureSession); err != nil {
					return err
				}
			}
			tx.Before(c.Deadline)
			if err := tx.CheckOnly(); errors.Is(err, ErrConflict) && ctx.Err() == nil {
				// A Worker may advance progress between reading Applied and checking its version.
				continue
			} else if err != nil {
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ErrAccepted
		case <-time.After(delay):
		}
	}
}

// The digest binds this request's session identifier and recovery code
// commitments. Check their current records and authority before disclosure.
func (tx *Tx) checkDisclosure(c Command, raw string) error {
	for _, x := range c.Changes {
		if x.Kind != "put" || (!strings.HasPrefix(x.Key, "account-") && x.Key != Key("session", raw)) {
			continue
		}
		if found, err := tx.Get(x.Key, nil); err != nil || !found || !bytes.Equal(tx.ops[x.Key].Data, x.Data) {
			return ErrLate
		}
	}
	_, _, err := tx.s.Session(tx, raw)
	return err
}

// CheckOnly validates a read without refreshing the browser's idle session.
// This is deliberately separate from a business commit.
func (t *Tx) CheckOnly() error {
	for _, x := range t.ops {
		x.Kind = "check"
	}
	return t.Commit()
}

// Published reports whether the request crossed the broker boundary,
// including an ambiguous result. A failure audit cannot follow that point.
func Published(ctx context.Context) bool {
	r := request(ctx)
	return r != nil && r.published
}
