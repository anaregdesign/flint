// Command flint serves one HTTPS issuer. Configuration comes only from the environment.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/externaloidc"
	"github.com/anaregdesign/flint/server/internal/flashlightstore"
	"github.com/anaregdesign/flint/server/internal/httpserver"
	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/mail"
	"github.com/anaregdesign/flint/server/internal/oidc"
	"github.com/anaregdesign/flint/server/internal/webauthn"
)

func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run() error {
	c, err := config.LoadRuntime()
	if err != nil {
		return err
	}
	var provider identity.ExternalProvider
	if len(c.ExternalConfig) > 0 {
		provider, err = externaloidc.New(c.ExternalConfig, c.Issuer)
		if err != nil {
			return errors.New("invalid FLINT_EXTERNAL_OIDC_FILE")
		}
	}
	sender, err := mail.New(c)
	if err != nil {
		return err
	}
	auth, err := webauthn.New(c.Issuer, c.RPName, c.ChallengeTTL)
	if err != nil {
		return errors.New("invalid WebAuthn configuration")
	}
	if err = oidc.ValidateFiles(c.ClientsFile, c.KeysFile); err != nil {
		return errors.New("invalid client or signing key file")
	}
	if err = httpserver.CheckAssets(c.WebDir); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := flashlightstore.Open(setup, c.FlashlightURL, c.FlashlightDatabase, c.CAFile, c.CertFile, c.KeyFile)
	if err != nil {
		return errors.New("Flashlight setup failed")
	}
	defer db.Close()
	sealed, err := identity.SealStore(db, c.DataKey)
	if err != nil {
		return err
	}
	privacy := sha256.Sum256(append([]byte("flint:mailbox:"), c.DataKey...))
	s := &identity.Service{
		DefaultSMTP: sender.Defaults(),
		SupportURL:  c.SupportURL, ExternalOIDC: provider, ManagementToken: c.ManagementToken,
		InvitationOnly: c.InvitationOnly, LoginAlerts: c.LoginAlerts,
		SignupPaused: c.SignupPaused, SendLimit: c.SendLimit, RecoveryReserve: c.RecoveryReserve, SendCooldown: c.SendCooldown,
		Store: sealed, Issuer: c.Issuer, History: c.History, DefaultDisplayName: c.RPName, Now: time.Now, PrivacyKey: privacy[:], Auth: auth,
		Idle: c.SessionIdleTimeout, Lifetime: c.SessionMaxLifetime, CodeTTL: c.CodeTTL, FlowTTL: c.FlowTTL,
		IDTokenTTL: c.IDTokenTTL, AccessTokenTTL: c.AccessTokenTTL, LinkTTL: c.LinkTTL, GrantTTL: c.GrantTTL,
		ChallengeTTL: c.ChallengeTTL, ProofTTL: c.ProofTTL, AuditTTL: c.AuditTTL, ReceiptTTL: c.ReceiptTTL,
		NotificationTTL: c.NotificationTTL, RetryInterval: c.RetryInterval, RateWindow: c.RateWindow,
		RateLimit: c.RateLimit, MaxKeys: c.MaxKeys,
	}
	if c.RestoreCheckpoint != "" {
		observed, e := identity.Checkpoint(ctx, sealed, c.DataKey)
		if e != nil || !hmac.Equal([]byte(c.RestoreCheckpoint), []byte(observed)) {
			return errors.New("restore checkpoint mismatch")
		}
		cancel()
		var stopSetup context.CancelFunc
		setup, stopSetup = context.WithTimeout(ctx, 30*time.Second)
		defer stopSetup()
	}
	if err = s.BindAfterRestore(setup, c.PreviousHistory); err != nil {
		return errors.New("issuer or history binding failed")
	}
	if err = s.InitAdminCount(ctx); err != nil {
		return errors.New("administrator census failed")
	}
	protocol, err := oidc.New(s, c.ClientsFile, c.KeysFile)
	if err != nil {
		return errors.New("OIDC registration or signing key validation failed")
	}
	s.ClientIDsTx = protocol.ClientIDsTx
	h, err := httpserver.New(s, protocol, c.WebDir, c.OperatorToken, c.MetricsToken)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: c.Listen, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{c.TLS}, MinVersion: tls.VersionTLS12}}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServeTLS("", "") }()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				batch, finish := context.WithTimeout(ctx, 30*time.Second)
				if e := s.Sweep(batch, sender); e != nil && ctx.Err() == nil {
					log.Print("background work deferred")
				}
				finish()
			}
		}
	}()
	select {
	case <-ctx.Done():
	case <-done:
		stop()
		<-workerDone
		return errors.New("HTTPS listener failed")
	}
	drain, finish := context.WithTimeout(context.Background(), 20*time.Second)
	defer finish()
	err = server.Shutdown(drain)
	<-workerDone
	return err
}
