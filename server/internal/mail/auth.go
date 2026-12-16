package mail

import (
	"errors"
	"net/smtp"
	"slices"
	"strings"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func authenticate(c *smtp.Client, cfg identity.SMTPTransport) error {
	if cfg.Username == "" && cfg.Password == "" {
		return nil
	}
	if cfg.Username == "" || cfg.Password == "" {
		return identity.ErrInvalid
	}
	var auth smtp.Auth
	var mechanism string
	switch cfg.AuthMethod {
	case "", "plain":
		mechanism = "PLAIN"
		auth = smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)
	case "login":
		mechanism = "LOGIN"
		auth = &loginAuth{host: cfg.Host, replies: []string{cfg.Username, cfg.Password}}
	default:
		return identity.ErrInvalid
	}
	// Use the post-TLS EHLO extensions. A relay can withdraw AUTH during
	// STARTTLS, in which case net/smtp's ServerInfo.Auth can still be stale.
	ok, methods := c.Extension("AUTH")
	if !ok || !slices.Contains(strings.Fields(strings.ToUpper(methods)), mechanism) {
		return errors.New("relay does not offer the configured SMTP authentication method")
	}
	if err := c.Auth(auth); err != nil {
		// An untrusted error response could quote credentials.
		return errors.New("SMTP authentication failed")
	}
	return nil
}

type loginAuth struct {
	host    string
	replies []string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS || server.Name != a.host {
		return "", nil, errors.New("LOGIN requires TLS to the configured relay")
	}
	return "LOGIN", nil, nil
}

// LOGIN uses two challenges, regardless of the language of the prompts.
func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more != (len(a.replies) != 0) {
		return nil, errors.New("unexpected LOGIN exchange")
	}
	if !more {
		return nil, nil
	}
	reply := a.replies[0]
	a.replies = a.replies[1:]
	return []byte(reply), nil
}
