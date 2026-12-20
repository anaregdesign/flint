// Package mail sends the committed notification outbox over verified TLS.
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
	"github.com/anaregdesign/flint/server/internal/smtptls"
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
		SMTPFields: identity.SMTPFields{
			Host: host, Port: n, From: c.From, Username: c.User, MinimumTLS: "1.2",
			TLSMode: "starttls", Trust: "startup", AuthMethod: "plain",
		},
		Password: c.Password,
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
	alert    string
}

var translations = map[string]translation{
	"en": {
		subjects: map[string]string{
			"login":  "New sign-in to your account",
			"signup": "Confirm your email", "recovery": "Recover your account",
			"email": "Confirm your new address", "changed": "Your email address changed",
			"replaced":          "Your passkeys were replaced",
			"key-added":         "A passkey was added to your account",
			"key-removed":       "A passkey was removed from your account",
			"recovery-locked":   "Email recovery was turned off",
			"recovery-unlocked": "Email recovery was turned on",
			"offline-codes":     "Your recovery codes changed",
			"external-linked":   "An external sign-in was linked",
			"external-unlinked": "An external sign-in was removed",
		},
		fullStop: ".",
		expiry:   "Expires %s. If you did not request this, ignore this message.",
		alert:    "If you do not recognize this change, contact the service operator immediately.",
	},
	"ja": {
		subjects: map[string]string{
			"login":  "アカウントにログインがありました",
			"signup": "メールアドレスを確認してください", "recovery": "アカウントの復旧手続き",
			"email": "新しいメールアドレスを確認してください", "changed": "メールアドレスが変更されました",
			"replaced":          "パスキーが再登録されました",
			"key-added":         "パスキーが追加されました",
			"key-removed":       "パスキーが削除されました",
			"recovery-locked":   "メールによるアカウント復旧が無効になりました",
			"recovery-unlocked": "メールによるアカウント復旧が有効になりました",
			"offline-codes":     "復旧コードが変更されました",
			"external-linked":   "外部アカウントが連携されました",
			"external-unlinked": "外部アカウントの連携が解除されました",
		},
		fullStop: "。",
		expiry:   "このリンクは %s（UTC）まで有効です。心当たりがない場合は、このメールを破棄してください。",
		alert:    "この変更に心当たりがない場合は、すぐにサービスの運営者に連絡してください。",
	},
	"es": {
		subjects: map[string]string{
			"login":  "Nuevo inicio de sesión en tu cuenta",
			"signup": "Confirma tu correo electrónico", "recovery": "Recupera tu cuenta",
			"email": "Confirma tu nueva dirección de correo electrónico", "changed": "Se ha cambiado tu dirección de correo electrónico",
			"replaced":          "Se han sustituido tus llaves de acceso",
			"key-added":         "Se ha añadido una llave de acceso a tu cuenta",
			"key-removed":       "Se ha eliminado una llave de acceso de tu cuenta",
			"recovery-locked":   "Se ha desactivado la recuperación por correo electrónico",
			"recovery-unlocked": "Se ha activado la recuperación por correo electrónico",
			"offline-codes":     "Han cambiado tus códigos de recuperación",
			"external-linked":   "Se vinculó una cuenta externa",
			"external-unlinked": "Se desvinculó una cuenta externa",
		},
		fullStop: ".",
		expiry:   "Este enlace caduca el %s. Si no lo has solicitado, ignora este mensaje.",
		alert:    "Si no reconoces este cambio, ponte en contacto de inmediato con el responsable del servicio.",
	},
	"fr": {
		subjects: map[string]string{
			"login":  "Nouvelle connexion à votre compte",
			"signup": "Confirmez votre adresse e-mail", "recovery": "Récupérez votre compte",
			"email": "Confirmez votre nouvelle adresse e-mail", "changed": "Votre adresse e-mail a été modifiée",
			"replaced":          "Vos clés d’accès ont été remplacées",
			"key-added":         "Une clé d’accès a été ajoutée à votre compte",
			"key-removed":       "Une clé d’accès a été supprimée de votre compte",
			"recovery-locked":   "La récupération par e-mail a été désactivée",
			"recovery-unlocked": "La récupération par e-mail a été activée",
			"offline-codes":     "Vos codes de récupération ont changé",
			"external-linked":   "Un compte externe a été associé",
			"external-unlinked": "Un compte externe a été dissocié",
		},
		fullStop: ".",
		expiry:   "Ce lien expire le %s. Si vous n’avez pas fait cette demande, ignorez ce message.",
		alert:    "Si vous ne reconnaissez pas cette modification, contactez immédiatement le responsable du service.",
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
	} else {
		body += "\r\n\r\n" + text.alert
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

func (m SMTP) dial(ctx context.Context, host string, port int) (net.Conn, error) {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	if host != m.defaults.Host || port != m.defaults.Port {
		dialer.Control = checkRelay
	}
	return dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
}

// Prepare a fresh configuration per delivery. No administrator-selected
// trust anchors or client credentials are shared with other leases.
func (m SMTP) tlsConfig(cfg identity.SMTPTransport, presented *bool) (*tls.Config, error) {
	if cfg.TLSMode != "" && cfg.TLSMode != "starttls" && cfg.TLSMode != "implicit" {
		return nil, identity.ErrInvalid
	}
	t := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	switch cfg.MinimumTLS {
	case "1.2":
	case "1.3":
		t.MinVersion = tls.VersionTLS13
	default:
		return nil, identity.ErrInvalid
	}
	now := time.Now()
	switch cfg.Trust {
	case "", "startup":
		t.RootCAs = m.roots
	case "system":
		// nil uses the host's system roots, even with a startup bundle.
	case "custom":
		roots, err := smtptls.Roots(cfg.CAPEM, now)
		if err != nil {
			return nil, err
		}
		t.RootCAs = roots
	default:
		return nil, identity.ErrInvalid
	}
	if cfg.ClientCertPEM != "" || cfg.ClientKeyPEM != "" {
		cert, err := smtptls.Client(cfg.ClientCertPEM, cfg.ClientKeyPEM, now)
		if err != nil {
			return nil, err
		}
		t.GetClientCertificate = func(req *tls.CertificateRequestInfo) (*tls.Certificate, error) {
			if err := req.SupportsCertificate(&cert); err != nil {
				return nil, err
			}
			*presented = true
			return &cert, nil
		}
	}
	return t, nil
}

func (m SMTP) Send(ctx context.Context, msg identity.Message) error {
	return m.send(ctx, msg, m.dial)
}

func (m SMTP) send(ctx context.Context, msg identity.Message, dial func(context.Context, string, int) (net.Conn, error)) error {
	cfg := m.defaults
	if msg.Transport != nil {
		cfg = *msg.Transport
	}
	if msg.From != "" {
		m.from = msg.From
	}
	var presented bool
	secure, err := m.tlsConfig(cfg, &presented)
	if err != nil {
		return err
	}
	data, err := m.render(msg)
	if err != nil {
		return err
	}
	conn, err := dial(ctx, cfg.Host, cfg.Port)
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
	if cfg.TLSMode == "implicit" {
		// Encrypt the connection before reading even the server greeting.
		conn = tls.Client(conn, secure)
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
	if cfg.TLSMode != "implicit" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("relay does not offer STARTTLS")
		}
		if err = c.StartTLS(secure); err != nil {
			return err
		}
	}
	if secure.GetClientCertificate != nil && !presented {
		return errors.New("relay did not request the configured client certificate")
	}
	if err = authenticate(c, cfg); err != nil {
		return err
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
