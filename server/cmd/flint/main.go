// Command flint serves one HTTPS issuer. Configuration comes only from the environment.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/anaregdesign/flint/core/flashlightstore"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/core/webauthn"
	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/externaloidc"
	"github.com/anaregdesign/flint/server/internal/health"
	"github.com/anaregdesign/flint/server/internal/httpserver"
	"github.com/anaregdesign/flint/server/internal/whistle"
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
	defaults, err := c.SMTPDefaults()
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
	db, err := flashlightstore.OpenWithIdentity(setup, c.CarabinerURL, c.Namespace, c.Document)
	if err != nil {
		return errors.New("Flashlight setup failed")
	}
	defer db.Close()
	sealed, err := identity.SealStore(db, c.DataKey)
	if err != nil {
		return err
	}
	privacy := sha256.Sum256(append([]byte("flint:mailbox:"), c.DataKey...))
	broker, err := whistle.New(c.CarabinerURL, c.Namespace, c.Publisher.TLS(), c.DataKey, c.Issuer, c.History)
	if err != nil {
		return errors.New("Whistle setup failed")
	}
	defer broker.Close()
	s := &identity.Service{CommandMode: true, Commands: broker,
		DefaultSMTP: defaults,
		SupportURL:  c.SupportURL, ExternalOIDC: provider, ManagementToken: c.ManagementToken,
		InvitationOnly: c.InvitationOnly, LoginAlerts: c.LoginAlerts,
		SignupPaused: c.SignupPaused, SendLimit: c.SendLimit, RecoveryReserve: c.RecoveryReserve, SendCooldown: c.SendCooldown,
		Store: sealed, Issuer: c.Issuer, History: c.History, DefaultDisplayName: c.RPName, Now: time.Now, PrivacyKey: privacy[:], Auth: auth,
		Idle: c.SessionIdleTimeout, Lifetime: c.SessionMaxLifetime, CodeTTL: c.CodeTTL, FlowTTL: c.FlowTTL,
		IDTokenTTL: c.IDTokenTTL, AccessTokenTTL: c.AccessTokenTTL, LinkTTL: c.LinkTTL, GrantTTL: c.GrantTTL,
		ChallengeTTL: c.ChallengeTTL, ProofTTL: c.ProofTTL, AuditTTL: c.AuditTTL, ReceiptTTL: c.ReceiptTTL,
		NotificationTTL: c.NotificationTTL, RateWindow: c.RateWindow,
		RateLimit: c.RateLimit, MaxKeys: c.MaxKeys,
	}
	if err = s.OpenReplica(setup); err != nil {
		return errors.New("issuer not initialized or history mismatch")
	}
	protocol, err := oidc.OpenReplica(setup, s, c.ClientsFile, c.KeysFile)
	if err != nil {
		return errors.New("OIDC registration or signing key validation failed")
	}
	h, err := httpserver.New(s, protocol, c.WebDir, c.OperatorToken, c.MetricsToken)
	if err != nil {
		return err
	}
	server := &http.Server{Addr: c.Listen, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10,
	}
	if c.TLS.Leaf != nil {
		server.TLSConfig = &tls.Config{Certificates: []tls.Certificate{c.TLS}, MinVersion: tls.VersionTLS12}
	}
	ln, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	return health.Run(ctx, c.HealthAddr, func(ctx context.Context) bool {
		return s.Ready(ctx) == nil && protocol.Ready(ctx) == nil
	}, func(ctx context.Context) error {
		done := make(chan error, 1)
		go func() {
			if server.TLSConfig == nil {
				done <- server.Serve(ln)
				return
			}
			done <- server.ServeTLS(ln, "", "")
		}()
		select {
		case <-ctx.Done():
		case <-done:
			return errors.New("HTTPS listener failed")
		}
		drain, finish := context.WithTimeout(context.Background(), 20*time.Second)
		defer finish()
		return server.Shutdown(drain)
	})
}
