package identity

import (
	"context"
	"strings"
	"time"
)

// ReconcileJobs validates the durable queue under the offline deployment
// guard. Restore retires old deliveries and retains deletion progress.
func (s *Service) ReconcileJobs(ctx context.Context) error {
	if !s.Initializing() {
		return ErrUnavailable
	}
	s.jobsChecked = false
	pager, ok := s.Store.(keyPager)
	if !ok {
		return ErrUnavailable
	}
	var cursor, last string
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		keys, next, err := pager.PageKeys(ctx, time.Time{}, cursor, 100)
		if err != nil {
			return err
		}
		if len(keys) > 100 || next != "" && next == cursor {
			return ErrUnavailable
		}
		for _, key := range keys {
			if key <= last {
				return ErrUnavailable
			}
			last = key
			kind, _, _ := strings.Cut(key, "-")
			switch kind {
			case "mail", "event", "purge", "termspurge":
				if s.CommandMode {
					return ErrUnavailable
				}
				if err := s.reconcileJob(ctx, key); err != nil {
					return err
				}
			}
		}
		if next == "" {
			break
		}
		cursor = next
	}
	// Even an empty scan must fail if another initializer took over.
	if err := s.Begin(ctx).Commit(); err != nil {
		return err
	}
	s.jobsChecked = true
	return nil
}

func (s *Service) reconcileJob(ctx context.Context, key string) error {
	tx := s.Begin(ctx)
	r, err := tx.jobRecord(key)
	if err != nil {
		return err
	}
	if r == nil {
		return ErrUnavailable
	}
	var history string
	switch v := r.body.(type) {
	case *queuedMessage:
		history = v.History
	case *Notice:
		history = v.History
	case *purgeJob:
		err = tx.requireTombstone(v.Account)
	case *decisionPurge:
		err = tx.requireTombstone(v.Account)
	}
	if err != nil {
		return err
	}
	if !r.valid(r.JobHistory) || r.JobHistory == "" || history != "" && history != r.JobHistory {
		return ErrUnavailable
	}
	if r.JobHistory == s.History {
		return nil
	}
	// Only deletion work crosses the restore boundary.
	if history != "" {
		if err := tx.Audit("operator", key, "job-discard"); err != nil {
			return err
		}
		return tx.removeJob(key)
	}
	now := s.Now()
	*r.Job = s.newJob(now)
	if err := tx.Put(key, r.body, now); err != nil {
		return err
	}
	if err := tx.Audit("operator", key, "job-restore"); err != nil {
		return err
	}
	return tx.Commit()
}
