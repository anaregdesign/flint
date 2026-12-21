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
}

const admissionBudget = 4 * time.Second

type admissionEvidence uint8

const (
	needLookup admissionEvidence = iota
	firstSend
	confirmedMissing
)

type admissionAction string

const (
	actionLookup  admissionAction = "lookup"
	actionLatch   admissionAction = "latch"
	actionPublish admissionAction = "publish"
	actionStop    admissionAction = "stop"
)

// Matches Flint.Outbox.plan. Only the writer of the first-send fence can
// submit without a confirmed Lookup miss. Reserve the whole item budget.
func admissionPlan(state PublishState, first, now time.Time, evidence admissionEvidence) admissionAction {
	switch state {
	case PublishPending:
		if now.Before(first) || !now.Add(admissionBudget).Before(first.Add(7*24*time.Hour)) {
			return actionLatch
		}
		if evidence == firstSend || evidence == confirmedMissing {
			return actionPublish
		}
		return actionLookup
	case PublishLookupOnly:
		return actionLookup
	default:
		return actionStop
	}
}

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
	return s.ReconcileSince(ctx, p, time.Time{})
}

// ReconcileSince also requests a fresh walk after finishing a checkpoint
// older than the wake. Keep the same since across all pages of one wake.
func (s *Service) ReconcileSince(ctx context.Context, p Publisher, since time.Time) (bool, error) {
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
		stop := time.Now().Add(admissionBudget)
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
	return continuing && walk.Cutoff.Before(since), first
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
	now := s.Now().UTC()
	if j.PublishState == PublishAccepted || j.PublishState == PublishQuarantined {
		return nil
	}
	if !ref.Deadline.IsZero() {
		start := ref.DueAt.Truncate(time.Millisecond)
		if start.Before(ref.DueAt) {
			start = start.Add(time.Millisecond)
		}
		end := ref.Deadline.Truncate(time.Millisecond)
		if !start.Before(end) || !now.Before(end) {
			return commitAdmission(tx, save, ref.Deadline)
		}
	}

	evidence := firstSend
	if j.FirstPublish.IsZero() {
		j.FirstPublish = now
		if err := commitAdmission(tx, save, now); err != nil {
			return err
		}
	} else {
		// Latch an unsafe observation even if Lookup itself fails or the
		// clock returns to the safe interval during the request.
		if admissionPlan(j.PublishState, j.FirstPublish, now, needLookup) == actionLatch {
			j.PublishState = PublishLookupOnly
			if err := commitAdmission(tx, save, tx.ops[key].Expires); err != nil {
				return err
			}
		}
		id, err := p.Lookup(ctx, ref)
		if err != nil || id != "" {
			return s.rememberAdmission(ctx, ref, j.FirstPublish, id, err)
		}
		evidence = confirmedMissing
	}

	// The first write or Lookup may have raced another reconciler, a
	// verified Push, or a rollback. Recheck the exact step before sending.
	check := s.Begin(ctx)
	current, err := check.admissionRecord(ref, j.FirstPublish)
	if err != nil || current == nil {
		return err
	}
	if current.PublishState == PublishPending {
		eligible, err := s.jobEligible(check, current, s.Now())
		if err != nil {
			return err
		}
		if !eligible {
			return check.removeJob(key)
		}
	}
	now = s.Now().UTC()
	switch admissionPlan(current.PublishState, current.FirstPublish, now, evidence) {
	case actionStop:
		return nil
	case actionLatch:
		current.PublishState = PublishLookupOnly
		if err := check.Put(key, current.body, check.ops[key].Expires); err != nil {
			return err
		}
		if err := check.Commit(); err != nil {
			return err
		}
		return ErrUnavailable
	case actionPublish:
		if !ref.Deadline.IsZero() && !now.Before(ref.Deadline.Truncate(time.Millisecond)) {
			return ErrLate
		}
		id, err := p.Publish(ctx, ref)
		return s.rememberAdmission(ctx, ref, j.FirstPublish, id, err)
	default:
		// An absent Lookup cannot clear a durable lookup-only fence.
		return ErrUnavailable
	}
}

func commitAdmission(tx *Tx, save func(time.Time) error, next time.Time) error {
	if err := save(next); err != nil {
		return err
	}
	return tx.Commit()
}

// Unlike discovery this read must never clean up a different or already
// accepted step. The exact version stays in the transaction's guard set.
func (tx *Tx) admissionRecord(ref JobRef, first time.Time) (*jobRecord, error) {
	r, err := tx.jobRecord(ref.Key)
	if err != nil || r == nil || r.ref() != ref || !r.FirstPublish.Equal(first) {
		return nil, err
	}
	if !r.valid(tx.s.History) {
		return nil, ErrUnavailable
	}
	return r, nil
}

// Push can bind the publication, advance a step or remove the job before
// Publish replies. No late receipt or conflict may overwrite that outcome.
func (s *Service) rememberAdmission(ctx context.Context, ref JobRef, first time.Time, id string, result error) error {
	if result != nil && !errors.Is(result, ErrInvalid) {
		return result
	}
	if result == nil && !publicationID.MatchString(id) {
		return ErrUnavailable
	}
	tx := s.Begin(ctx)
	j, err := tx.admissionRecord(ref, first)
	if err != nil || j == nil {
		return err
	}
	if j.PublishState != PublishPending && j.PublishState != PublishLookupOnly {
		return nil
	}
	if result != nil {
		j.PublishState = PublishQuarantined
	} else {
		j.PublishState, j.Publication = PublishAccepted, id
	}
	// Notifications remain indexed solely for expiry. Purge obligations
	// have no deadline and remain in primary storage until Push progresses.
	if err := tx.Put(ref.Key, j.body, ref.Deadline); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if result != nil {
		slog.Warn("conflicting publication quarantined")
	}
	return nil
}
