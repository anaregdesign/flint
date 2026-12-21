package mail

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/config"
	"github.com/anaregdesign/flint/core/identity"
)

func relayCertificate(t *testing.T, ip string) (tls.Certificate, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	if ip != "" {
		cert.IPAddresses = []net.IP{net.ParseIP(ip)}
		cert.BasicConstraintsValid, cert.IsCA = true, true
	} else {
		cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "relay.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, path
}

// Exercise real SMTP and TLS handshakes on an in-memory connection.
func startRelay(t *testing.T, sender *SMTP, cfg identity.SMTPTransport) (net.Conn, <-chan error) {
	t.Helper()
	msg := identity.Message{
		Purpose: "changed", Address: "user@example.org", Transport: &cfg,
		From: "before@queued.example", DisplayName: "Équipe", Language: "fr",
		Deadline: time.Now().Add(10 * time.Second),
	}
	client, conn := net.Pipe()
	t.Cleanup(func() {
		conn.Close()
		client.Close()
	})
	if err := conn.SetDeadline(msg.Deadline); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- sender.send(t.Context(), msg, func(context.Context, string, int) (net.Conn, error) {
			return client, nil
		})
	}()
	return conn, done
}

type relaySession struct {
	t *testing.T
	*textproto.Conn
}

func (r relaySession) reply(line string) {
	r.t.Helper()
	if err := r.PrintfLine("%s", line); err != nil {
		r.t.Fatal(err)
	}
}

func (r relaySession) expect(command string) {
	r.t.Helper()
	line, err := r.ReadLine()
	if err != nil || line != command {
		verb, _, _ := strings.Cut(command, " ")
		r.t.Fatalf("expected %s with matching arguments (read error %v)", verb, err)
	}
}

func (r relaySession) disconnected() {
	r.t.Helper()
	if _, err := r.ReadLine(); !errors.Is(err, io.EOF) {
		r.t.Fatalf("expected disconnect without fallback (read error %v)", err)
	}
}

func (r relaySession) startTLS() {
	r.t.Helper()
	r.reply("220 relay.example ready")
	r.expect("EHLO queued.example")
	r.reply("250-relay.example\r\n250-STARTTLS\r\n250 AUTH PLAIN")
	r.expect("STARTTLS")
}

func (r relaySession) login(cfg identity.SMTPTransport) {
	r.t.Helper()
	r.reply("220 r.example ready")
	r.expect("EHLO queued.example")
	r.reply("250-r.example\r\n250 AUTH PLAIN LOGIN")
	r.expect("AUTH LOGIN")
	r.reply("334 VXNlcm5hbWU6")
	r.expect(base64.StdEncoding.EncodeToString([]byte(cfg.Username)))
	r.reply("334 UGFzc3dvcmQ6")
	r.expect(base64.StdEncoding.EncodeToString([]byte(cfg.Password)))
}

func (r relaySession) receive() {
	r.t.Helper()
	r.expect("MAIL FROM:<before@queued.example>")
	r.reply("250 accepted")
	r.expect("RCPT TO:<user@example.org>")
	r.reply("250 accepted")
	r.expect("DATA")
	r.reply("354 send content")
	data, err := r.ReadDotBytes()
	if err != nil {
		r.t.Fatal(err)
	}
	record, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		r.t.Fatal(err)
	}
	from, err := record.Header.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != "Équipe" || from[0].Address != "before@queued.example" {
		r.t.Fatal("sender snapshot missing in MIME header")
	}
	r.reply("250 queued")
	r.expect("QUIT")
	r.reply("221 bye")
	r.disconnected()
}

func TestSMTPTransport(t *testing.T) {
	cert, trust := relayCertificate(t, "127.0.0.1")
	other, _ := relayCertificate(t, "127.0.0.1")
	wrongIP, wrongTrust := relayCertificate(t, "127.0.0.2")
	for _, tc := range []struct {
		name, minimum string
		maximum       uint16
		server        tls.Certificate
		ca            string
		outcome       string
	}{
		{"TLS12", "1.2", tls.VersionTLS12, cert, trust, "accept"},
		{"TLS13", "1.3", tls.VersionTLS13, cert, trust, "accept"},
		{"below minimum", "1.3", tls.VersionTLS12, cert, trust, "reject"},
		{"untrusted chain", "1.2", tls.VersionTLS13, other, trust, "bad cert"},
		{"wrong peer", "1.2", tls.VersionTLS13, wrongIP, wrongTrust, "bad cert"},
		{"STARTTLS unavailable", "1.2", 0, cert, trust, "reject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sender, err := New(config.Runtime{
				SMTPAddr: "127.0.0.1:587", SMTPCA: tc.ca,
				From: "startup@example.org", User: "startup", Password: "startup-test",
			})
			if err != nil {
				t.Fatal(err)
			}
			// The lease supplies current credentials. Sender identity stays
			// bound to the original message even after a settings change.
			cfg := sender.Defaults()
			cfg.MinimumTLS, cfg.Username, cfg.Password = tc.minimum, "lease", "lease-test"
			cfg.From = "later@example.org"
			conn, done := startRelay(t, sender, cfg)
			relay := relaySession{t, textproto.NewConn(conn)}
			relay.startTLS()
			if tc.maximum == 0 {
				relay.reply("454 TLS unavailable")
				relay.disconnected()
				if err := <-done; err == nil {
					t.Fatal("accepted plaintext transport")
				}
				return
			}
			relay.reply("220 begin TLS")
			secure := tls.Server(conn, &tls.Config{
				Certificates: []tls.Certificate{tc.server},
				MinVersion:   tls.VersionTLS12, MaxVersion: tc.maximum,
			})
			err = secure.Handshake()
			if tc.outcome != "accept" {
				if err == nil {
					t.Fatal("unexpected successful TLS handshake")
				}
				sendErr := <-done
				if sendErr == nil {
					t.Fatal("client accepted a failed TLS handshake")
				}
				var certErr *tls.CertificateVerificationError
				if tc.outcome == "bad cert" && !errors.As(sendErr, &certErr) {
					t.Fatalf("expected peer certificate rejection, got %v", sendErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			relay = relaySession{t, textproto.NewConn(secure)}
			relay.expect("EHLO queued.example")
			relay.reply("250-relay.example\r\n250 AUTH PLAIN LOGIN")
			relay.expect("AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00lease\x00lease-test")))
			relay.reply("235 authenticated")
			relay.receive()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSMTPRefusesUnconfiguredLoopback(t *testing.T) {
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:587", From: "test@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.Port++
	msg := identity.Message{
		Purpose: "changed", Address: "user@example.org", DisplayName: "Test", From: cfg.From, Language: "en",
		Transport: &cfg, Deadline: time.Now().Add(10 * time.Second),
	}
	if err := sender.Send(t.Context(), msg); err == nil || !strings.Contains(err.Error(), "private relay requires operator configuration") {
		t.Fatalf("expected private relay guard, got %v", err)
	}
}

func certPEM(cert tls.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
}

func TestImplicitTLS(t *testing.T) {
	server, _ := relayCertificate(t, "127.0.0.1")
	other, trust := relayCertificate(t, "127.0.0.1")
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:465", SMTPCA: trust, From: "test@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.TLSMode, cfg.Trust, cfg.CAPEM = "implicit", "custom", certPEM(server)
	cfg.AuthMethod, cfg.Username, cfg.Password = "login", "lease@example.org", "app-password"

	t.Run("custom roots and LOGIN", func(t *testing.T) {
		conn, done := startRelay(t, sender, cfg)
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{server}})
		relay := relaySession{t, textproto.NewConn(secure)}
		relay.login(cfg)
		relay.reply("235 authenticated")
		relay.receive()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})

	// Only the initial trust pool accepts other. Neither of these
	// overrides may fall back to that pool.
	for _, trust := range []string{"system", "custom"} {
		t.Run(trust+" excludes startup CA", func(t *testing.T) {
			attempt := cfg
			attempt.Trust = trust
			if trust == "system" {
				attempt.CAPEM = ""
			}
			conn, done := startRelay(t, sender, attempt)
			secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{other}})
			if err := secure.Handshake(); err == nil {
				t.Fatal("unexpected TLS handshake")
			}
			var certErr *tls.CertificateVerificationError
			if err := <-done; !errors.As(err, &certErr) {
				t.Fatalf("expected peer certificate rejection, got %v", err)
			}
		})
	}
}

func TestSMTPClientCertificate(t *testing.T) {
	server, trust := relayCertificate(t, "127.0.0.1")
	client, _ := relayCertificate(t, "")
	key, err := x509.MarshalPKCS8PrivateKey(client.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:587", SMTPCA: trust, From: "test@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.ClientCertPEM, cfg.ClientKeyPEM = certPEM(client), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	for _, request := range []tls.ClientAuthType{tls.RequireAndVerifyClientCert, tls.NoClientCert} {
		t.Run(request.String(), func(t *testing.T) {
			conn, done := startRelay(t, sender, cfg)
			relay := relaySession{t, textproto.NewConn(conn)}
			relay.startTLS()
			relay.reply("220 begin TLS")
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM([]byte(cfg.ClientCertPEM))
			secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{server}, ClientAuth: request, ClientCAs: pool})
			relay = relaySession{t, textproto.NewConn(secure)}
			relay.expect("EHLO queued.example")
			relay.reply("250 relay.example")
			if request == tls.NoClientCert {
				relay.disconnected()
				if err := <-done; err == nil {
					t.Fatal("sent without presenting a configured client certificate")
				}
				return
			}
			relay.receive()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSMTPRequiresAdvertisedMethod(t *testing.T) {
	server, trust := relayCertificate(t, "127.0.0.1")
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:587", SMTPCA: trust, From: "test@example.org", User: "test", Password: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"plain", "login"} {
		t.Run(method, func(t *testing.T) {
			cfg := sender.Defaults()
			cfg.AuthMethod = method
			conn, done := startRelay(t, sender, cfg)
			relay := relaySession{t, textproto.NewConn(conn)}
			relay.startTLS()
			relay.reply("220 begin TLS")
			secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{server}})
			relay = relaySession{t, textproto.NewConn(secure)}
			relay.expect("EHLO queued.example")
			if method == "plain" {
				// PLAIN was offered before STARTTLS and then withdrawn.
				relay.reply("250 relay.example")
			} else {
				relay.reply("250-relay.example\r\n250 AUTH PLAIN")
			}
			relay.disconnected()
			if err := <-done; err == nil {
				t.Fatal("accepted missing authentication method")
			}
		})
	}
}

func TestSMTPRejectedLogin(t *testing.T) {
	server, trust := relayCertificate(t, "127.0.0.1")
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:465", SMTPCA: trust, From: "test@example.org", User: "test", Password: "lease-secret"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.TLSMode, cfg.AuthMethod = "implicit", "login"
	for _, rejection := range []string{"334 RXh0cmE6", "535 " + cfg.Password} {
		conn, done := startRelay(t, sender, cfg)
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{server}})
		relay := relaySession{t, textproto.NewConn(secure)}
		relay.login(cfg)
		relay.reply(rejection)
		relay.expect("*")
		relay.reply("501 canceled")
		relay.expect("QUIT")
		relay.reply("221 bye")
		relay.disconnected()
		if err := <-done; err == nil || errors.Is(err, identity.ErrRejectedDelivery) || strings.Contains(err.Error(), cfg.Password) {
			t.Fatal("unexpected success, recipient rejection or leaked credential after LOGIN failure")
		}
	}
}

func TestOnlyPermanentRecipientRejectionIsTerminal(t *testing.T) {
	server, trust := relayCertificate(t, "127.0.0.1")
	sender, err := New(config.Runtime{SMTPAddr: "127.0.0.1:465", SMTPCA: trust, From: "test@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.TLSMode = "implicit"
	cfg.AuthMethod, cfg.Username, cfg.Password = "login", "lease@example.org", "app-password"
	for _, tc := range []struct {
		name, mail, rcpt string
		terminal         bool
	}{
		{"sender rejected", "550 rejected", "", false},
		{"recipient temporary", "250 accepted", "450 unavailable", false},
		{"recipient permanent", "250 accepted", "550 unknown user@example.org", true},
		{"data rejected", "250 accepted", "250 accepted", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, done := startRelay(t, sender, cfg)
			secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{server}})
			relay := relaySession{t, textproto.NewConn(secure)}
			relay.login(cfg)
			relay.reply("235 authenticated")
			relay.expect("MAIL FROM:<before@queued.example>")
			relay.reply(tc.mail)
			if tc.rcpt != "" {
				relay.expect("RCPT TO:<user@example.org>")
				relay.reply(tc.rcpt)
			}
			if tc.rcpt == "250 accepted" {
				relay.expect("DATA")
				relay.reply("554 transaction failed")
			}
			relay.disconnected()
			err := <-done
			if err == nil || errors.Is(err, identity.ErrRejectedDelivery) != tc.terminal {
				t.Fatalf("unexpected failure classification: %v", err)
			}
			if tc.terminal && strings.Contains(err.Error(), "user@example.org") {
				t.Fatal("classification includes recipient")
			}
		})
	}
}

func TestRejectIncompleteDeliveryBeforeDial(t *testing.T) {
	sender, err := New(config.Runtime{SMTPAddr: "smtp.example:25", RPName: "Example", From: "sender@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	for name, edit := range map[string]func(*identity.Message){
		"missing sender":    func(m *identity.Message) { m.From = "" },
		"invalid sender":    func(m *identity.Message) { m.From = "Name <other@example.org>" },
		"missing name":      func(m *identity.Message) { m.DisplayName = "" },
		"sender injection":  func(m *identity.Message) { m.DisplayName = "x\r\nBcc: other@example.org" },
		"missing language":  func(m *identity.Message) { m.Language = "" },
		"unknown language":  func(m *identity.Message) { m.Language = "unknown" },
		"unexpected token":  func(m *identity.Message) { m.Token = "invalid" },
		"missing transport": func(m *identity.Message) { m.Transport = nil },
	} {
		t.Run(name, func(t *testing.T) {
			msg := identity.Message{Purpose: "replaced", Address: "user@example.org", From: "before@queued.example",
				DisplayName: "Équipe", Language: "fr", Deadline: time.Now().Add(time.Minute), Transport: &cfg}
			edit(&msg)
			err := sender.send(t.Context(), msg, func(context.Context, string, int) (net.Conn, error) {
				t.Fatal("attempted delivery with an invalid message")
				return nil, nil
			})
			if err != identity.ErrInvalid {
				t.Fatalf("expected invalid message, got %v", err)
			}
		})
	}
}

func TestReserveTimeForCompletion(t *testing.T) {
	m, err := New(config.Runtime{SMTPAddr: "smtp.example:25", RPName: "Example", From: "sender@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := m.Defaults()
	msg := identity.Message{Purpose: "changed", Address: "user@example.org", Deadline: time.Now().Add(time.Minute),
		From: cfg.From, DisplayName: "Example", Language: "en", Transport: &cfg}
	ctx, cancel := context.WithTimeout(t.Context(), 4900*time.Millisecond)
	defer cancel()
	if err := m.send(ctx, msg, func(context.Context, string, int) (net.Conn, error) {
		t.Fatal("started SMTP with insufficient budget")
		return nil, nil
	}); err != context.DeadlineExceeded {
		t.Fatalf("SMTP %v", err)
	}
}
