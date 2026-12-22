package identity

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
)

// Command is an immutable decision prepared against exact document versions.
// Only the authenticated Worker can submit it. Effects are instructions,
// never documents to be inserted or discovered by a second publisher.
type Command struct {
	ID, History, Issuer string
	Issued, Deadline    time.Time
	Changes, Effects    []Change
	Charges             []Charge
}

// Charge carries the fixed policy and opaque bucket key, not a stale count.
type Charge struct {
	Key              string
	Limit            int
	Window, Cooldown time.Duration
}

type CommandPublisher interface {
	PublishCommand(context.Context, Command) (string, error)
}

type CommandDelivery struct {
	PublicationID, DeliveryID string
	DeliveryPosition
	Progress uint64
}

// Operation is part of the business Apply. Retain it across every redrive.
type Operation struct {
	Digest, Publication          string
	Applied, Completed, Rejected bool
	Effects                      EffectProgress
}

func (op Operation) Status() string {
	switch {
	case op.Rejected && !op.Applied && !op.Completed:
		return "rejected"
	case op.Applied && !op.Rejected:
		if op.Completed {
			return "completed"
		}
		return "applied"
	}
	return "unknown"
}

func (c Command) digest() string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return Digest(b)
}

// Use one of the four independently authorized subscriptions even when
// a command contains several different effects. Never split a publication.
func (c Command) Route() string {
	lane := "events"
	for _, x := range c.Effects {
		switch jobKind(x.Key) {
		case "purge", "termspurge":
			return "purge"
		case "mail":
			var m queuedMessage
			if json.Unmarshal(x.Data, &m) != nil {
				return ""
			}
			if m.Token != "" {
				lane = "mail.auth"
			} else if lane != "mail.auth" {
				lane = "mail.notification"
			}
		}
	}
	if lane == "events" && len(c.Charges) > 1 && len(c.Effects) == 0 {
		return "mail.auth"
	}
	return lane
}

func (q Charge) take(tx *Tx, now time.Time) error {
	if !strings.HasPrefix(q.Key, "rate-") || q.Limit < 1 || q.Window <= 0 || q.Cooldown < 0 {
		return ErrInvalid
	}
	var w sendWindow
	if _, err := tx.Get(q.Key, &w); err != nil {
		return err
	}
	if !w.take(now, q.Limit, q.Window) {
		return ErrLimited
	}
	w.Next = now.Add(q.Cooldown)
	until := w.End
	if until.Before(w.Next) {
		until = w.Next
	}
	return tx.Put(q.Key, w, until)
}

func (c Command) validate(s *Service) error {
	if !strings.HasPrefix(c.ID, "operation-") || len(c.ID) != len(Key("operation", "")) ||
		c.History == "" || c.History != s.History || c.Issuer != s.Issuer || s.bound.IsZero() || s.initializing ||
		c.Issued.IsZero() || !c.Issued.Before(c.Deadline) || c.Deadline.Sub(c.Issued) > 24*time.Hour ||
		len(c.Changes)+len(c.Charges) > 30 || len(c.Effects) > 32 || len(c.Charges) > 3 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, x := range c.Changes {
		if x.Key == "" || seen[x.Key] || strings.HasPrefix(x.Key, "operation-") || jobKind(x.Key) != "" {
			return ErrInvalid
		}
		seen[x.Key] = true
		if x.Key == "deployment" && (x.Kind != "check" || !x.Version.Equal(s.bound)) {
			return ErrUnavailable
		}
		switch x.Kind {
		case "check":
			if len(x.Data) != 0 {
				return ErrInvalid
			}
		case "delete":
			if x.Version.IsZero() {
				return ErrInvalid
			}
		case "put":
			if len(x.Data) == 0 {
				return ErrInvalid
			}
		default:
			return ErrInvalid
		}
	}
	if !seen["deployment"] {
		return ErrInvalid
	}
	for _, q := range c.Charges {
		if seen[q.Key] || !strings.HasPrefix(q.Key, "rate-") || q.Limit <= 0 || q.Window <= 0 || q.Cooldown < 0 {
			return ErrInvalid
		}
		seen[q.Key] = true
	}
	for _, e := range c.Effects {
		if seen[e.Key] || e.Kind != "put" || !e.Version.IsZero() || jobKind(e.Key) == "" {
			return ErrInvalid
		}
		seen[e.Key] = true
	}
	_, err := expandEffects(c.Effects, s.History)
	return err
}

// RunCommand is called only by an authenticated Push. A failed reply may
// follow a successful commit. Check the exact operation before any retry.
func (s *Service) RunCommand(ctx context.Context, c Command, d CommandDelivery, sender Sender) (uint64, bool, error) {
	if !publicationID.MatchString(d.PublicationID) || d.DeliveryID == "" || d.Attempt == 0 || d.Attempt > 65567 {
		return 0, false, ErrInvalid
	}
	if err := c.validate(s); err != nil {
		return 0, false, err
	}
	digest := c.digest()
	if digest == "" {
		return 0, false, ErrInvalid
	}
	for range 8 {
		tx := s.Begin(ctx)
		var op Operation
		found, err := tx.Get(c.ID, &op)
		if err != nil {
			return 0, false, err
		}
		if found {
			if !tx.ops[c.ID].Expires.IsZero() || op.Digest != digest || op.Publication != d.PublicationID || !op.Applied || op.Rejected || d.Progress > op.Effects.Checkpoint {
				return 0, false, ErrUnavailable
			}
			if op.Completed && len(c.Effects) == 0 {
				if op.Effects.Checkpoint != 0 {
					return 0, false, ErrUnavailable
				}
				if err := tx.Commit(); err != nil {
					return 0, false, err
				}
				return op.Effects.Checkpoint, true, nil
			}
			return s.runEffects(ctx, c.ID, op, c.Effects, d, sender)
		}
		if d.Progress != 0 {
			return 0, false, ErrUnavailable
		}
		now := s.Now().UTC()
		if now.Before(c.Issued) {
			return 0, false, ErrUnavailable
		}
		op = Operation{Digest: digest, Publication: d.PublicationID}
		reject := !now.Before(c.Deadline)
		// Recheck every authorization dependency at the Worker. The same
		// revisions are also guards in the atomic Apply, including absence.
		for _, x := range c.Changes {
			if reject {
				break
			}
			if _, err := tx.Get(x.Key, nil); err != nil {
				return 0, false, err
			}
			if !tx.ops[x.Key].Version.Equal(x.Version) {
				reject = true
				break
			}
		}
		if !reject {
			for _, q := range c.Charges {
				if err := q.take(tx, now); err != nil {
					if !errors.Is(err, ErrLimited) {
						return 0, false, err
					}
					reject = true
					break
				}
			}
		}
		if reject {
			// A refusal must not apply partially assembled changes or charges.
			tx = s.Begin(ctx)
			op.Rejected = true
		} else {
			for _, x := range c.Changes {
				tx.ops[x.Key] = &x
			}
			tx.Before(c.Deadline)
			op.Applied = true
			op.Completed = len(c.Effects) == 0
		}
		if err := tx.Create(c.ID, op, time.Time{}); err != nil {
			return 0, false, err
		}
		err = tx.Commit()
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return 0, false, err
		}
		if op.Rejected {
			return 0, false, ErrConflict
		}
		if op.Completed {
			return 0, true, nil
		}
		return s.runEffects(ctx, c.ID, op, c.Effects, d, sender)
	}
	return 0, false, ErrConflict
}

func (t *Tx) command(r *Request) (Command, error) {
	now := t.s.Now().UTC()
	end := now.Add(24 * time.Hour)
	if !t.deadline.IsZero() && t.deadline.Before(end) {
		end = t.deadline.UTC()
	}
	c := Command{ID: r.ID, History: t.s.History, Issuer: t.s.Issuer, Issued: now, Deadline: end, Charges: r.charges}
	for _, op := range t.ops {
		x := *op
		if x.Kind == "check" {
			x.Data = nil
			x.Expires = time.Time{}
		}
		if jobKind(x.Key) != "" {
			c.Effects = append(c.Effects, x)
		} else {
			c.Changes = append(c.Changes, x)
		}
	}
	for _, xs := range [][]Change{c.Effects, c.Changes} {
		sort.Slice(xs, func(i, j int) bool { return xs[i].Key < xs[j].Key })
	}
	return c, c.validate(t.s)
}
