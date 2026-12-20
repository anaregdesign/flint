package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
)

type Message struct {
	Account, History, Address, Purpose, Token string
	Deadline                                  time.Time
	Language, DisplayName, From               string
	Transport                                 *SMTPTransport `json:"-"`
}
type queuedMessage struct {
	Message
	Attempts int
	Failed   bool
	Lease    string
}
type Sender interface {
	Send(context.Context, Message) error
}

func (s *Service) enqueue(tx *Tx, account, address, purpose, token string, until time.Time) error {
	now := s.Now()
	if stop := now.Add(s.NotificationTTL); stop.Before(until) {
		until = stop
	}
	appearance, err := s.Appearance(tx)
	if err != nil {
		return err
	}
	r, err := s.smtpRecord(tx)
	if err != nil {
		return err
	}
	settings := s.smtpFields(r)
	name := settings.DisplayName
	if name == "" {
		name = appearance.DisplayName
	}
	m := Message{From: settings.From, Account: account, History: s.History, Address: address, Purpose: purpose, Token: token, Deadline: until, Language: Language(tx.ctx), DisplayName: name}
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
	case strings.HasPrefix(k, "event-"):
		return s.dispatch(ctx, tx, k)
	case strings.HasPrefix(k, "mail-"):
		var m queuedMessage
		if _, err = tx.Get(k, &m); err != nil {
			return err
		}
		eligible, err := s.deliverable(tx, m.Message)
		if err != nil {
			return err
		}
		if !eligible {
			return s.discard(tx, k)
		}
		transport, err := s.smtpTransport(tx)
		if err != nil {
			return err
		}
		if m.Attempts < math.MaxInt {
			m.Attempts++
		}
		m.Lease, m.Failed = Random(), false
		if err = tx.Put(k, m, s.Now().Add(s.RetryInterval)); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		m.Transport = &transport
		sendErr := sender.Send(ctx, m.Message)
		if s.OnDelivery != nil {
			s.OnDelivery(sendErr == nil)
		}
		// A slow sender must never overwrite a newer lease or its result.
		done := s.Begin(ctx)
		var got queuedMessage
		found, err = done.Get(k, &got)
		if err != nil || !found || got.Lease != m.Lease {
			return errors.Join(sendErr, err)
		}
		if sendErr == nil {
			return s.discard(done, k)
		}
		got.Lease, got.Failed = "", true
		if err := done.Put(k, got, done.ops[k].Expires); err != nil {
			return err
		}
		return errors.Join(sendErr, done.Commit())
	case strings.HasPrefix(k, "termspurge-"):
		return tx.purgeDecisions(k)
	case strings.HasPrefix(k, "purge-"):
		return s.purge(tx, k)
	default:
		return s.discard(tx, k)
	}
}

func (s *Service) deliverable(tx *Tx, m Message) (bool, error) {
	if m.History != s.History || !s.Now().Before(m.Deadline) {
		return false, nil
	}
	tx.Before(m.Deadline)
	var a Account
	found, err := tx.Get(Key("account", m.Account), &a)
	if err != nil || !found || a.ID != m.Account || a.Status == "" {
		return false, err
	}
	if m.Token == "" {
		switch m.Purpose {
		case "login":
			return a.Status == "active" && a.Email == m.Address && a.Email != "", nil
		case "changed": // Specifically intended for the previous address.
			return true, nil
		case "replaced", "key-added", "key-removed", "recovery-locked", "recovery-unlocked", "offline-codes", "external-linked", "external-unlinked":
			return a.Email == m.Address && a.Email != "", nil
		}
		return false, nil
	}
	var link grant
	found, err = tx.Get(Key("link", m.Token), &link)
	if err != nil || !found || link.Revision != a.Revision || link.Account != a.ID ||
		link.Purpose != m.Purpose || link.History != s.History || !s.Now().Before(link.Expires) {
		return false, err
	}
	tx.Before(link.Expires)
	switch m.Purpose {
	case "signup":
		return a.Status == "pending" && m.Address == a.Email && (!s.InvitationOnly || link.Invited), nil
	case "recovery":
		return a.Status == "active" && a.recoveryPurpose() == "recovery" && m.Address == a.Email, nil
	case "email":
		return a.Status == "active" && m.Address == link.Address, nil
	default:
		return false, nil
	}
}

// RetryMail only reschedules a failed, unleased delivery. The enclosing admin
// transaction consumes the proof and records the action with this guarded put.
func (s *Service) RetryMail(tx *Tx, id string) error {
	digest, ok := strings.CutPrefix(id, "mail-")
	if !ok || len(digest) != 43 {
		return ErrInvalid
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(digest); err != nil {
		return ErrInvalid
	}
	var m queuedMessage
	found, err := tx.Get(id, &m)
	if err != nil {
		return err
	}
	if !found || !m.Failed || m.Lease != "" {
		return ErrInvalid
	}
	eligible, err := s.deliverable(tx, m.Message)
	if err != nil {
		return err
	}
	if !eligible {
		return ErrInvalid
	}
	m.Failed = false
	return tx.Put(id, m, s.Now())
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
	var clients []string
	switch {
	case s.ClientIDsTx != nil:
		var err error
		clients, err = s.ClientIDsTx(tx)
		if err != nil {
			return err
		}
	case s.ClientIDs != nil:
		clients = s.ClientIDs()
	default:
		return ErrUnavailable
	}
	ids := append([]string(nil), clients...)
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
