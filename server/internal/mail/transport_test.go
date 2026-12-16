package mail

import (
	"bytes"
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

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/identity"
)

func relayCertificate(t *testing.T, ip string) (tls.Certificate, string) {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.ParseIP(ip)},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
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

func localRelay(t *testing.T) *net.TCPListener {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	return listener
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

func (r relaySession) receive(msg identity.Message) {
	r.t.Helper()
	r.expect("EHLO queued.example")
	r.reply("250-relay.example\r\n250 AUTH PLAIN")
	r.expect("AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00lease\x00lease-test")))
	r.reply("235 authenticated")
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
	if err != nil || len(from) != 1 || from[0].Name != msg.DisplayName || from[0].Address != msg.From {
		r.t.Fatal("sender snapshot missing in MIME header")
	}
	r.reply("250 queued")
	r.expect("QUIT")
	r.reply("221 bye")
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
			listener := localRelay(t)
			sender, err := New(config.Runtime{
				SMTPAddr: listener.Addr().String(), SMTPCA: tc.ca,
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
			msg := identity.Message{
				Purpose: "changed", Address: "user@example.org", Transport: &cfg,
				From: "before@queued.example", DisplayName: "Équipe",
				Deadline: time.Now().Add(5 * time.Second),
			}
			if err := listener.SetDeadline(msg.Deadline); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- sender.Send(t.Context(), msg) }()
			conn, err := listener.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(msg.Deadline); err != nil {
				t.Fatal(err)
			}
			relay := relaySession{t, textproto.NewConn(conn)}
			relay.reply("220 relay.example ready")
			relay.expect("EHLO queued.example")
			relay.reply("250-relay.example\r\n250-STARTTLS\r\n250 AUTH PLAIN")
			relay.expect("STARTTLS")
			if tc.maximum == 0 {
				relay.reply("454 TLS unavailable")
				if _, err := relay.ReadLine(); !errors.Is(err, io.EOF) {
					t.Fatalf("expected disconnect without plaintext fallback (read error %v)", err)
				}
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
			relaySession{t, textproto.NewConn(secure)}.receive(msg)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSMTPRefusesUnconfiguredLoopback(t *testing.T) {
	startup, other := localRelay(t), localRelay(t)
	sender, err := New(config.Runtime{SMTPAddr: startup.Addr().String(), From: "test@example.org"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := sender.Defaults()
	cfg.Port = other.Addr().(*net.TCPAddr).Port
	msg := identity.Message{
		Purpose: "changed", Address: "user@example.org", DisplayName: "Test",
		Transport: &cfg, Deadline: time.Now().Add(time.Second),
	}
	if err := sender.Send(t.Context(), msg); err == nil || !strings.Contains(err.Error(), "private relay requires operator configuration") {
		t.Fatalf("expected private relay guard, got %v", err)
	}
}
