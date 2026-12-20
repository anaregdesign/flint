// Package teststore provides a serializable store for tests only.
package teststore

import (
	"context"
	"github.com/anaregdesign/flint/core/identity"
	"sync"
	"time"
)

type Store struct {
	mu      sync.Mutex
	entries map[string]identity.Record
	tick    int64
}

func New() *Store { return &Store{entries: make(map[string]identity.Record)} }
func (s *Store) Get(ctx context.Context, k string) (identity.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.entries[k], ctx.Err()
}
func (s *Store) Apply(ctx context.Context, ops []identity.Change) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(ops) < 1 || len(ops) > 32 {
		return identity.ErrInvalid
	}
	seen := map[string]bool{}
	write := false
	for _, op := range ops {
		if seen[op.Key] || !s.entries[op.Key].Version.Equal(op.Version) {
			return identity.ErrConflict
		}
		seen[op.Key] = true
		write = write || op.Kind != "check"
	}
	// A read-only replica startup must not change version stamps on replay.
	if !write {
		return nil
	}
	s.tick++
	for _, op := range ops {
		switch op.Kind {
		case "check":
		case "delete":
			delete(s.entries, op.Key)
		case "put":
			s.entries[op.Key] = identity.Record{Version: time.Unix(0, s.tick).UTC(), Data: op.Data, Expires: op.Expires}
		default:
			panic("unknown change")
		}
	}
	return nil
}
func (s *Store) Expired(_ context.Context, cutoff time.Time, n int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k, r := range s.entries {
		if !r.Expires.IsZero() && r.Expires.Before(cutoff) {
			keys = append(keys, k)
			if len(keys) >= n {
				break
			}
		}
	}
	return keys, nil
}
