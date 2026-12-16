// Package mail sends the committed notification outbox over verified STARTTLS.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	stdmail "net/mail"
	"net/netip"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/outbound"
)

type SMTP struct {
	from, issuer, defaultDisplayName string
	defaults                         identity.SMTPTransport
	roots                            *x509.CertPool
}

func New(c config.Runtime) (*SMTP, error) {
	host, port, err := net.SplitHostPort(c.SMTPAddr)
	if err != nil {
		return nil, errors.New("invalid SMTP address")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return nil, errors.New("invalid SMTP port")
	}
	m := &SMTP{from: c.From, issuer: c.Issuer, defaultDisplayName: c.RPName, defaults: identity.SMTPTransport{
		SMTPFields: identity.SMTPFields{Host: host, Port: n, From: c.From, Username: c.User, MinimumTLS: "1.2"},
		Password:   c.Password,
	}}
	if c.SMTPCA != "" {
		m.roots = x509.NewCertPool()
		certs, e := os.ReadFile(c.SMTPCA)
		if e != nil || !m.roots.AppendCertsFromPEM(certs) {
			return nil, errors.New("invalid FLINT_SMTP_CA_FILE")
		}
	}
	return m, nil
}

func (m *SMTP) Defaults() identity.SMTPTransport { return m.defaults }

type translation struct {
	subjects map[string]string
	fullStop string
	expiry   string
}

var translations = map[string]translation{
	"en": {
		subjects: map[string]string{
			"signup": "Confirm your email", "recovery": "Recover your account",
			"email": "Confirm your new address", "changed": "Your email address changed",
			"replaced": "Your passkeys were replaced",
		},
		fullStop: ".",
		expiry:   "Expires %s. If you did not request this, ignore this message.",
	},
	"ja": {
		subjects: map[string]string{
			"signup": "メールアドレスを確認してください", "recovery": "アカウントの復旧手続き",
			"email": "新しいメールアドレスを確認してください", "changed": "メールアドレスが変更されました",
			"replaced": "パスキーが再登録されました",
		},
		fullStop: "。",
		expiry:   "このリンクは %s（UTC）まで有効です。心当たりがない場合は、このメールを破棄してください。",
	},
	"es": {
		subjects: map[string]string{
			"signup": "Confirma tu correo electrónico", "recovery": "Recupera tu cuenta",
			"email": "Confirma tu nueva dirección de correo electrónico", "changed": "Se ha cambiado tu dirección de correo electrónico",
			"replaced": "Se han sustituido tus llaves de acceso",
		},
		fullStop: ".",
		expiry:   "Este enlace caduca el %s. Si no lo has solicitado, ignora este mensaje.",
	},
	"fr": {
		subjects: map[string]string{
			"signup": "Confirmez votre adresse e-mail", "recovery": "Récupérez votre compte",
			"email": "Confirmez votre nouvelle adresse e-mail", "changed": "Votre adresse e-mail a été modifiée",
			"replaced": "Vos clés d’accès ont été remplacées",
		},
		fullStop: ".",
		expiry:   "Ce lien expire le %s. Si vous n’avez pas fait cette demande, ignorez ce message.",
	},
}

// render uses the language stored at enqueue. The verification URL and
// absolute deadline are independent of that choice, even after a retry.
func (m *SMTP) render(msg identity.Message) ([]byte, error) {
	text, ok := translations[msg.Language]
	if !ok {
		text = translations["en"]
	}
	title, ok := text.subjects[msg.Purpose]
	link := msg.Purpose == "signup" || msg.Purpose == "email" || msg.Purpose == "recovery"
	if !ok || link != (msg.Token != "") {
		return nil, identity.ErrInvalid
	}
	body := title + text.fullStop
	if link {
		validity := fmt.Sprintf(text.expiry, msg.Deadline.UTC().Format(time.RFC3339))
		body += "\r\n\r\n" + m.issuer + "/verify-email?purpose=" + msg.Purpose + "#token=" + msg.Token + "\r\n\r\n" + validity
	}
	// Legacy deliveries predate the name snapshot. Keep the envelope
	// sender independent of the administrator's display name.
	name := msg.DisplayName
	if name == "" {
		name = m.defaultDisplayName
	}
	name, err := identity.NormalizeDisplayName(name)
	if err != nil {
		return nil, err
	}
	from := (&stdmail.Address{Name: name, Address: m.from}).String()
	var data bytes.Buffer
	fmt.Fprintf(&data, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", from, msg.Address, time.Now().UTC().Format(time.RFC1123Z), mime.BEncoding.Encode("UTF-8", title))
	w := quotedprintable.NewWriter(&data)
	if _, err := io.WriteString(w, body+"\r\n"); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

// Check the actual resolved address on each connection, including fallback
// addresses. Private relays must be explicitly configured by the operator.
func checkRelay(_ string, address string, _ syscall.RawConn) error {
	dest, err := netip.ParseAddrPort(address)
	if err != nil || !outbound.Public(dest.Addr()) {
		return errors.New("private relay requires operator configuration")
	}
	return nil
}

func (m SMTP) Send(ctx context.Context, msg identity.Message) error {
	cfg := m.defaults
	if msg.Transport != nil {
		cfg = *msg.Transport
	}
	if msg.From != "" {
		m.from = msg.From
	}
	minimum := uint16(tls.VersionTLS12)
	switch cfg.MinimumTLS {
	case "1.2":
	case "1.3":
		minimum = tls.VersionTLS13
	default:
		return identity.ErrInvalid
	}
	data, err := m.render(msg)
	if err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	if cfg.Host != m.defaults.Host || cfg.Port != m.defaults.Port {
		dialer.Control = checkRelay
	}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if msg.Deadline.Before(deadline) {
		deadline = msg.Deadline
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return err
	}
	defer c.Close()
	// Public relays may reject the standard library's default "localhost".
	if _, domain, ok := strings.Cut(m.from, "@"); ok && strings.Contains(domain, ".") {
		if err = c.Hello(domain); err != nil {
			return err
		}
	}
	if err = c.StartTLS(&tls.Config{ServerName: cfg.Host, MinVersion: minimum, RootCAs: m.roots}); err != nil {
		return err
	}
	if cfg.Username != "" {
		if err = c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return err
		}
	}
	if err = c.Mail(m.from); err != nil {
		return err
	}
	if err = c.Rcpt(msg.Address); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(data); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	_ = c.Quit()
	return nil
}
