package identity

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

type Message struct {
	Account, History, Address, Purpose, Token string
	Deadline                                  time.Time
}
type Sender interface {
	Send(context.Context, Message) error
}

func (s *Service) enqueue(tx *Tx, account, address, purpose, token string, until time.Time) error {
	now := s.Now()
	if stop := now.Add(s.NotificationTTL); stop.Before(until) {
		until = stop
	}
	m := Message{account, s.History, address, purpose, token, until}
	return tx.Create(Key("mail", Random()), m, now)
}

// Sweep uses the expiry index for discovery only. Never retry a blind write.
// Concurrent workers race on the observed version, including delivery leases.
func (s *Service) Sweep(ctx context.Context, sender Sender) error {
	cutoff := s.Now().UTC()
	keys, err := s.Store.Expired(ctx, cutoff, 128)
	if err != nil {
		return err
	}
	var first error
	for _, k := range keys {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = s.sweepKey(ctx, sender, k, cutoff); err != nil && !errors.Is(err, ErrConflict) && first == nil {
			first = err
		}
	}
	return first
}
func (s *Service) sweepKey(ctx context.Context, sender Sender, k string, cutoff time.Time) error {
	tx := s.Begin(ctx)
	found, err := tx.Get(k, nil)
	if err != nil || !found {
		return err
	}
	r := tx.ops[k]
	if r.Expires.IsZero() || !r.Expires.Before(cutoff) {
		return nil
	}
	switch {
	case strings.HasPrefix(k, "mail-"):
		var m Message
		if _, err = tx.Get(k, &m); err != nil {
			return err
		}
		if m.History != s.History || !s.Now().Before(m.Deadline) {
			return s.discard(tx, k)
		}
		var a Account
		found, err = tx.Get(Key("account", m.Account), &a)
		if err != nil {
			return err
		}
		if !found || a.ID != m.Account || a.Status == "" {
			return s.discard(tx, k)
		}
		if m.Token != "" {
			var link grant
			exists, e := tx.Get(Key("link", m.Token), &link)
			if e != nil {
				return e
			}
			if !exists || link.Revision != a.Revision || link.Account != a.ID || link.Purpose != m.Purpose || link.History != s.History || !s.Now().Before(link.Expires) {
				return s.discard(tx, k)
			}
		}
		lease := Random()
		// A fresh nonce distinguishes the lease we held if a slow delivery races another worker.
		marked := struct {
			Message
			Lease string
		}{m, lease}
		if err = tx.Put(k, marked, s.Now().Add(s.RetryInterval)); err != nil {
			return err
		}
		tx.Before(m.Deadline)
		if err = tx.Commit(); err != nil {
			return err
		}
		if err = sender.Send(ctx, m); err != nil {
			return err
		}
		done := s.Begin(ctx)
		var got struct{ Lease string }
		found, err = done.Get(k, &got)
		if err != nil || !found || got.Lease != lease {
			return err
		}
		return s.discard(done, k)
	case strings.HasPrefix(k, "purge-"):
		return s.purge(tx, k)
	default:
		return s.discard(tx, k)
	}
}

// Cleanup is idempotent. The next sweep re-reads candidates after a lost
// response. Deleting a receipt must not create another receipt.
func (s *Service) discard(tx *Tx, key string) error {
	op := tx.ops[key]
	if op == nil || op.Version.IsZero() || op.Expires.IsZero() {
		return ErrInvalid
	}
	changes := []Change{{Key: key, Version: op.Version, Kind: "delete"}}
	if !s.bound.IsZero() {
		changes = append(changes, Change{Key: "deployment", Version: s.bound, Kind: "check"})
	}
	return s.Store.Apply(tx.ctx, changes)
}

type purgeJob struct{ Account, Cursor string }

func (s *Service) purge(tx *Tx, key string) error {
	var job purgeJob
	if _, err := tx.Get(key, &job); err != nil {
		return err
	}
	if s.ClientIDs == nil {
		return ErrUnavailable
	}
	ids := append([]string(nil), s.ClientIDs()...)
	sort.Strings(ids)
	n := 0
	for _, id := range ids {
		if id <= job.Cursor {
			continue
		}
		if n == 20 {
			if err := tx.Put(key, job, s.Now()); err != nil {
				return err
			}
			return tx.Commit()
		}
		k := Key("consent", job.Account, id)
		ok, err := tx.Get(k, nil)
		if err != nil {
			return err
		}
		if ok {
			if err = tx.Delete(k); err != nil {
				return err
			}
		}
		job.Cursor = id
		n++
	}
	if err := tx.Delete(key); err != nil {
		return err
	}
	return tx.Commit()
}
