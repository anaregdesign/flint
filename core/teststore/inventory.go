package teststore

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// PageKeys models List and Query's exclusive continuation in the in-memory
// test store. Include the exact index tuple and key so deletion of a cursor
// row does not change where the next page resumes.
func (s *Store) PageKeys(ctx context.Context, auditAfter time.Time, token string, limit int) ([]string, string, error) {
	return s.page(ctx, auditAfter, time.Time{}, token, limit)
}

func (s *Store) DuePage(ctx context.Context, cutoff time.Time, token string, limit int) ([]string, string, error) {
	return s.page(ctx, time.Time{}, cutoff, token, limit)
}

func (s *Store) page(ctx context.Context, auditAfter, cutoff time.Time, token string, limit int) ([]string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if limit < 1 || limit > 100 {
		return nil, "", identity.ErrInvalid
	}
	type row struct {
		key, position string
	}
	var entries []row
	for key, rec := range s.entries {
		pos := key
		if !cutoff.IsZero() {
			if rec.Expires.IsZero() || rec.Expires.UnixMilli() >= cutoff.UnixMilli() {
				continue
			}
			pos = fmt.Sprintf("%016x/%s", uint64(rec.Expires.UnixMilli())^(1<<63), key)
		} else if !auditAfter.IsZero() {
			if !strings.HasPrefix(key, "audit-") || rec.Expires.IsZero() || rec.Expires.UnixMilli() < auditAfter.UnixMilli() {
				continue
			}
			// Signed millisecond order projected to an ascending fixed-width key.
			n := ^(uint64(rec.Expires.UnixMilli()) ^ (1 << 63))
			pos = fmt.Sprintf("%016x/%s", n, key)
		}
		if token == "" || pos > token {
			entries = append(entries, row{key, pos})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].position < entries[j].position })
	next := ""
	if len(entries) > limit {
		entries = entries[:limit]
		next = entries[limit-1].position
	}
	keys := make([]string, len(entries))
	for i := range entries {
		keys[i] = entries[i].key
	}
	return keys, next, nil
}

// AuditKeys supports the operator's retained-event inspection.
func (s *Store) AuditKeys(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	var keys []string
	var token string
	for len(keys) < limit {
		ids, next, err := s.PageKeys(ctx, cutoff, token, min(100, limit-len(keys)))
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			r, err := s.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			if r.Expires.After(cutoff) {
				keys = append(keys, id)
			}
		}
		if next == "" {
			break
		}
		token = next
	}
	return keys, nil
}
