package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Publisher deals in opaque references. No business payload leaves the store.
type Publisher interface {
	Publish(context.Context, JobRef) (string, error)
	Lookup(context.Context, JobRef) (string, error)
	Status(context.Context, JobRef, string) (DeliveryStatus, error)
}

type DeliveryStatus uint8

const (
	DeliveryPending DeliveryStatus = iota
	DeliveryDead
	DeliveryGone
	DeliveryDone
)

var ErrContinuation = errors.New("invalid discovery continuation")

type duePager interface {
	DuePage(context.Context, time.Time, string, int) ([]string, string, error)
}

func (s *sealed) DuePage(ctx context.Context, cutoff time.Time, token string, n int) ([]string, string, error) {
	p, ok := s.Store.(duePager)
	if !ok {
		return nil, "", ErrUnavailable
	}
	return p.DuePage(ctx, cutoff, token, n)
}

type scanProgress struct {
	Cutoff  time.Time
	Token   string
	Pending []string
}

// Reconcile advances one bounded page or its unvisited suffix. The fixed
// cutoff is part of the query. An idle checkpoint keeps its last version so
// even a slow concurrent first page cannot rewind an already finished walk.
func (s *Service) Reconcile(ctx context.Context, p Publisher) (bool, error) {
	if err := s.Ready(ctx); err != nil {
		return false, err
	}
	db, ok := s.Store.(duePager)
	if !ok || p == nil {
		return false, ErrUnavailable
	}
	tx := s.Begin(ctx)
	key := Key("scan", s.History)
	var walk scanProgress
	if _, err := tx.Get(key, &walk); err != nil {
		return false, err
	}
	continuing := !walk.Cutoff.IsZero()
	if !continuing {
		walk.Cutoff = s.Now().UTC()
	}
	checkpoint := func(next scanProgress) error {
		if err := tx.Put(key, next, time.Time{}); err != nil {
			return err
		}
		return tx.Commit()
	}
	priorCount := len(walk.Pending)
	if priorCount == 0 {
		ids, token, err := db.DuePage(ctx, walk.Cutoff, walk.Token, 100)
		if walk.Token != "" && (errors.Is(err, ErrContinuation) || err == nil && token == walk.Token) {
			return true, checkpoint(scanProgress{})
		}
		if err != nil {
			return false, err
		}
		if len(ids) > 100 {
			return false, ErrUnavailable
		}
		walk.Pending, walk.Token = ids, token
	}
	var first error
	for len(walk.Pending) > 0 {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		// Keep a separate budget for the checkpoint even on a slow dependency.
		stop := time.Now().Add(4 * time.Second)
		if deadline, ok := ctx.Deadline(); ok {
			if time.Until(deadline) < 2500*time.Millisecond {
				break
			}
			if d := deadline.Add(-2 * time.Second); d.Before(stop) {
				stop = d
			}
		}
		item, cancel := context.WithDeadline(ctx, stop)
		err := s.reconcileItem(item, walk.Pending[0], walk.Cutoff, p)
		cancel()
		if err != nil && !errors.Is(err, ErrConflict) && first == nil {
			first = err
			slog.Warn("reconciliation failed, candidate retained for next walk")
		}
		walk.Pending = walk.Pending[1:]
	}
	// Repeating the same checkpoint would create an unbounded chain
	// of continuation hints on a consistently insufficient Push budget.
	if priorCount > 0 && priorCount == len(walk.Pending) {
		return false, ErrUnavailable
	}
	if walk.Token != "" || len(walk.Pending) > 0 {
		return true, checkpoint(walk)
	}
	if continuing {
		if err := checkpoint(scanProgress{}); err != nil {
			return false, err
		}
	}
	return false, first
}

// Cleanup is limited to disposable records discovered through the index.
// Recheck the exact expiry on the observed version, including on renewal.
func (s *Service) Cleanup(ctx context.Context, key string, cutoff time.Time) error {
	if s.bound.IsZero() || s.initializing {
		return ErrUnavailable
	}
	// Every disposable key ends in a dash and the full 43 byte digest.
	split := len(key) - 44
	if split < 1 || key[split] != '-' {
		return nil
	}
	family := key[:split]
	switch family {
	case "account", "assertion", "audit", "case", "challenge", "code", "end", "ended", "external-flow", "family", "flow", "grant", "link", "proof", "rate", "receipt", "recovery-window", "refresh", "session", "spent", "token":
	default:
		return nil
	}
	tx := s.Begin(ctx)
	ok, err := tx.Get(key, nil)
	if err != nil || !ok {
		return err
	}
	due := tx.ops[key].Expires
	if due.IsZero() || !due.Before(cutoff) || s.Now().Before(due) {
		return nil
	}
	if family == "account" {
		var a Account
		if _, err := tx.Get(key, &a); err != nil {
			return err
		}
		if a.Status != "pending" {
			return nil
		}
	}
	return s.discard(tx, key)
}

func (s *Service) reconcileItem(ctx context.Context, key string, cutoff time.Time, p Publisher) error {
	if jobKind(key) == "" {
		return s.Cleanup(ctx, key, cutoff)
	}
	tx := s.Begin(ctx)
	j, ref, save, err := s.InspectJob(tx, key)
	if err != nil || j == nil {
		return err
	}
	if due := tx.ops[key].Expires; due.IsZero() || !due.Before(cutoff) {
		return nil
	}
	persist := func(next time.Time) error {
		if !ref.Deadline.IsZero() && ref.Deadline.Before(next) {
			next = ref.Deadline
		}
		if err := save(next); err != nil {
			return err
		}
		return tx.Commit()
	}
	now := s.Now().UTC()
	if j.Quarantined {
		slog.Warn("publication quarantined, operator reconciliation required")
		return persist(now.Add(time.Hour))
	}
	if j.Lease != "" {
		if now.Before(j.LeaseUntil) {
			return nil
		}
		// The claim may have won the race with storing the publication.
		// A redrive acknowledges this durable lease without sending again.
		id := j.Publication
		if id == "" {
			id, err = p.Lookup(ctx, ref)
			if err != nil {
				return err
			}
		}
		if id == "" {
			slog.Warn("missing publication for abandoned lease")
			return ErrUnavailable
		}
		status, err := p.Status(ctx, ref, id)
		if err != nil {
			return err
		}
		if status != DeliveryDone {
			if status != DeliveryPending {
				slog.Warn("abandoned lease requires transport reconciliation", "delivery_status", status)
			}
			return nil
		}
		now = s.Now().UTC()
		if now.Before(j.LeaseUntil) {
			return nil
		}
		due := j.ClaimedAt.Add(s.RetryInterval)
		if now.After(due) {
			due = now
		}
		if err := j.Reschedule(due); err != nil {
			return err
		}
		return persist(now)
	}
	if !ref.Deadline.IsZero() {
		start := ref.DueAt.Truncate(time.Millisecond)
		if start.Before(ref.DueAt) {
			start = start.Add(time.Millisecond)
		}
		end := ref.Deadline.Truncate(time.Millisecond)
		if !start.Before(end) || !now.Before(end) {
			return persist(ref.Deadline)
		}
	}
	if j.Publication != "" {
		state, err := p.Status(ctx, ref, j.Publication)
		if err != nil {
			return err
		}
		// A retained receipt, DLQ or lost event is never permission to reset
		// Whistle's attempt budget. The operator reconciles unresolved jobs.
		if state != DeliveryPending {
			slog.Warn("publication requires reconciliation", "delivery_status", state)
		}
		return persist(now.Add(30 * time.Second))
	}
	var id string
	if j.FirstPublish.IsZero() {
		j.FirstPublish = now
		if err := persist(now); err != nil {
			return err
		}
	} else {
		id, err = p.Lookup(ctx, ref)
		if err != nil && !errors.Is(err, ErrInvalid) {
			return err
		}
	}
	if err == nil && id == "" {
		now = s.Now().UTC()
		// Leave the entire possible network budget inside the dedup window.
		if j.LookupOnly || now.Before(j.FirstPublish) || !now.Add(4*time.Second).Before(j.FirstPublish.Add(7*24*time.Hour)) {
			slog.Warn("publication unresolved outside deduplication window")
			if !j.LookupOnly && !j.FirstPublish.IsZero() && !tx.done {
				// Once the clock has left the safe window, never reopen it
				// after a later rollback, even if Lookup still returns absent.
				j.LookupOnly = true
				if err := persist(now.Add(30 * time.Second)); err != nil {
					return err
				}
			}
			return ErrUnavailable
		}
		if !ref.Deadline.IsZero() && !now.Before(ref.Deadline.Truncate(time.Millisecond)) {
			return ErrLate
		}
		id, err = p.Publish(ctx, ref)
		if err != nil && !errors.Is(err, ErrInvalid) {
			return err
		}
		if err == nil && id == "" {
			return ErrUnavailable
		}
	}
	// A Push can complete before Publish replies. Never update a lease's
	// observed version or restore a row removed by that Push.
	quarantine := errors.Is(err, ErrInvalid)
	done := s.Begin(ctx)
	current, observed, remember, err := s.InspectJob(done, key)
	if err != nil || current == nil {
		return err
	}
	if current.Quarantined || current.Lease != "" || current.Publication != "" || observed.Generation != ref.Generation || observed.History != ref.History || !current.FirstPublish.Equal(j.FirstPublish) {
		return nil
	}
	if quarantine {
		current.Quarantined = true
		slog.Warn("conflicting publication quarantined")
	} else {
		current.Publication = id
	}
	next := s.Now().UTC().Add(30 * time.Second)
	if !ref.Deadline.IsZero() && ref.Deadline.Before(next) {
		next = ref.Deadline
	}
	if err := remember(next); err != nil {
		return err
	}
	return done.Commit()
}
