// Command flint-worker handles authenticated Whistle Push requests.
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anaregdesign/flint/core/flashlightstore"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/worker/internal/config"
	"github.com/anaregdesign/flint/worker/internal/events"
	"github.com/anaregdesign/flint/worker/internal/health"
	"github.com/anaregdesign/flint/worker/internal/mail"
	"github.com/anaregdesign/flint/worker/internal/whistle"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	worker, err := config.Load()
	if err != nil {
		return err
	}
	c := worker.Base
	sender, err := mail.New(c)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := flashlightstore.OpenWithIdentity(setup, c.CarabinerURL, c.Namespace, worker.Document)
	if err != nil {
		return errors.New("Flashlight setup failed")
	}
	defer db.Close()
	sealed, err := identity.SealStore(db, c.DataKey)
	if err != nil {
		return errors.New("cannot open encrypted store")
	}
	s := &identity.Service{
		CommandMode: true, Store: sealed, Issuer: c.Issuer, History: c.History, Now: time.Now,
		DefaultDisplayName: c.RPName, DefaultSMTP: sender.Defaults(),
		IDTokenTTL: c.IDTokenTTL, InvitationOnly: c.InvitationOnly,
		ReceiptTTL: c.ReceiptTTL, NotificationTTL: c.NotificationTTL,
	}
	if err := s.OpenReplica(setup); err != nil {
		return errors.New("issuer or history check failed")
	}
	protocol, err := oidc.OpenReplica(setup, s, c.ClientsFile, c.KeysFile)
	if err != nil {
		return errors.New("OIDC registration or signing policy check failed")
	}
	cancel()
	s.Events = events.New(s, protocol)
	push, err := whistle.New(worker.Whistle, c.DataKey, c.Issuer, c.History, s, sender)
	if err != nil {
		return err
	}
	h := routes(push)
	server := &http.Server{Addr: worker.Listen, Handler: h, TLSConfig: worker.TLS, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 22 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
	ln, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	return health.Run(ctx, worker.HealthAddr, func(ctx context.Context) bool {
		return s.Ready(ctx) == nil && protocol.Ready(ctx) == nil
	}, func(ctx context.Context) error {
		done := make(chan error, 1)
		go func() {
			if server.TLSConfig != nil {
				done <- server.ServeTLS(ln, "", "")
			} else {
				done <- server.Serve(ln)
			}
		}()
		select {
		case <-done:
			return errors.New("Worker listener failed")
		case <-ctx.Done():
			drain, finish := context.WithTimeout(context.Background(), 21*time.Second)
			defer finish()
			return server.Shutdown(drain)
		}
	})
}

func routes(push http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.EscapedPath(), "/push/") {
			push.ServeHTTP(w, r)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
}
