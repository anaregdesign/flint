package main

import (
	"context"
	"crypto/subtle"
	"log"
	"net/http"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/wake"
)

// Share one cancellable page gate with Whistle Push. Job execution is
// independent and retains the durable claim and lease checks in Core.
type reconciler struct {
	*identity.Service
	gate   chan struct{}
	signal *wake.Signal
}

func (r *reconciler) page(ctx context.Context, p identity.Publisher, since time.Time) (bool, error) {
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	}
	return r.Service.ReconcileSince(ctx, p, since)
}

// ReconcileSince serves a validated Push. An assignment needs a fresh
// cutoff even when it inherits several pages of an older walk. The durable
// continuation still goes to Whistle and carries no local timestamp.
func (r *reconciler) ReconcileSince(ctx context.Context, p identity.Publisher, since time.Time) (bool, error) {
	more, err := r.page(ctx, p, since)
	if err == nil && more && !since.IsZero() {
		r.signal.Offer()
	}
	return more, err
}

// Cap work per hint even if a backend keeps invalidating its own cursors.
// The next event can always resume from the durable checkpoint.
const maxWakePages = 8

func (r *reconciler) start(ctx context.Context, p identity.Publisher) func() {
	r.signal.Offer() // startup, after issuer and policy admission
	return r.signal.Start(ctx, func(ctx context.Context) {
		since := r.Now()
		scan, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		for range maxWakePages {
			if scan.Err() != nil {
				return
			}
			more, err := r.page(scan, p, since)
			if err != nil {
				if ctx.Err() == nil {
					log.Print("Worker wake scan incomplete, recovery tick remains active")
				}
				return
			}
			if !more {
				return
			}
		}
	})
}

func wakeHandler(next http.Handler, token string, signal *wake.Signal) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/wake" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if token == "" || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		signal.Offer()
		w.WriteHeader(http.StatusNoContent)
	})
}
