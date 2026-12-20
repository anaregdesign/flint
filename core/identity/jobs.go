package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"math"
	"strings"
	"time"
)

// Job is embedded in each sealed business record. The store's expiry is a
// discovery hint and can change independently of the immutable JobRef.
type Job struct {
	Generation   uint64
	JobHistory   string
	DueAt        time.Time
	FirstPublish time.Time `json:",omitzero"`
	Publication  string    `json:",omitempty"`
	LookupOnly   bool      `json:",omitempty"`
	Quarantined  bool      `json:",omitempty"`
	Lease        string    `json:",omitempty"`
	ClaimedAt    time.Time `json:",omitzero"`
	LeaseUntil   time.Time `json:",omitzero"`
}

type JobRef struct {
	Key, History    string
	Generation      uint64
	DueAt, Deadline time.Time
}

func (s *Service) newJob(due time.Time) Job {
	return Job{Generation: 1, JobHistory: s.History, DueAt: due.UTC()}
}

// Reschedule retires the prior publication and lease in the same row update.
func (j *Job) Reschedule(due time.Time) error {
	if j.Generation == 0 || j.Generation == math.MaxUint64 || due.IsZero() {
		return ErrUnavailable
	}
	*j = Job{Generation: j.Generation + 1, JobHistory: j.JobHistory, DueAt: due.UTC()}
	return nil
}

func jobKind(key string) string {
	kind, suffix, ok := strings.Cut(key, "-")
	if !ok || len(suffix) != 43 {
		return ""
	}
	switch kind {
	case "mail", "event", "purge", "termspurge":
		if _, err := base64.RawURLEncoding.Strict().DecodeString(suffix); err == nil {
			return kind
		}
	}
	return ""
}

// Decode the business record as well as its outbox fields. An old encoding
// is accepted only by the offline converter.
type jobRecord struct {
	*Job
	key      string
	deadline time.Time
	body     any
}

func (tx *Tx) jobRecord(key string) (*jobRecord, error) {
	r := &jobRecord{key: key}
	switch jobKind(key) {
	case "mail":
		m := new(queuedMessage)
		r.Job, r.body = &m.Job, m
	case "event":
		n := new(Notice)
		r.Job, r.body = &n.Job, n
	case "purge":
		p := new(purgeJob)
		r.Job, r.body = &p.Job, p
	case "termspurge":
		p := new(decisionPurge)
		r.Job, r.body = &p.Job, p
	default:
		return nil, ErrInvalid
	}
	found, err := tx.Get(key, r.body)
	if err != nil || !found {
		return nil, err
	}
	if tx.ops[key].Expires.IsZero() {
		return nil, ErrUnavailable
	}
	switch v := r.body.(type) {
	case *queuedMessage:
		if v.Deadline.IsZero() || v.History == "" || v.Account == "" {
			return nil, ErrUnavailable
		}
		r.deadline = v.Deadline
	case *Notice:
		if v.Deadline.IsZero() || v.History == "" || v.ID == "" || key != Key("event", v.ID) {
			return nil, ErrUnavailable
		}
		r.deadline = v.Deadline
	case *purgeJob:
		if v.Account == "" || key != Key("purge", v.Account) {
			return nil, ErrUnavailable
		}
	case *decisionPurge:
		if v.Account == "" || v.Version == "" || key != Key("termspurge", v.Account) {
			return nil, ErrUnavailable
		}
	}
	return r, nil
}

func (r *jobRecord) ref() JobRef {
	return JobRef{Key: r.key, History: r.JobHistory, Generation: r.Generation, DueAt: r.DueAt, Deadline: r.deadline}
}

func (r *jobRecord) valid(history string) bool {
	if r.Generation == 0 || r.JobHistory != history || r.DueAt.IsZero() {
		return false
	}
	if r.Lease == "" {
		return r.ClaimedAt.IsZero() && r.LeaseUntil.IsZero()
	}
	return !r.deadline.IsZero() && !r.ClaimedAt.Before(r.DueAt) && r.ClaimedAt.Before(r.LeaseUntil) &&
		r.LeaseUntil.Equal(minTime(r.ClaimedAt.Add(30*time.Second), r.deadline))
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (tx *Tx) removeJob(key string) error {
	if err := tx.Delete(key); err != nil {
		return err
	}
	return tx.Commit()
}

// InspectJob provides the outbox editor for a single reconciliation decision.
// The caller commits after save. An obsolete row is disposed here, including
// every fact used to establish ineligibility in the delete's guard set.
func (s *Service) InspectJob(tx *Tx, key string) (*Job, JobRef, func(time.Time) error, error) {
	if s.bound.IsZero() || s.initializing || tx.s != s {
		return nil, JobRef{}, nil, ErrUnavailable
	}
	r, err := tx.jobRecord(key)
	if err != nil || r == nil {
		return nil, JobRef{}, nil, err
	}
	if !r.valid(s.History) {
		return nil, JobRef{}, nil, ErrUnavailable
	}
	now := s.Now()
	if r.Lease == "" || !now.Before(r.LeaseUntil) {
		eligible, err := s.jobEligible(tx, r, now)
		if err != nil {
			return nil, JobRef{}, nil, err
		}
		if !eligible {
			return nil, JobRef{}, nil, tx.removeJob(key)
		}
	}
	return r.Job, r.ref(), func(next time.Time) error {
		if next.IsZero() || !r.valid(s.History) {
			return ErrUnavailable
		}
		return tx.Put(key, r.body, next)
	}, nil
}

func (s *Service) jobEligible(tx *Tx, r *jobRecord, now time.Time) (bool, error) {
	switch v := r.body.(type) {
	case *queuedMessage:
		return s.deliverable(tx, v.Message)
	case *Notice:
		if v.History != s.History || !now.Before(v.Deadline) || len(v.Targets) == 0 {
			return false, nil
		}
		tx.Before(v.Deadline)
		if len(v.Targets) == 1 {
			if s.Events == nil {
				return false, ErrUnavailable
			}
			routes, err := s.Events.EventRoutes(tx)
			if err != nil {
				return false, err
			}
			sub := v.Targets[0]
			route := routes[sub.Client]
			event := !v.Logout && sub.Events != "" && sub.Events == routeHash(route.EventsURI)
			logout := endsSessions(v.Kind) && sub.Logout != "" && sub.Logout == routeHash(route.BackchannelLogoutURI)
			return event || logout, nil
		}
	case *purgeJob:
		return true, tx.requireTombstone(v.Account)
	case *decisionPurge:
		return true, tx.requireTombstone(v.Account)
	}
	return true, nil
}

func (tx *Tx) requireTombstone(id string) error {
	var a Account
	found, err := tx.Get(AccountRef(id), &a)
	if err != nil {
		return err
	}
	if !found || a.ID != id || a.Status != "" {
		return ErrUnavailable
	}
	return nil
}

// Push carries the projected millisecond interval. The guarded eligibility
// check and claim always use the original full precision timestamps.
func (r *jobRecord) matches(ref JobRef) bool {
	due := r.DueAt.Truncate(time.Millisecond)
	if due.Before(r.DueAt) {
		due = due.Add(time.Millisecond)
	}
	return (ref.DueAt.Equal(due) && ref.Deadline.Equal(r.deadline.Truncate(time.Millisecond))) ||
		(ref.DueAt.Equal(r.DueAt) && ref.Deadline.Equal(r.deadline))
}

// RunJob executes only the referenced generation. An authenticated duplicate
// can safely acknowledge a durable lease as its expiry stays indexed.
func (s *Service) RunJob(ctx context.Context, ref JobRef, sender Sender) error {
	if s.bound.IsZero() || s.initializing {
		return ErrUnavailable
	}
	if ref.Generation == 0 || ref.History == "" || ref.DueAt.IsZero() || jobKind(ref.Key) == "" {
		return ErrInvalid
	}
	if ref.History != s.History {
		return nil
	}
	tx := s.Begin(ctx)
	r, err := tx.jobRecord(ref.Key)
	if err != nil || r == nil {
		return err
	}
	if !r.valid(s.History) {
		return ErrUnavailable
	}
	if ref.Generation < r.Generation {
		return nil
	}
	if r.Quarantined {
		return ErrUnavailable
	}
	if ref.Generation > r.Generation || !r.matches(ref) {
		return ErrInvalid
	}
	now := s.Now()
	if r.Lease != "" {
		return nil
	}
	if !r.deadline.IsZero() && !now.Before(r.deadline) {
		return tx.removeJob(ref.Key)
	}
	if now.Before(r.DueAt) {
		return ErrUnavailable
	}
	switch v := r.body.(type) {
	case *queuedMessage:
		return s.sendMail(ctx, tx, r, v, sender)
	case *Notice:
		return s.dispatch(ctx, tx, r, v)
	case *purgeJob:
		return s.purge(tx, ref.Key, v)
	case *decisionPurge:
		return tx.purgeDecisions(ref.Key, v)
	}
	return ErrUnavailable
}

// Leave four seconds for completion and receipt reconciliation, plus at
// least one second for the sender. Use elapsed budgets with the service clock.
func (s *Service) deliver(ctx context.Context, tx *Tx, r *jobRecord, send func(context.Context) error) error {
	now := s.Now().UTC()
	until := minTime(now.Add(30*time.Second), r.deadline)
	if now.Before(r.DueAt) || until.Sub(now) < 5*time.Second {
		return ErrUnavailable
	}
	if limit, ok := ctx.Deadline(); ok && time.Until(limit) < 5*time.Second {
		return ErrUnavailable
	}
	r.Lease, r.ClaimedAt, r.LeaseUntil = Random(), now, until
	tx.Before(until)
	if err := tx.Put(r.key, r.body, until); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	start := s.Now()
	if start.Before(now) || until.Sub(start) < 5*time.Second {
		return ErrUnavailable
	}
	call, cancel := context.WithTimeout(ctx, until.Sub(start))
	defer cancel()
	if limit, _ := call.Deadline(); call.Err() != nil || time.Until(limit) < 5*time.Second {
		return ErrUnavailable
	}
	ok := send(call) == nil
	return s.finishJob(ctx, r, ok, s.Now().UTC())
}

// Re-read the exact lease on each definite conflict. A concurrent SMTP
// observation may contend with this completion. Never repeat the external call.
func (s *Service) finishJob(ctx context.Context, held *jobRecord, ok bool, at time.Time) error {
	for range 8 {
		tx := s.Begin(ctx)
		r, err := tx.jobRecord(held.key)
		if err != nil || r == nil {
			return err
		}
		if r.JobHistory != held.JobHistory || r.Generation != held.Generation || r.Lease != held.Lease {
			return nil
		}
		now := s.Now()
		if !r.valid(s.History) || !r.DueAt.Equal(held.DueAt) || !r.deadline.Equal(held.deadline) ||
			!r.ClaimedAt.Equal(held.ClaimedAt) || !r.LeaseUntil.Equal(held.LeaseUntil) ||
			at.Before(r.ClaimedAt) || now.Before(at) || !now.Before(r.LeaseUntil) {
			return ErrUnavailable
		}
		tx.Before(r.LeaseUntil)
		if m, isMail := r.body.(*queuedMessage); isMail {
			m.Failed = !ok
			if err = s.observeSMTP(tx, at, ok); err != nil {
				return err
			}
		}
		if ok {
			err = tx.Delete(r.key)
		} else {
			err = r.Reschedule(r.ClaimedAt.Add(s.RetryInterval))
			if err == nil {
				next := now
				if !r.DueAt.Before(r.deadline) {
					next = r.deadline
				}
				err = tx.Put(r.key, r.body, next)
			}
		}
		if err != nil {
			return err
		}
		if err = tx.Commit(); !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrConflict
}
