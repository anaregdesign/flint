package teststore

import (
	"context"
	"strings"

	"github.com/anaregdesign/flint/core/identity"
)

// Sweep advances small test fixtures synchronously, replacing the transport
// only. The actual job and cleanup decisions are the production paths.
func Sweep(ctx context.Context, s *identity.Service, sender identity.Sender) error {
	now := s.Now()
	keys, err := s.Store.Expired(ctx, now, 128)
	if err != nil {
		return err
	}
	for _, key := range keys {
		kind, _, _ := strings.Cut(key, "-")
		switch kind {
		case "event", "mail", "purge", "termspurge":
		default:
			if err := s.Cleanup(ctx, key, now); err != nil {
				return err
			}
			continue
		}
		tx := s.Begin(ctx)
		j, ref, save, err := s.InspectJob(tx, key)
		if err != nil {
			return err
		}
		if j == nil {
			continue
		}
		if j.Lease != "" {
			if now.Before(j.LeaseUntil) {
				continue
			}
			due := j.ClaimedAt.Add(s.RetryInterval)
			if due.Before(now) {
				due = now
			}
			if err := j.Reschedule(due); err != nil {
				return err
			}
			if err := save(now); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			ref.DueAt, ref.Generation = j.DueAt, j.Generation
		}
		if !now.Before(ref.DueAt) {
			if err := s.RunJob(ctx, ref, sender); err != nil {
				return err
			}
		}
	}
	return nil
}
