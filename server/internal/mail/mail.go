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
	"net/smtp"
	"os"
	"time"

	"github.com/anaregdesign/flint/server/internal/config"
	"github.com/anaregdesign/flint/server/internal/identity"
)

type SMTP struct {
	address, host, from, user, password, issuer, defaultDisplayName string
	roots                                                           *x509.CertPool
}

func New(c config.Runtime) (*SMTP, error) {
	host, _, err := net.SplitHostPort(c.SMTPAddr)
	if err != nil {
		return nil, errors.New("invalid SMTP address")
	}
	m := &SMTP{address: c.SMTPAddr, host: host, from: c.From, user: c.User, password: c.Password, issuer: c.Issuer, defaultDisplayName: c.RPName}
	if c.SMTPCA != "" {
		m.roots = x509.NewCertPool()
		certs, e := os.ReadFile(c.SMTPCA)
		if e != nil || !m.roots.AppendCertsFromPEM(certs) {
			return nil, errors.New("invalid FLINT_SMTP_CA_FILE")
		}
	}
	return m, nil
}

// render uses the language stored at enqueue. The verification URL and
// absolute deadline are independent of that choice, even after a retry.
func (m *SMTP) render(msg identity.Message) ([]byte, error) {
	subjects := map[string][2]string{
		"signup":   {"Confirm your email", "メールアドレスを確認してください"},
		"recovery": {"Recover your account", "アカウントの復旧手続き"},
		"email":    {"Confirm your new address", "新しいメールアドレスを確認してください"},
		"changed":  {"Your email address changed", "メールアドレスが変更されました"},
		"replaced": {"Your passkeys were replaced", "パスキーが再登録されました"},
	}
	titles, ok := subjects[msg.Purpose]
	link := msg.Purpose == "signup" || msg.Purpose == "email" || msg.Purpose == "recovery"
	if !ok || link != (msg.Token != "") {
		return nil, identity.ErrInvalid
	}
	title, body := titles[0], titles[0]+"."
	date := msg.Deadline.UTC().Format(time.RFC3339)
	validity := "Expires " + date + ". If you did not request this, ignore this message."
	if msg.Language == "ja" {
		title, body = titles[1], titles[1]+"。"
		validity = "このリンクは " + date + "（UTC）まで有効です。心当たりがない場合は、このメールを破棄してください。"
	}
	if link {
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

func (m *SMTP) Send(ctx context.Context, msg identity.Message) error {
	data, err := m.render(msg)
	if err != nil {
		return err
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
	if _, err = w.Write(data); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	_ = c.Quit()
	return nil
}
