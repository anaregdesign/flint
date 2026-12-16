package identity_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestSMTPChangesAndDelivery(t *testing.T) {
	f := newLifecycle(t)
	defaults := identity.SMTPTransport{SMTPFields: identity.SMTPFields{
		Host: "mail.example.org", Port: 587, MinimumTLS: "1.2", TLSMode: "starttls", AuthMethod: "plain", Trust: "startup", From: "first@example.org", Username: "startup",
	}, Password: "startup-secret"}
	f.s.DefaultSMTP = defaults
	owner, sid := f.administrator()
	read := func() identity.SMTPView {
		t.Helper()
		tx, a := f.adminTx(sid, "")
		settings, err := a.SMTP()
		f.ok(err)
		f.ok(tx.Commit())
		return settings
	}
	save := func(c identity.SMTPChange) identity.SMTPView {
		t.Helper()
		tx, a := f.adminTx(sid, f.proof(sid, owner, "primary"))
		view, err := a.SetSMTP(c)
		f.ok(err)
		f.ok(tx.Commit())
		if got := read(); got != view || got.Version == c.Version {
			t.Fatal("inconsistent saved settings")
		}
		return view
	}
	v := read()
	if !v.HasPassword || v.Overridden || v.SMTPFields != defaults.SMTPFields {
		t.Fatal("bad startup view")
	}
	edit := identity.SMTPChange{SMTPFields: v.SMTPFields, Version: v.Version, PasswordAction: "keep", ClientCertAction: "clear"}
	_, a := f.adminTx(sid, "")
	if _, err := a.SetSMTP(edit); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("write without step-up")
	}
	edit.DisplayName = "Notices"
	edit.From = "sender@example.net"
	first := save(edit)
	raw, err := f.s.Store.Get(f.ctx, "smtp")
	f.ok(err)
	if bytes.Contains(raw.Data, []byte(defaults.Password)) {
		t.Fatal("copied file secret")
	}
	f.s.DefaultSMTP.Host = "different.example.org"
	if read().HasPassword {
		t.Fatal("kept a password after the operator changed the startup host")
	}
	f.s.DefaultSMTP.Host = defaults.Host
	f.s.DefaultSMTP.Password = "rotated-startup-secret"
	msg := f.request("signup", address)
	if msg.Transport.Password != f.s.DefaultSMTP.Password || msg.From != edit.From || msg.DisplayName != "Notices" {
		t.Fatal("startup secret or sender not resolved")
	}
	proof := f.proof(sid, owner, "primary")
	reject := func(c identity.SMTPChange, expect error) {
		t.Helper()
		_, actor := f.adminTx(sid, proof)
		if _, err := actor.SetSMTP(c); !errors.Is(err, expect) {
			t.Fatalf("unexpected result %v", err)
		}
	}
	reject(edit, identity.ErrConflict)
	edit.Version = first.Version
	for _, alter := range []func(*identity.SMTPChange){
		func(c *identity.SMTPChange) { c.Host = "another.example.net" },
		func(c *identity.SMTPChange) { c.Port++ },
		func(c *identity.SMTPChange) { c.Username = "other" },
		func(c *identity.SMTPChange) { c.Password = "change" },
		func(c *identity.SMTPChange) { c.PasswordAction = "reset" },
		func(c *identity.SMTPChange) { c.PasswordAction = "clear" },
		func(c *identity.SMTPChange) { c.PasswordAction = "replace" },
		func(c *identity.SMTPChange) { c.MinimumTLS = "none" },
		func(c *identity.SMTPChange) { c.TLSMode = "off" },
		func(c *identity.SMTPChange) { c.AuthMethod = "unknown" },
		func(c *identity.SMTPChange) { c.Trust = "insecure" },
		func(c *identity.SMTPChange) { c.Trust = "system" },
		func(c *identity.SMTPChange) { c.TLSMode = "implicit" },
		func(c *identity.SMTPChange) { c.ClientCertAction = "keep" },
		func(c *identity.SMTPChange) { c.ClientCertAction = "invalid" },
		func(c *identity.SMTPChange) { c.ClientKeyPEM = "discard" },
		func(c *identity.SMTPChange) { c.From = "user@example.org\r\nBcc: other@example.org" },
		func(c *identity.SMTPChange) { c.DisplayName = "bad\n" },
		func(c *identity.SMTPChange) {
			c.PasswordAction = "clear"
			c.Username = ""
			c.Host = "http://example.org"
		},
		func(c *identity.SMTPChange) { c.Port = 65536 },
		func(c *identity.SMTPChange) { c.PasswordAction = "replace"; c.Password = strings.Repeat("a", 1025) },
	} {
		bad := edit
		alter(&bad)
		reject(bad, identity.ErrInvalid)
	}
	if read() != first {
		t.Fatal("invalid input mutated settings")
	}
	f.ok(f.s.RequestLink(f.ctx, "signup", "next@example.org", "", ""))
	edit.Host, edit.Username, edit.MinimumTLS = "relay.example.net", "new-user", "1.3"
	edit.DisplayName, edit.From = "New Name", "new@example.org"
	edit.PasswordAction, edit.Password = "replace", "admin-replacement"
	second := save(edit)
	msg = f.delivered("signup")
	if msg.DisplayName != first.DisplayName || msg.From != first.From || msg.Transport.Password != edit.Password || msg.Transport.Host != edit.Host || msg.Transport.MinimumTLS != "1.3" {
		t.Fatal("incorrect snapshot or live transport")
	}
	body, err := json.Marshal([]any{msg, second})
	f.ok(err)
	if bytes.Contains(body, []byte(edit.Password)) {
		t.Fatal("password in output")
	}
	queued, err := json.Marshal(msg)
	f.ok(err)
	if bytes.Contains(queued, []byte(edit.Username)) {
		t.Fatal("credentials in queued message")
	}
	edit.PasswordAction, edit.Password, edit.Version = "keep", "", second.Version
	third := save(edit)
	edit.PasswordAction, edit.Username, edit.Version = "clear", "", third.Version
	cleared := save(edit)
	if cleared.HasPassword || !cleared.Overridden {
		t.Fatal("did not clear credentials")
	}
	if m := f.request("signup", "clear@example.org"); m.Transport.Username != "" || m.Transport.Password != "" {
		t.Fatal("unexpected startup credential fallback")
	}
	reset := save(identity.SMTPChange{Version: cleared.Version, PasswordAction: "reset"})
	if reset.Overridden || !reset.HasPassword || reset.Version == v.Version || reset.SMTPFields != v.SMTPFields {
		t.Fatal("incorrect reset")
	}
}

func TestSMTPCertificateChanges(t *testing.T) {
	f := newLifecycle(t)
	owner, sid := f.administrator()
	pair := func(ca bool) (string, string) {
		t.Helper()
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		f.ok(err)
		cert := &x509.Certificate{
			SerialNumber: big.NewInt(1), BasicConstraintsValid: true, IsCA: ca,
			NotBefore: f.now.Add(-time.Minute), NotAfter: f.now.Add(5 * time.Minute),
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, priv)
		f.ok(err)
		key, err := x509.MarshalPKCS8PrivateKey(priv)
		f.ok(err)
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
			string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))
	}
	ca, wrongKey := pair(true)
	cert, key := pair(false)
	read := func() identity.SMTPView {
		t.Helper()
		tx, a := f.adminTx(sid, "")
		v, err := a.SMTP()
		f.ok(err)
		f.ok(tx.Commit())
		return v
	}
	save := func(c identity.SMTPChange) identity.SMTPView {
		t.Helper()
		tx, a := f.adminTx(sid, f.proof(sid, owner, "primary"))
		v, err := a.SetSMTP(c)
		f.ok(err)
		f.ok(tx.Commit())
		if read() != v {
			t.Fatal("saved projection differs")
		}
		return v
	}

	// A previously stored SMTP record has no trust, mode or method fields.
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create("smtp", json.RawMessage(`{"Revision":"old","Override":{"host":"smtp.example.org","port":587,"minimum_tls":"1.2","username":"alice","from":"alice@example.org"},"Secret":"initial"}`), time.Time{}))
	f.ok(tx.Commit())
	legacy := read()
	if !legacy.HasPassword || legacy.HasClientCert || legacy.TLSMode != "starttls" || legacy.AuthMethod != "plain" || legacy.Trust != "startup" {
		t.Fatal("legacy SMTP settings changed")
	}
	f.ok(f.s.RequestLink(f.ctx, "signup", "queued@example.org", "", ""))
	edit := identity.SMTPChange{SMTPFields: legacy.SMTPFields, Version: legacy.Version,
		PasswordAction: "replace", Password: "app-secret", ClientCertAction: "replace",
		CAPEM: ca, ClientCertPEM: cert, ClientKeyPEM: key}
	edit.Port, edit.TLSMode, edit.Trust, edit.AuthMethod = 465, "implicit", "custom", "login"
	edit.From = "new@example.org"
	v := save(edit)
	if !v.HasClientCert || !v.HasPassword {
		t.Fatal("credentials not saved")
	}
	m := f.delivered("signup")
	want := identity.SMTPTransport{SMTPFields: edit.SMTPFields, Password: edit.Password, CAPEM: ca, ClientCertPEM: cert, ClientKeyPEM: key}
	if m.From != legacy.From || m.Transport == nil || *m.Transport != want {
		t.Fatal("wrong lease or queued sender")
	}
	body, err := json.Marshal([]any{v, m, m.Transport})
	f.ok(err)
	if bytes.Contains(body, []byte("-----BEGIN")) || bytes.Contains(body, []byte(edit.Password)) {
		t.Fatal("serialized SMTP secrets")
	}

	keep := identity.SMTPChange{SMTPFields: v.SMTPFields, Version: v.Version, PasswordAction: "keep", ClientCertAction: "keep"}
	proof := f.proof(sid, owner, "primary")
	for _, change := range []func(*identity.SMTPChange){
		func(c *identity.SMTPChange) { c.CAPEM = ca; c.ClientCertAction = "clear" },
		func(c *identity.SMTPChange) { c.CAPEM = ca; c.PasswordAction, c.Username = "clear", "" },
		func(c *identity.SMTPChange) {
			c.ClientCertAction, c.ClientKeyPEM, c.ClientCertPEM = "replace", wrongKey, cert
		},
		func(c *identity.SMTPChange) { c.ClientCertAction, c.ClientCertPEM = "replace", cert },
		func(c *identity.SMTPChange) { c.ClientKeyPEM = key },
		func(c *identity.SMTPChange) { c.PasswordAction, c.Username = "clear", ""; c.Trust = "system" },
		func(c *identity.SMTPChange) { c.PasswordAction, c.Username = "clear", ""; c.TLSMode = "starttls" },
		func(c *identity.SMTPChange) {
			c.PasswordAction, c.Username = "clear", ""
			c.ClientCertAction = "clear"
			c.Port++
		},
		func(c *identity.SMTPChange) { *c = edit; c.Version = v.Version; c.CAPEM = "malformed" },
		func(c *identity.SMTPChange) { *c = edit; c.Version = v.Version; c.Trust = "system" },
		func(c *identity.SMTPChange) {
			*c = identity.SMTPChange{Version: v.Version, PasswordAction: "reset", ClientKeyPEM: key}
		},
	} {
		bad := keep
		change(&bad)
		_, a := f.adminTx(sid, proof)
		if _, err := a.SetSMTP(bad); !errors.Is(err, identity.ErrInvalid) {
			t.Fatalf("invalid edit returned %v", err)
		}
	}
	if read() != v {
		t.Fatal("rejected edit modified settings")
	}
	keep.Username, keep.PasswordAction = "", "clear"
	mtls := save(keep)
	want.Username, want.Password = "", ""
	if mtls.HasPassword || !mtls.HasClientCert || *f.request("signup", "cert@example.org").Transport != want {
		t.Fatal("client certificate not independent from password")
	}
	keep.Version, keep.Trust, keep.ClientCertAction = mtls.Version, "system", "clear"
	cleared := save(keep)
	msg := f.request("signup", "system@example.org")
	if cleared.HasClientCert || msg.Transport.ClientCertPEM != "" || msg.Transport.ClientKeyPEM != "" || msg.Transport.CAPEM != "" {
		t.Fatal("cleared material retained")
	}
	edit.Version = cleared.Version
	replaced := save(edit)
	f.now = f.now.Add(6 * time.Minute)
	if read() != replaced {
		t.Fatal("cannot inspect expired settings")
	}
	reset := save(identity.SMTPChange{Version: replaced.Version, PasswordAction: "reset"})
	if reset.HasClientCert || reset.HasPassword || reset.Trust != "startup" || reset.Overridden {
		t.Fatal("reset retained material")
	}
}
