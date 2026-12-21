package main

import (
	"context"
	"crypto/tls"
	"log"
	"net/http"
	"time"

	"github.com/anaregdesign/flint/core/wake"
	"github.com/anaregdesign/flint/server/internal/config"
)

// The dispatcher has no request context, payload or access to Push tokens.
// A later event or the recovery tick repairs a missed notification.
func startWake(ctx context.Context, signal *wake.Signal, c config.Runtime) func() {
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: c.WakeRoots, MinVersion: tls.VersionTLS12},
			IdleConnTimeout: time.Minute, MaxResponseHeaderBytes: 16 << 10},
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	url, token := c.WorkerURL+"/wake", c.WakeToken
	stop := signal.Start(ctx, func(ctx context.Context) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
		if err != nil {
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusNoContent {
				return
			}
		}
		if ctx.Err() == nil {
			log.Print("Worker wake unconfirmed, recovery tick remains active")
		}
	})
	return func() { stop(); client.CloseIdleConnections() }
}
