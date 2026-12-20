package identity

import (
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anaregdesign/flint/core/smtptls"
)

const smtpKey = "smtp"

// SMTPFields is safe to show only to an authenticated administrator.
type SMTPFields struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLSMode     string `json:"tls_mode"`
	MinimumTLS  string `json:"minimum_tls"`
	Trust       string `json:"trust"`
	AuthMethod  string `json:"auth_method"`
	From        string `json:"from"`
	DisplayName string `json:"display_name"`
	Username    string `json:"username"`
}

// SMTPTransport lives only in memory. It is never serialized with a queued message.
type SMTPTransport struct {
	SMTPFields
	Password      string `json:"-"`
	CAPEM         string `json:"-"`
	ClientCertPEM string `json:"-"`
	ClientKeyPEM  string `json:"-"`
}

type SMTPView struct {
	SMTPFields
	Version       string `json:"version"`
	Overridden    bool   `json:"overridden"`
	HasPassword   bool   `json:"has_password"`
	HasClientCert bool   `json:"has_client_cert"`
}

type SMTPChange struct {
	SMTPFields
	Version          string `json:"version"`
	PasswordAction   string `json:"password_action"`
	Password         string `json:"password"`
	CAPEM            string `json:"ca_pem"`
	ClientCertAction string `json:"client_cert_action"`
	ClientCertPEM    string `json:"client_cert_pem"`
	ClientKeyPEM     string `json:"client_key_pem"`
}

// Only the sealed store persists this record. A nil override is a reset.
// Keeping a file-based password retains a reference, never a copy of the file.
type smtpRecord struct {
	Revision                           string
	Override                           *SMTPFields
	Secret                             string
	CAPEM, ClientCertPEM, ClientKeyPEM string
}

// Earlier records and startup settings used STARTTLS, the operator's trust
// pool and AUTH PLAIN. Materialize those choices before comparing bindings.
func (v SMTPFields) withDefaults() SMTPFields {
	if v.TLSMode == "" {
		v.TLSMode = "starttls"
	}
	if v.Trust == "" {
		v.Trust = "startup"
	}
	if v.AuthMethod == "" {
		v.AuthMethod = "plain"
	}
	return v
}

func (v SMTPFields) sameChannel(other SMTPFields) bool {
	return v.Host == other.Host && v.Port == other.Port && v.TLSMode == other.TLSMode && v.Trust == other.Trust
}

func (v SMTPFields) sameLogin(other SMTPFields) bool {
	return v.sameChannel(other) && v.Username == other.Username
}

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == "" && !ip.IsUnspecified() && !ip.IsMulticast()
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func validCredential(s string) bool {
	return utf8.ValidString(s) && strings.TrimSpace(s) != "" && !strings.ContainsRune(s, utf8.RuneError) && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (v SMTPFields) valid() bool {
	if v.TLSMode != "starttls" && v.TLSMode != "implicit" ||
		v.Trust != "startup" && v.Trust != "system" && v.Trust != "custom" ||
		v.AuthMethod != "plain" && v.AuthMethod != "login" {
		return false
	}
	if !validHost(v.Host) || v.Port < 1 || v.Port > 65535 || v.MinimumTLS != "1.2" && v.MinimumTLS != "1.3" {
		return false
	}
	if _, err := address(v.From); err != nil {
		return false
	}
	if v.DisplayName != "" {
		if name, err := NormalizeDisplayName(v.DisplayName); err != nil || name != v.DisplayName {
			return false
		}
	}
	return v.Username == "" || len(v.Username) <= 254 && validCredential(v.Username) && strings.TrimSpace(v.Username) == v.Username
}

func (s *Service) smtpRecord(tx *Tx) (smtpRecord, error) {
	var r smtpRecord
	ok, err := tx.Get(smtpKey, &r)
	if err != nil || !ok {
		return r, err
	}
	// Keep expired material replaceable. Time-dependent checks belong at
	// save and send, not on reads or enqueue.
	if r.Revision == "" || (r.ClientCertPEM == "") != (r.ClientKeyPEM == "") {
		return r, ErrUnavailable
	}
	if r.Override == nil {
		if r.Secret != "" || r.CAPEM != "" || r.ClientCertPEM != "" {
			return r, ErrUnavailable
		}
		return r, nil
	}
	v := r.Override.withDefaults()
	if !v.valid() || (v.Trust == "custom") != (r.CAPEM != "") || r.Secret != "" && v.Username == "" {
		return r, ErrUnavailable
	}
	r.Override = &v
	return r, nil
}

func (s *Service) smtpFields(r smtpRecord) SMTPFields {
	if r.Override != nil {
		return *r.Override
	}
	return s.DefaultSMTP.SMTPFields.withDefaults()
}

func (s *Service) smtpView(r smtpRecord) SMTPView {
	v := s.smtpFields(r)
	// Bind public fields and the independent revision, never credential bytes.
	version := Key(smtpKey, s.Issuer, s.History, r.Revision, v.Host, strconv.Itoa(v.Port), v.TLSMode, v.MinimumTLS, v.Trust, v.AuthMethod, v.From, v.DisplayName, v.Username)
	// Only the Worker reads the password file. Its startup validation
	// requires a matching password whenever a username is configured.
	has := r.Secret != "" || v.sameLogin(s.DefaultSMTP.SMTPFields.withDefaults()) && s.DefaultSMTP.Username != ""
	return SMTPView{SMTPFields: v, Version: version, Overridden: r.Override != nil, HasPassword: has, HasClientCert: r.ClientCertPEM != ""}
}

func (a *Admin) SMTP() (SMTPView, error) {
	r, err := a.tx.s.smtpRecord(a.tx)
	if err != nil {
		return SMTPView{}, err
	}
	return a.tx.s.smtpView(r), nil
}

// Resolve the current transport in the same guarded transaction as the lease.
// A changed startup endpoint must never receive a stored password, or vice versa.
func (s *Service) smtpTransport(tx *Tx) (SMTPTransport, error) {
	r, err := s.smtpRecord(tx)
	if err != nil {
		return SMTPTransport{}, err
	}
	v := s.smtpFields(r)
	secret := r.Secret
	if v.Username != "" && secret == "" {
		if !v.sameLogin(s.DefaultSMTP.SMTPFields.withDefaults()) || s.DefaultSMTP.Password == "" {
			return SMTPTransport{}, ErrUnavailable
		}
		secret = s.DefaultSMTP.Password
	}
	return SMTPTransport{SMTPFields: v, Password: secret, CAPEM: r.CAPEM,
		ClientCertPEM: r.ClientCertPEM, ClientKeyPEM: r.ClientKeyPEM}, nil
}

// A different trust pool can authenticate a different peer at the same
// address. Require explicit replacement or removal of both credentials.
func (c SMTPChange) certificates(r *smtpRecord, before SMTPView, now time.Time) error {
	if c.Trust == "custom" {
		if c.CAPEM != "" {
			r.CAPEM = c.CAPEM
		} else if before.Trust != "custom" || c.Host != before.Host || c.Port != before.Port {
			return ErrInvalid
		}
		if _, err := smtptls.Roots(r.CAPEM, now); err != nil {
			return ErrInvalid
		}
	} else {
		if c.CAPEM != "" {
			return ErrInvalid
		}
		r.CAPEM = ""
	}
	if c.ClientCertAction != "replace" && (c.ClientCertPEM != "" || c.ClientKeyPEM != "") {
		return ErrInvalid
	}
	switch c.ClientCertAction {
	case "replace":
		r.ClientCertPEM, r.ClientKeyPEM = c.ClientCertPEM, c.ClientKeyPEM
	case "keep":
		if !before.HasClientCert || !c.sameChannel(before.SMTPFields) || c.CAPEM != "" {
			return ErrInvalid
		}
	case "clear":
		r.ClientCertPEM, r.ClientKeyPEM = "", ""
		return nil
	default:
		return ErrInvalid
	}
	if _, err := smtptls.Client(r.ClientCertPEM, r.ClientKeyPEM, now); err != nil {
		return ErrInvalid
	}
	return nil
}

func (a *Admin) SetSMTP(c SMTPChange) (SMTPView, error) {
	if !a.canChange {
		return SMTPView{}, ErrForbidden
	}
	a.canChange = false
	s := a.tx.s
	r, err := s.smtpRecord(a.tx)
	if err != nil {
		return SMTPView{}, err
	}
	before := s.smtpView(r)
	if c.Version == "" {
		return SMTPView{}, ErrInvalid
	}
	if c.Version != before.Version {
		return SMTPView{}, ErrConflict
	}
	if c.PasswordAction == "reset" {
		if c != (SMTPChange{Version: c.Version, PasswordAction: "reset"}) {
			return SMTPView{}, ErrInvalid
		}
		r = smtpRecord{}
	} else {
		// The original form has no TLS mode, trust or client certificate
		// controls. It must never implicitly clear an advanced setting.
		if c.TLSMode == "" && c.AuthMethod == "" && c.Trust == "" && c.ClientCertAction == "" &&
			before.TLSMode == "starttls" && before.AuthMethod == "plain" && before.Trust == "startup" && !before.HasClientCert {
			c.SMTPFields = c.SMTPFields.withDefaults()
			c.ClientCertAction = "clear"
		}
		if !c.valid() {
			return SMTPView{}, ErrInvalid
		}
		switch c.PasswordAction {
		case "replace":
			if c.Username == "" || !validCredential(c.Password) || len(c.Password) > 1024 {
				return SMTPView{}, ErrInvalid
			}
			r.Secret = c.Password
		case "keep":
			if c.Password != "" || !before.HasPassword || !c.sameLogin(before.SMTPFields) || c.CAPEM != "" {
				return SMTPView{}, ErrInvalid
			}
		case "clear":
			if c.Password != "" || c.Username != "" {
				return SMTPView{}, ErrInvalid
			}
			r.Secret = ""
		default:
			return SMTPView{}, ErrInvalid
		}
		if err = c.certificates(&r, before, s.Now()); err != nil {
			return SMTPView{}, err
		}
		r.Override = &c.SMTPFields
	}
	r.Revision = Random()
	if err = a.tx.Put(smtpKey, r, time.Time{}); err != nil {
		return SMTPView{}, err
	}
	if err = a.tx.Audit(a.actor, smtpKey, smtpKey); err != nil {
		return SMTPView{}, err
	}
	return s.smtpView(r), nil
}
