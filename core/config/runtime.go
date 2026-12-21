// Package config validates environment settings shared across Flint roles.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

type Lookup func(string) (string, bool)

// Runtime contains the issuer and storage settings plus the defaults used
// for delivery. Only the Worker loads startup SMTP credentials.
type Runtime struct {
	Issuer, History, RPName                            string
	CarabinerURL, Namespace, CAFile, CertFile, KeyFile string
	ClientsFile, KeysFile                              string
	DataKey                                            []byte
	IDTokenTTL, ReceiptTTL, NotificationTTL            time.Duration
	InvitationOnly                                     bool
	SMTPAddr, From, User, Password, SMTPCA             string
}

// Restrict the syntax before parsing so fractional input cannot round to a whole second.
var wholeSeconds = regexp.MustCompile(`^[+]?([0-9]+[hms])+$`)

func Duration(name string, lookup Lookup) (time.Duration, error) {
	raw, ok := lookup(name)
	if !ok {
		return 0, fmt.Errorf("%s is required", name)
	}
	if wholeSeconds.MatchString(raw) {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%s must be a positive duration in integer h, m or s units", name)
}

// LoadNamespace resolves the logical issuer name for standalone checks.
func LoadNamespace() (string, error) {
	return loadNamespace(os.LookupEnv)
}

// Both products must accept the name. The longer prefix "flashlight."
// leaves 53 ASCII bytes in a 64-byte Hitch Keyspace.
var validNamespace = regexp.MustCompile(`^[a-z][a-z0-9-]{0,52}$`)

func ValidNamespace(value string) bool { return validNamespace.MatchString(value) }

func loadNamespace(lookup Lookup) (string, error) {
	name, ok := lookup("FLINT_NAMESPACE")
	if !ok || !ValidNamespace(name) {
		return "", errors.New("FLINT_NAMESPACE must be a lowercase Namespace of 1 to 53 ASCII bytes")
	}
	return name, nil
}

type setting struct {
	name string
	dst  *string
}

func required(lookup Lookup, fields ...setting) error {
	for _, field := range fields {
		name := "FLINT_" + field.name
		value, ok := lookup(name)
		if !ok || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\n\r") {
			return fmt.Errorf("%s is required", name)
		}
		*field.dst = value
	}
	return nil
}

// Storage reads only the inputs needed by a standalone checkpoint.
func Storage(args []string, lookup Lookup) (Runtime, error) {
	if len(args) != 0 {
		return Runtime{}, errors.New("Flint accepts no command-line arguments")
	}
	var c Runtime
	var data string
	name, err := loadNamespace(lookup)
	if err != nil {
		return Runtime{}, err
	}
	c.Namespace = name
	if err := required(lookup, setting{"CARABINER_URL", &c.CarabinerURL}, setting{"CARABINER_CA_FILE", &c.CAFile},
		setting{"FLASHLIGHT_CERT_FILE", &c.CertFile}, setting{"FLASHLIGHT_KEY_FILE", &c.KeyFile}, setting{"DATA_KEY_FILE", &data}); err != nil {
		return Runtime{}, err
	}
	if !ValidOrigin(c.CarabinerURL) {
		return Runtime{}, errors.New("FLINT_CARABINER_URL requires an HTTPS origin")
	}
	c.DataKey, err = KeyFile(data)
	if err != nil {
		return Runtime{}, errors.New("invalid FLINT_DATA_KEY_FILE")
	}
	return c, nil
}

// Issuer adds the settings required for offline policy reconciliation and
// guarded writes on all roles.
func Issuer(args []string, lookup Lookup) (Runtime, error) {
	c, err := Storage(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	if err := required(lookup, setting{"ISSUER", &c.Issuer}, setting{"HISTORY", &c.History},
		setting{"CLIENTS_FILE", &c.ClientsFile}, setting{"SIGNING_KEYS_FILE", &c.KeysFile}); err != nil {
		return Runtime{}, err
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || "https://"+strings.ToLower(u.Host) != c.Issuer || u.Port() == "443" || strings.HasSuffix(u.Host, ":") || !ValidPort(u.Port(), true) {
		return Runtime{}, errors.New("FLINT_ISSUER must be a canonical HTTPS origin")
	}
	if strings.TrimSpace(c.History) != c.History {
		return Runtime{}, errors.New("FLINT_HISTORY must be unpadded")
	}
	c.IDTokenTTL, err = Duration("FLINT_ID_TOKEN_TTL", lookup)
	if err != nil {
		return Runtime{}, err
	}
	c.ReceiptTTL, err = Duration("FLINT_RECEIPT_TTL", lookup)
	if err != nil || c.ReceiptTTL < time.Minute {
		return Runtime{}, errors.New("FLINT_RECEIPT_TTL must cover reconciliation (at least 1m)")
	}
	return c, nil
}

// Replica adds the policy and mail defaults needed by Server and Worker.
// Restore evidence has no meaning in a serving process.
func Replica(args []string, lookup Lookup) (Runtime, error) {
	c, err := Issuer(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	for _, name := range []string{"FLINT_PREVIOUS_HISTORY", "FLINT_RESTORE_CHECKPOINT_FILE"} {
		if _, set := lookup(name); set {
			return Runtime{}, fmt.Errorf("%s is only accepted by flint-init", name)
		}
	}
	if err := required(lookup, setting{"RP_NAME", &c.RPName}, setting{"SMTP_ADDR", &c.SMTPAddr}, setting{"SMTP_FROM", &c.From}); err != nil {
		return Runtime{}, err
	}
	if c.RPName, err = identity.NormalizeDisplayName(c.RPName); err != nil {
		return Runtime{}, errors.New("FLINT_RP_NAME must be a valid service display name")
	}
	from, err := mail.ParseAddress(c.From)
	if err != nil || from.Address != c.From {
		return Runtime{}, errors.New("FLINT_SMTP_FROM must be a mailbox")
	}
	c.User, _ = lookup("FLINT_SMTP_USER")
	if _, err := c.SMTPDefaults(); err != nil {
		return Runtime{}, err
	}
	c.NotificationTTL, err = Duration("FLINT_NOTIFICATION_TTL", lookup)
	if err != nil {
		return Runtime{}, err
	}
	if v, ok := lookup("FLINT_INVITATION_ONLY"); ok {
		if v != "true" && v != "false" {
			return Runtime{}, errors.New("FLINT_INVITATION_ONLY must be true or false")
		}
		c.InvitationOnly = v == "true"
	}
	return c, nil
}

// SMTPDefaults projects the same public transport settings for administration
// and delivery. Startup authentication is validated when the Worker opens.
func (c Runtime) SMTPDefaults() (identity.SMTPTransport, error) {
	host, port, err := net.SplitHostPort(c.SMTPAddr)
	if err != nil || host == "" || !ValidPort(port, false) {
		return identity.SMTPTransport{}, errors.New("FLINT_SMTP_ADDR must be host:port")
	}
	n, _ := strconv.Atoi(port)
	return identity.SMTPTransport{
		SMTPFields: identity.SMTPFields{Host: host, Port: n, From: c.From, Username: c.User,
			MinimumTLS: "1.2", TLSMode: "starttls", Trust: "startup", AuthMethod: "plain"},
		Password: c.Password,
	}, nil
}

func LoadWorkerBase() (Runtime, error) {
	return workerSettings(os.Args[1:], os.LookupEnv)
}

func workerSettings(args []string, lookup Lookup) (Runtime, error) {
	c, err := Replica(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	c.SMTPCA, _ = lookup("FLINT_SMTP_CA_FILE")
	password, _ := lookup("FLINT_SMTP_PASSWORD_FILE")
	if password != "" || c.User != "" {
		b, e := os.ReadFile(password)
		if e != nil || len(strings.TrimSpace(string(b))) == 0 || c.User == "" {
			return Runtime{}, errors.New("configure FLINT_SMTP_USER and FLINT_SMTP_PASSWORD_FILE together")
		}
		c.Password = strings.TrimRight(string(b), "\r\n")
	}
	return c, nil
}

func ValidPort(p string, optional bool) bool {
	if optional && p == "" {
		return true
	}
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == p
}
func KeyFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 32 {
		return nil, errors.New("expected 32 bytes")
	}
	return key, nil
}

// WakeToken is shared only by a Server and its own Worker service.
func WakeToken(lookup Lookup, dataKey []byte) (string, error) {
	path, _ := lookup("FLINT_WAKE_TOKEN_FILE")
	key, err := KeyFile(path)
	if err != nil || string(key) == string(dataKey) {
		return "", errors.New("FLINT_WAKE_TOKEN_FILE must contain an independent secret")
	}
	return base64.RawURLEncoding.EncodeToString(key), nil
}
