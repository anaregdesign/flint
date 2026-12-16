package identity

import (
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const smtpKey = "smtp"

// SMTPFields is safe to show only to an authenticated administrator.
type SMTPFields struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	MinimumTLS  string `json:"minimum_tls"`
	From        string `json:"from"`
	DisplayName string `json:"display_name"`
	Username    string `json:"username"`
}

// SMTPTransport lives only in memory. It is never serialized with a queued message.
type SMTPTransport struct {
	SMTPFields
	Password string `json:"-"`
}

type SMTPView struct {
	SMTPFields
	Version     string `json:"version"`
	Overridden  bool   `json:"overridden"`
	HasPassword bool   `json:"has_password"`
}

type SMTPChange struct {
	SMTPFields
	Version        string `json:"version"`
	PasswordAction string `json:"password_action"`
	Password       string `json:"password"`
}

// Only the sealed store persists this record. A nil override is a reset.
// Keeping a file-based password retains a reference, never a copy of the file.
type smtpRecord struct {
	Revision string
	Override *SMTPFields
	Secret   string
}

func (v SMTPFields) sameLogin(other SMTPFields) bool {
	return v.Host == other.Host && v.Port == other.Port && v.Username == other.Username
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
	if err != nil {
		return r, err
	}
	if ok && (r.Revision == "" || r.Override != nil && !r.Override.valid() || r.Secret != "" && (r.Override == nil || r.Override.Username == "")) {
		return r, ErrUnavailable
	}
	return r, nil
}

func (s *Service) smtpFields(r smtpRecord) SMTPFields {
	if r.Override != nil {
		return *r.Override
	}
	return s.DefaultSMTP.SMTPFields
}

func (s *Service) smtpView(r smtpRecord) SMTPView {
	v := s.smtpFields(r)
	// Do not derive any browser-visible value from a password.
	version := Key(smtpKey, s.Issuer, s.History, r.Revision, v.Host, strconv.Itoa(v.Port), v.MinimumTLS, v.From, v.DisplayName, v.Username)
	has := r.Secret != "" || v.sameLogin(s.DefaultSMTP.SMTPFields) && s.DefaultSMTP.Password != ""
	return SMTPView{SMTPFields: v, Version: version, Overridden: r.Override != nil, HasPassword: has}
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
		if !v.sameLogin(s.DefaultSMTP.SMTPFields) || s.DefaultSMTP.Password == "" {
			return SMTPTransport{}, ErrUnavailable
		}
		secret = s.DefaultSMTP.Password
	}
	return SMTPTransport{SMTPFields: v, Password: secret}, nil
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
		if c.SMTPFields != (SMTPFields{}) || c.Password != "" {
			return SMTPView{}, ErrInvalid
		}
		r = smtpRecord{}
	} else {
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
			if c.Password != "" || !before.HasPassword || !c.sameLogin(before.SMTPFields) {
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
