// Package mail sends the committed notification outbox over verified STARTTLS.
package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"time"

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/identity"
)

type SMTP struct {
	address, host, from, user, password, issuer string
	roots                                       *x509.CertPool
}

func New(c config.Runtime) (*SMTP, error) {
	host, _, err := net.SplitHostPort(c.SMTPAddr)
	if err != nil {
		return nil, errors.New("invalid SMTP address")
	}
	m := &SMTP{address: c.SMTPAddr, host: host, from: c.From, user: c.User, password: c.Password, issuer: c.Issuer}
	if c.SMTPCA != "" {
		m.roots = x509.NewCertPool()
		certs, e := os.ReadFile(c.SMTPCA)
		if e != nil || !m.roots.AppendCertsFromPEM(certs) {
			return nil, errors.New("invalid FLINT_SMTP_CA_FILE")
		}
	}
	return m, nil
}
func (m *SMTP) Send(ctx context.Context, msg identity.Message) error {
	title := map[string]string{"signup": "Confirm your email", "recovery": "Recover your account", "email": "Confirm your new address", "changed": "Your email address changed", "replaced": "Your passkeys were replaced"}[msg.Purpose]
	if title == "" {
		return identity.ErrInvalid
	}
	body := title + "."
	if msg.Token != "" {
		body += "\r\n\r\n" + m.issuer + "/verify-email?purpose=" + msg.Purpose + "#token=" + msg.Token + "\r\n\r\nExpires " + msg.Deadline.UTC().Format(time.RFC3339) + ". If you did not request this, ignore this message."
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", m.address)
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
	c, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return err
	}
	defer c.Close()
	if err = c.StartTLS(&tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12, RootCAs: m.roots}); err != nil {
		return err
	}
	if m.user != "" {
		if err = c.Auth(smtp.PlainAuth("", m.user, m.password, m.host)); err != nil {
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
	if _, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nDate: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s\r\n", m.from, msg.Address, time.Now().UTC().Format(time.RFC1123Z), title, body); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	_ = c.Quit()
	return nil
}
