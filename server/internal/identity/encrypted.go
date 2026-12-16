package identity

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"time"
)

// SealStore protects payloads including queued links. Keys and the expiry
// index remain available for direct lookup and bounded cleanup.
type sealed struct {
	Store
	cipher.AEAD
}

func SealStore(db Store, key []byte) (Store, error) {
	if len(key) != 32 {
		return nil, ErrInvalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &sealed{db, aead}, nil
}
func (s *sealed) Get(ctx context.Context, key string) (Record, error) {
	r, err := s.Store.Get(ctx, key)
	if err != nil || r.Version.IsZero() {
		return r, err
	}
	r.Data, err = s.Open(nil, nil, r.Data, []byte(key))
	if err != nil {
		return Record{}, ErrUnavailable
	}
	return r, nil
}
func (s *sealed) Apply(ctx context.Context, changes []Change) error {
	batch := append([]Change(nil), changes...)
	for i, op := range batch {
		if op.Kind == "put" {
			batch[i].Data = s.Seal(nil, nil, op.Data, []byte(op.Key))
		}
	}
	return s.Store.Apply(ctx, batch)
}

type AuditReader interface {
	AuditKeys(context.Context, time.Time, int) ([]string, error)
}

func (s *sealed) AuditKeys(ctx context.Context, now time.Time, n int) ([]string, error) {
	reader, ok := s.Store.(AuditReader)
	if !ok {
		return nil, ErrUnavailable
	}
	return reader.AuditKeys(ctx, now, n)
}
