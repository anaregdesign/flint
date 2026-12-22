// Command flint-init initializes or reconciles an isolated issuer. Run once
// with all writers stopped, before starting any Server or Worker replicas.
package main

import (
	"context"
	"crypto/hmac"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/anaregdesign/flint/core/flashlightstore"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/server/internal/config"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	c, err := config.LoadBootstrap()
	if err != nil {
		return err
	}
	if err := oidc.ValidateFiles(c.ClientsFile, c.KeysFile); err != nil {
		return errors.New("invalid client or signing key file")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := flashlightstore.Open(setup, c.CarabinerURL, c.Namespace, c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		return errors.New("Flashlight setup failed")
	}
	defer db.Close()
	sealed, err := identity.SealStore(db, c.DataKey)
	if err != nil {
		return err
	}
	return initialize(ctx, c, sealed)
}

func initialize(ctx context.Context, c config.Bootstrap, store identity.Store) error {
	if c.RestoreCheckpoint != "" {
		observed, err := identity.Checkpoint(ctx, store, c.DataKey)
		if err != nil || !hmac.Equal([]byte(c.RestoreCheckpoint), []byte(observed)) {
			return errors.New("restore checkpoint mismatch")
		}
	}
	s := &identity.Service{CommandMode: true, Store: store, Issuer: c.Issuer, History: c.History, Now: time.Now,
		IDTokenTTL: c.IDTokenTTL, ReceiptTTL: c.ReceiptTTL, AuditTTL: c.AuditTTL}
	if err := s.BeginBootstrap(ctx, c.PreviousHistory); err != nil {
		return errors.New("issuer or history binding failed")
	}
	if err := s.InitAdminCount(ctx); err != nil {
		return errors.New("administrator census failed")
	}
	if _, err := oidc.New(s, c.ClientsFile, c.KeysFile); err != nil {
		return errors.New("OIDC registration or signing key reconciliation failed")
	}
	if err := s.ReconcileJobs(ctx); err != nil {
		return errors.New("job reconciliation failed")
	}
	if err := s.FinishBootstrap(ctx); err != nil {
		return errors.New("could not confirm ready deployment")
	}
	return nil
}
