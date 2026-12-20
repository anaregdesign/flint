package identity

import (
	"context"
	"math"
	"sort"
	"time"
)

type Message struct {
	Account, History, Address, Purpose, Token string
	Deadline                                  time.Time
	Language, DisplayName, From               string
	Transport                                 *SMTPTransport `json:"-"`
}
type queuedMessage struct {
	Job
	Message
	Attempts int
	Failed   bool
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
	return tx.Create(Key("mail", Random()), queuedMessage{Job: s.newJob(now), Message: m}, now)
}

func (s *Service) sendMail(ctx context.Context, tx *Tx, r *jobRecord, m *queuedMessage, sender Sender) error {
	eligible, err := s.deliverable(tx, m.Message)
	if err != nil {
		return err
	}
	if !eligible {
		return tx.removeJob(r.key)
	}
	if sender == nil {
		return ErrUnavailable
	}
	transport, err := s.smtpTransport(tx)
	if err != nil {
		return err
	}
	if m.Attempts < math.MaxInt {
		m.Attempts++
	}
	m.Failed = false
	return s.deliver(ctx, tx, r, func(call context.Context) error {
		m.Transport = &transport
		err := sender.Send(call, m.Message)
		if s.OnDelivery != nil {
			s.OnDelivery(err == nil)
		}
		return err
	})
}

type SMTPObservation struct {
	History string
	At      time.Time
	OK      bool
}

func (s *Service) SMTPObservation(tx *Tx) (*SMTPObservation, error) {
	var last SMTPObservation
	found, err := tx.Get("smtp-observation", &last)
	if err != nil || !found || last.History != s.History {
		return nil, err
	}
	if last.At.IsZero() {
		return nil, ErrUnavailable
	}
	return &last, nil
}

func (s *Service) observeSMTP(tx *Tx, at time.Time, ok bool) error {
	previous, err := s.SMTPObservation(tx)
	if err != nil || previous != nil && previous.At.After(at) {
		return err
	}
	return tx.Put("smtp-observation", SMTPObservation{History: s.History, At: at, OK: ok}, time.Time{})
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

func (m *queuedMessage) canRetry(now time.Time) bool {
	return m.Failed && m.Lease == "" && !m.Quarantined && !m.LookupOnly && (m.FirstPublish.IsZero() || now.Before(m.DueAt))
}

// RetryMail only reschedules a failed, unleased delivery. The enclosing admin
// transaction consumes the proof and records the action with this guarded put.
func (s *Service) RetryMail(tx *Tx, id string) error {
	if jobKind(id) != "mail" {
		return ErrInvalid
	}
	var m queuedMessage
	found, err := tx.Get(id, &m)
	if err != nil {
		return err
	}
	if !found || !m.canRetry(s.Now()) || m.JobHistory != s.History {
		return ErrInvalid
	}
	eligible, err := s.deliverable(tx, m.Message)
	if err != nil {
		return err
	}
	if !eligible {
		return ErrInvalid
	}
	if !m.FirstPublish.IsZero() {
		tx.Before(m.DueAt)
	}
	now := s.Now()
	if err := m.Reschedule(now); err != nil {
		return err
	}
	m.Failed = false
	return tx.Put(id, m, now)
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

type purgeJob struct {
	Job
	Account, Cursor string
}

func (s *Service) purge(tx *Tx, key string, job *purgeJob) error {
	if err := tx.requireTombstone(job.Account); err != nil {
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
			now := s.Now()
			if err := job.Reschedule(now); err != nil {
				return err
			}
			if err := tx.Put(key, job, now); err != nil {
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
