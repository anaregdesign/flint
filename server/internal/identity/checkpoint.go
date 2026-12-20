package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"
)

// Checkpoint is an offline, constant-memory comparison of two fenced stores.
// Include every encoded payload and logical expiry, excluding database-local
// version stamps. Never use this to infer completeness of post-cut evidence.
func Checkpoint(ctx context.Context, store Store, secret []byte) (string, error) {
	pager, ok := store.(keyPager)
	if !ok || len(secret) != 32 {
		return "", ErrInvalid
	}
	h := hmac.New(sha256.New, secret)
	h.Write([]byte("flint:offline-checkpoint:v1\x00"))
	add := func(b []byte) { h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(b)))); h.Write(b) }
	var last, cursor string
	var marker bool
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		keys, next, err := pager.PageKeys(ctx, time.Time{}, cursor, 20)
		if err != nil {
			return "", err
		}
		if len(keys) > 20 || next != "" && next == cursor {
			return "", ErrUnavailable
		}
		for _, k := range keys {
			if k <= last {
				return "", ErrUnavailable
			}
			r, err := store.Get(ctx, k)
			if err != nil || r.Version.IsZero() {
				return "", ErrUnavailable
			}
			add([]byte(k))
			add(r.Data)
			add([]byte(r.Expires.UTC().Format(time.RFC3339Nano)))
			marker = marker || k == "deployment"
			last = k
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if !marker {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)), nil
}
