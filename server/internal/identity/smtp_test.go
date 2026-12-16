package identity_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestSMTPChangesAndDelivery(t *testing.T) {
	f := newLifecycle(t)
	defaults := identity.SMTPTransport{SMTPFields: identity.SMTPFields{
		Host: "mail.example.org", Port: 587, MinimumTLS: "1.2", From: "first@example.org", Username: "startup",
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
	edit := identity.SMTPChange{SMTPFields: v.SMTPFields, Version: v.Version, PasswordAction: "keep"}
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
