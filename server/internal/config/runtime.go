package config

import (
	"crypto/tls"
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

	"github.com/anaregdesign/flint/server/internal/identity"
)

// Runtime is the complete deployment input. Secret material is read through
// file references so rotating it never requires an image rebuild.
type Runtime struct {
	RestoreCheckpoint           string
	InvitationOnly, LoginAlerts bool
	SupportURL, ManagementToken string
	ExternalConfig              []byte
	Config
	Issuer, History, PreviousHistory, RPName, Listen, WebDir         string
	TLS                                                              tls.Certificate
	FlashlightURL, FlashlightDatabase, CAFile, CertFile, KeyFile     string
	ClientsFile, KeysFile                                            string
	DataKey                                                          []byte
	OperatorToken, MetricsToken                                      string
	SignupPaused                                                     bool
	SendCooldown                                                     time.Duration
	SendLimit, RecoveryReserve                                       int
	SMTPAddr, From, User, Password, SMTPCA                           string
	CodeTTL, FlowTTL, IDTokenTTL, AccessTokenTTL                     time.Duration
	LinkTTL, GrantTTL, ChallengeTTL, ProofTTL                        time.Duration
	AuditTTL, ReceiptTTL, NotificationTTL, RetryInterval, RateWindow time.Duration
	RateLimit, MaxKeys                                               int
}

func LoadRuntime() (Runtime, error) {
	return runtimeSettings(os.Args[1:], os.LookupEnv)
}

// LoadFlashlightDatabase resolves the same database for standalone storage checks.
func LoadFlashlightDatabase() (string, error) {
	return flashlightDatabase(os.LookupEnv)
}

// Flashlight uses canonical Hitch Keyspace names for databases.
var databaseName = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._/-]{0,63}$`)

func flashlightDatabase(lookup lookupEnv) (string, error) {
	name, set := lookup("FLINT_FLASHLIGHT_DATABASE")
	if !set {
		return "flint", nil
	}
	if !databaseName.MatchString(name) {
		return "", errors.New("FLINT_FLASHLIGHT_DATABASE must be a canonical Flashlight database name")
	}
	return name, nil
}

func runtimeSettings(args []string, lookup lookupEnv) (Runtime, error) {
	cfg, err := parse(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	c := Runtime{Config: cfg}
	c.FlashlightDatabase, err = flashlightDatabase(lookup)
	if err != nil {
		return Runtime{}, err
	}
	var cert, key, data, operator, collector, password string
	for _, v := range []struct {
		name string
		dst  *string
	}{
		{"ISSUER", &c.Issuer}, {"HISTORY", &c.History}, {"RP_NAME", &c.RPName}, {"LISTEN", &c.Listen}, {"WEB_DIR", &c.WebDir},
		{"TLS_CERT_FILE", &cert}, {"TLS_KEY_FILE", &key}, {"FLASHLIGHT_URL", &c.FlashlightURL}, {"FLASHLIGHT_CA_FILE", &c.CAFile},
		{"FLASHLIGHT_CERT_FILE", &c.CertFile}, {"FLASHLIGHT_KEY_FILE", &c.KeyFile}, {"CLIENTS_FILE", &c.ClientsFile},
		{"SIGNING_KEYS_FILE", &c.KeysFile}, {"DATA_KEY_FILE", &data}, {"OPERATOR_TOKEN_FILE", &operator}, {"METRICS_TOKEN_FILE", &collector},
		{"SMTP_ADDR", &c.SMTPAddr}, {"SMTP_FROM", &c.From},
	} {
		name := "FLINT_" + v.name
		value, ok := lookup(name)
		if !ok || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\n\r") {
			return Runtime{}, fmt.Errorf("%s is required", name)
		}
		*v.dst = value
	}
	if c.RPName, err = identity.NormalizeDisplayName(c.RPName); err != nil {
		return Runtime{}, errors.New("FLINT_RP_NAME must be a valid service display name")
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || "https://"+strings.ToLower(u.Host) != c.Issuer || u.Port() == "443" || strings.HasSuffix(u.Host, ":") || !validPort(u.Port(), true) {
		return Runtime{}, errors.New("FLINT_ISSUER must be a canonical HTTPS origin")
	}
	for name, addr := range map[string]string{"FLINT_LISTEN": c.Listen, "FLINT_SMTP_ADDR": c.SMTPAddr} {
		host, port, e := net.SplitHostPort(addr)
		if e != nil || !validPort(port, false) || (host == "" && name == "FLINT_SMTP_ADDR") {
			return Runtime{}, fmt.Errorf("%s must be host:port", name)
		}
	}
	from, e := mail.ParseAddress(c.From)
	if e != nil || from.Address != c.From {
		return Runtime{}, errors.New("FLINT_SMTP_FROM must be a mailbox")
	}
	for _, setting := range []struct {
		name string
		dst  *time.Duration
	}{
		{"CODE_TTL", &c.CodeTTL}, {"FLOW_TTL", &c.FlowTTL}, {"ID_TOKEN_TTL", &c.IDTokenTTL}, {"ACCESS_TOKEN_TTL", &c.AccessTokenTTL},
		{"LINK_TTL", &c.LinkTTL}, {"GRANT_TTL", &c.GrantTTL}, {"CHALLENGE_TTL", &c.ChallengeTTL}, {"PROOF_TTL", &c.ProofTTL},
		{"AUDIT_TTL", &c.AuditTTL}, {"RECEIPT_TTL", &c.ReceiptTTL}, {"NOTIFICATION_TTL", &c.NotificationTTL},
		{"RETRY_INTERVAL", &c.RetryInterval}, {"RATE_WINDOW", &c.RateWindow}, {"SEND_COOLDOWN", &c.SendCooldown},
	} {
		*setting.dst, err = sessionDuration("FLINT_"+setting.name, lookup)
		if err != nil {
			return Runtime{}, err
		}
	}
	for _, setting := range []struct {
		name     string
		dst      *int
		min, max int
	}{{"FLINT_SEND_LIMIT", &c.SendLimit, 2, 1000000}, {"FLINT_RECOVERY_RESERVE", &c.RecoveryReserve, 1, 999999},
		{"FLINT_RATE_LIMIT", &c.RateLimit, 1, 1000000}, {"FLINT_MAX_KEYS", &c.MaxKeys, 2, 12}} {
		value, _ := lookup(setting.name)
		n, err := strconv.Atoi(value)
		if err != nil || n < setting.min || n > setting.max {
			return Runtime{}, fmt.Errorf("%s must be within [%d,%d]", setting.name, setting.min, setting.max)
		}
		*setting.dst = n
	}
	if c.RecoveryReserve >= c.SendLimit {
		return Runtime{}, errors.New("FLINT_RECOVERY_RESERVE must be below FLINT_SEND_LIMIT")
	}
	paused, _ := lookup("FLINT_SIGNUP_PAUSED")
	if paused != "true" && paused != "false" {
		return Runtime{}, errors.New("FLINT_SIGNUP_PAUSED must be true or false")
	}
	c.SignupPaused = paused == "true"
	if c.ReceiptTTL < time.Minute {
		return Runtime{}, errors.New("FLINT_RECEIPT_TTL must cover reconciliation (at least 1m)")
	}
	c.PreviousHistory, _ = lookup("FLINT_PREVIOUS_HISTORY")
	if c.History == c.PreviousHistory || strings.TrimSpace(c.History) != c.History || strings.TrimSpace(c.PreviousHistory) != c.PreviousHistory || strings.ContainsAny(c.PreviousHistory, "\r\n") {
		return Runtime{}, errors.New("FLINT_HISTORY and FLINT_PREVIOUS_HISTORY must be distinct and unpadded")
	}
	c.User, _ = lookup("FLINT_SMTP_USER")
	c.SMTPCA, _ = lookup("FLINT_SMTP_CA_FILE")
	password, _ = lookup("FLINT_SMTP_PASSWORD_FILE")
	if password != "" || c.User != "" {
		b, e := os.ReadFile(password)
		if e != nil || len(strings.TrimSpace(string(b))) == 0 || c.User == "" {
			return Runtime{}, errors.New("configure FLINT_SMTP_USER and FLINT_SMTP_PASSWORD_FILE together")
		}
		c.Password = strings.TrimRight(string(b), "\r\n")
	}
	c.TLS, err = tls.LoadX509KeyPair(cert, key)
	if err != nil || c.TLS.Leaf == nil || c.TLS.Leaf.VerifyHostname(u.Hostname()) != nil || time.Now().Before(c.TLS.Leaf.NotBefore) || !time.Now().Before(c.TLS.Leaf.NotAfter) {
		return Runtime{}, errors.New("invalid FLINT_TLS_CERT_FILE or FLINT_TLS_KEY_FILE for issuer")
	}
	c.DataKey, err = keyFile(data)
	if err != nil {
		return Runtime{}, errors.New("invalid FLINT_DATA_KEY_FILE")
	}
	secret, err := keyFile(operator)
	if err != nil || string(secret) == string(c.DataKey) {
		return Runtime{}, errors.New("FLINT_OPERATOR_TOKEN_FILE must contain an independent secret")
	}
	c.OperatorToken = base64.RawURLEncoding.EncodeToString(secret)
	monitor, err := keyFile(collector)
	if err != nil || string(monitor) == string(secret) || string(monitor) == string(c.DataKey) {
		return Runtime{}, errors.New("FLINT_METRICS_TOKEN_FILE must contain an independent secret")
	}
	c.MetricsToken = base64.RawURLEncoding.EncodeToString(monitor)
	for key, dst := range map[string]*bool{"FLINT_INVITATION_ONLY": &c.InvitationOnly, "FLINT_LOGIN_ALERTS": &c.LoginAlerts} {
		if v, ok := lookup(key); ok {
			if v != "true" && v != "false" {
				return Runtime{}, fmt.Errorf("%s must be true or false", key)
			}
			*dst = v == "true"
		}
	}
	if v, ok := lookup("FLINT_SUPPORT_URL"); ok {
		u, e := url.Parse(v)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(v) > 2048 || !validPort(u.Port(), true) || strings.ContainsAny(v, " \\") {
			return Runtime{}, errors.New("FLINT_SUPPORT_URL must be an HTTPS URL")
		}
		c.SupportURL = v
	}
	if path, ok := lookup("FLINT_EXTERNAL_OIDC_FILE"); ok {
		b, e := os.ReadFile(path)
		if e != nil || len(b) == 0 || len(b) > 65536 {
			return Runtime{}, errors.New("invalid FLINT_EXTERNAL_OIDC_FILE")
		}
		c.ExternalConfig = b
	}
	if path, ok := lookup("FLINT_MANAGEMENT_TOKEN_FILE"); ok {
		b, e := keyFile(path)
		if e != nil || string(b) == string(c.DataKey) || string(b) == string(secret) || string(b) == string(monitor) {
			return Runtime{}, errors.New("FLINT_MANAGEMENT_TOKEN_FILE must contain an independent secret")
		}
		c.ManagementToken = base64.RawURLEncoding.EncodeToString(b)
	}
	if path, set := lookup("FLINT_RESTORE_CHECKPOINT_FILE"); set {
		proof, e := keyFile(path)
		if e != nil || c.PreviousHistory == "" {
			return Runtime{}, errors.New("FLINT_RESTORE_CHECKPOINT_FILE requires a valid checkpoint and FLINT_PREVIOUS_HISTORY")
		}
		c.RestoreCheckpoint = base64.RawURLEncoding.EncodeToString(proof)
	}
	return c, nil
}
func validPort(p string, optional bool) bool {
	if optional && p == "" {
		return true
	}
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == p
}
func keyFile(path string) ([]byte, error) {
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
