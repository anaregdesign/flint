package config

import (
	"crypto/tls"

	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	shared "github.com/anaregdesign/flint/core/config"
)

type Runtime struct {
	HealthAddr          string
	Document, Publisher shared.ClientIdentity
	shared.Runtime
	Config
	LoginAlerts                               bool
	SupportURL, ManagementToken               string
	ExternalConfig                            []byte
	Listen, WebDir                            string
	TLS                                       tls.Certificate
	OperatorToken, MetricsToken               string
	SignupPaused                              bool
	SendCooldown                              time.Duration
	SendLimit, RecoveryReserve                int
	CodeTTL, FlowTTL, AccessTokenTTL          time.Duration
	LinkTTL, GrantTTL, ChallengeTTL, ProofTTL time.Duration
	AuditTTL, RateWindow                      time.Duration
	RateLimit, MaxKeys                        int
}

func LoadRuntime() (Runtime, error) {
	return runtimeSettings(os.Args[1:], os.LookupEnv)
}

func LoadNamespace() (string, error) {
	return shared.LoadNamespace()
}

func runtimeSettings(args []string, lookup lookupEnv) (Runtime, error) {
	cfg, err := parse(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	base, err := shared.Replica(args, lookup)
	if err != nil {
		return Runtime{}, err
	}
	c := Runtime{Config: cfg, Runtime: base}
	if addr, ok := lookup("FLINT_HEALTH_ADDR"); ok {
		if _, port, e := net.SplitHostPort(addr); e != nil || !shared.ValidPort(port, false) {
			return Runtime{}, errors.New("FLINT_HEALTH_ADDR must be host:port")
		}
		c.HealthAddr = addr
	}
	var cert, key, operator, collector string
	termination, _ := lookup("FLINT_TLS_TERMINATION")
	if termination != "" && termination != "ingress" {
		return Runtime{}, errors.New("invalid FLINT_TLS_TERMINATION")
	}
	ingress := termination == "ingress"
	for _, v := range []struct {
		name string
		dst  *string
	}{
		{"LISTEN", &c.Listen}, {"WEB_DIR", &c.WebDir},
		{"TLS_CERT_FILE", &cert}, {"TLS_KEY_FILE", &key},
		{"OPERATOR_TOKEN_FILE", &operator}, {"METRICS_TOKEN_FILE", &collector},
	} {
		name := "FLINT_" + v.name
		if ingress && (v.dst == &cert || v.dst == &key) {
			if _, ok := lookup(name); ok {
				return Runtime{}, fmt.Errorf("remove %s for FLINT_TLS_TERMINATION=ingress", name)
			}
			continue
		}
		value, ok := lookup(name)
		if !ok || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\n\r") {
			return Runtime{}, fmt.Errorf("%s is required", name)
		}
		*v.dst = value
	}
	if _, port, e := net.SplitHostPort(c.Listen); e != nil || !shared.ValidPort(port, false) {
		return Runtime{}, errors.New("FLINT_LISTEN must be host:port")
	}
	for _, setting := range []struct {
		name string
		dst  *time.Duration
	}{
		{"CODE_TTL", &c.CodeTTL}, {"FLOW_TTL", &c.FlowTTL}, {"ACCESS_TOKEN_TTL", &c.AccessTokenTTL},
		{"LINK_TTL", &c.LinkTTL}, {"GRANT_TTL", &c.GrantTTL}, {"CHALLENGE_TTL", &c.ChallengeTTL}, {"PROOF_TTL", &c.ProofTTL},
		{"AUDIT_TTL", &c.AuditTTL},
		{"RATE_WINDOW", &c.RateWindow}, {"SEND_COOLDOWN", &c.SendCooldown},
	} {
		*setting.dst, err = shared.Duration("FLINT_"+setting.name, lookup)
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
	if ingress {
		port, ok := lookup("PORT")
		if !ok || !shared.ValidPort(port, false) || (c.Listen != ":"+port && c.Listen != "0.0.0.0:"+port) {
			return Runtime{}, errors.New("FLINT_LISTEN must bind all addresses on PORT behind managed ingress")
		}
	} else {
		u, _ := url.Parse(c.Issuer)
		c.TLS, err = tls.LoadX509KeyPair(cert, key)
		if err != nil || c.TLS.Leaf == nil || c.TLS.Leaf.VerifyHostname(u.Hostname()) != nil || time.Now().Before(c.TLS.Leaf.NotBefore) || !time.Now().Before(c.TLS.Leaf.NotAfter) {
			return Runtime{}, errors.New("invalid FLINT_TLS_CERT_FILE or FLINT_TLS_KEY_FILE for issuer")
		}
	}
	secret, err := shared.KeyFile(operator)
	if err != nil || string(secret) == string(c.DataKey) {
		return Runtime{}, errors.New("FLINT_OPERATOR_TOKEN_FILE must contain an independent secret")
	}
	c.OperatorToken = base64.RawURLEncoding.EncodeToString(secret)
	monitor, err := shared.KeyFile(collector)
	if err != nil || string(monitor) == string(secret) || string(monitor) == string(c.DataKey) {
		return Runtime{}, errors.New("FLINT_METRICS_TOKEN_FILE must contain an independent secret")
	}
	c.MetricsToken = base64.RawURLEncoding.EncodeToString(monitor)
	if v, ok := lookup("FLINT_LOGIN_ALERTS"); ok {
		if v != "true" && v != "false" {
			return Runtime{}, errors.New("FLINT_LOGIN_ALERTS must be true or false")
		}
		c.LoginAlerts = v == "true"
	}
	if v, ok := lookup("FLINT_SUPPORT_URL"); ok {
		u, e := url.Parse(v)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(v) > 2048 || !shared.ValidPort(u.Port(), true) || strings.ContainsAny(v, " \\") {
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
		b, e := shared.KeyFile(path)
		if e != nil || string(b) == string(c.DataKey) || string(b) == string(secret) || string(b) == string(monitor) {
			return Runtime{}, errors.New("FLINT_MANAGEMENT_TOKEN_FILE must contain an independent secret")
		}
		c.ManagementToken = base64.RawURLEncoding.EncodeToString(b)
	}
	c.Document, c.Publisher, err = identities(base, lookup)
	if err != nil {
		return Runtime{}, err
	}
	return c, nil
}

func identities(base shared.Runtime, lookup lookupEnv) (shared.ClientIdentity, shared.ClientIdentity, error) {
	doc, err := shared.LoadClientIdentity(base.CAFile, base.CertFile, base.KeyFile)
	if err != nil {
		return shared.ClientIdentity{}, shared.ClientIdentity{}, errors.New("invalid FLINT_CARABINER_CA_FILE, FLINT_FLASHLIGHT_CERT_FILE or FLINT_FLASHLIGHT_KEY_FILE")
	}
	cert, _ := lookup("FLINT_WHISTLE_CERT_FILE")
	key, _ := lookup("FLINT_WHISTLE_KEY_FILE")
	pub, err := shared.LoadClientIdentity(base.CAFile, cert, key)
	if err != nil || pub.URI() == doc.URI() {
		return shared.ClientIdentity{}, shared.ClientIdentity{}, errors.New("FLINT_WHISTLE_CERT_FILE and FLINT_WHISTLE_KEY_FILE require a distinct publisher identity")
	}
	return doc, pub, nil
}

type Bootstrap struct {
	shared.Runtime
	PreviousHistory, RestoreCheckpoint string
	AuditTTL                           time.Duration
}

func LoadCheckpoint() (shared.Runtime, error) {
	return shared.Storage(os.Args[1:], os.LookupEnv)
}

func LoadBootstrap() (Bootstrap, error) {
	return bootstrapSettings(os.Args[1:], os.LookupEnv)
}

func bootstrapSettings(args []string, lookup lookupEnv) (Bootstrap, error) {
	base, err := shared.Issuer(args, lookup)
	if err != nil {
		return Bootstrap{}, err
	}
	c := Bootstrap{Runtime: base}
	c.AuditTTL, err = shared.Duration("FLINT_AUDIT_TTL", lookup)
	if err != nil {
		return Bootstrap{}, err
	}
	c.PreviousHistory, _ = lookup("FLINT_PREVIOUS_HISTORY")
	if c.History == c.PreviousHistory || strings.TrimSpace(c.PreviousHistory) != c.PreviousHistory || strings.ContainsAny(c.PreviousHistory, "\r\n") {
		return Bootstrap{}, errors.New("FLINT_HISTORY and FLINT_PREVIOUS_HISTORY must be distinct and unpadded")
	}
	if path, set := lookup("FLINT_RESTORE_CHECKPOINT_FILE"); set {
		proof, e := shared.KeyFile(path)
		if e != nil || c.PreviousHistory == "" {
			return Bootstrap{}, errors.New("FLINT_RESTORE_CHECKPOINT_FILE requires a valid checkpoint and FLINT_PREVIOUS_HISTORY")
		}
		c.RestoreCheckpoint = base64.RawURLEncoding.EncodeToString(proof)
	}
	return c, nil
}
