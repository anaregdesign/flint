package identity

import (
	"context"
	"strings"
	"time"
)

// MigrateJobs runs offline after fencing all old writers. Each row's
// conversion and audit entry commit together. A restart can therefore scan
// again without replacing an existing publication, retry or in-flight lease.
func (s *Service) MigrateJobs(ctx context.Context) error {
	if !s.Initializing() {
		return ErrUnavailable
	}
	s.migrated = false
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
				if err := s.migrateJob(ctx, key); err != nil {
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
	s.migrated = true
	return nil
}

func (s *Service) migrateJob(ctx context.Context, key string) error {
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
	if r.Generation != 0 {
		if !r.valid(r.JobHistory) || r.JobHistory == "" || history != "" && history != r.JobHistory {
			return ErrUnavailable
		}
		if r.JobHistory == s.History {
			return nil
		}
	}
	now := s.Now()
	// A restore invalidates all previous notifications. Deletion work,
	// including its committed cursor, continues under the new history.
	if history != "" && (history != s.History || !now.Before(r.deadline)) {
		if err := tx.Audit("operator", key, "job-discard"); err != nil {
			return err
		}
		return tx.removeJob(key)
	}
	due := tx.ops[key].Expires
	if history == "" {
		due = now
	}
	action := "job-convert"
	if r.Lease != "" || due.After(now) {
		action = "job-retry"
	}
	*r.Job = s.newJob(due)
	if err := tx.Put(key, r.body, now); err != nil {
		return err
	}
	if err := tx.Audit("operator", key, action); err != nil {
		return err
	}
	return tx.Commit()
}
