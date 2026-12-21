package teststore

import (
	"context"
	"strings"

	"github.com/anaregdesign/flint/core/identity"
)

// Admit simulates a confirmed publication in a synchronous fixture. Save
// the receipt once. Additional attempts require explicit redelivery.
func Admit(ctx context.Context, s *identity.Service, key string) (identity.JobRef, error) {
	tx := s.Begin(ctx)
	j, ref, save, err := s.InspectJob(tx, key)
	if err != nil || j == nil {
		return identity.JobRef{}, err
	}
	if j.PublishState == identity.PublishPending {
		j.FirstPublish = s.Now().UTC()
		j.PublishState = identity.PublishAccepted
		j.Publication = identity.Random()
		if err := save(ref.Deadline); err != nil {
			return identity.JobRef{}, err
		}
		if err := tx.Commit(); err != nil {
			return identity.JobRef{}, err
		}
	}
	ref.DeliveryID, ref.PublicationID, ref.Attempt = identity.Random(), j.Publication, 1
	return ref, nil
}

// Sweep synchronously delivers newly discovered work in small fixtures.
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
			ref, err := Admit(ctx, s, key)
			if err != nil {
				return err
			}
			if ref.Key != "" && !now.Before(ref.DueAt) {
				if err := s.RunJob(ctx, ref, sender); err != nil {
					return err
				}
			}
		default:
			if err := s.Cleanup(ctx, key, now); err != nil {
				return err
			}
		}
	}
	return nil
}
