package identity

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/anaregdesign/flint/core/wake"
)

const SessionCookie = "__Host-flint-session"

type Service struct {
	CommandMode                 bool
	Commands                    CommandPublisher
	OutboxWake                  *wake.Signal
	InvitationOnly, LoginAlerts bool
	SupportURL, ManagementToken string
	ExternalOIDC                ExternalProvider
	Events                      EventDispatcher
	OnProtocol                  func(string, string, bool, time.Duration)
	OnEvent                     func(bool)

	SignupPaused               bool
	SendLimit, RecoveryReserve int
	SendCooldown               time.Duration
	DefaultSMTP                SMTPTransport
	ClientIDsTx                func(*Tx) ([]string, error)
	DisableOwnedClientsTx      func(*Tx, string) error
	OnDelivery                 func(success bool)
	OnLogin                    func(success bool)
	OnLimited                  func()

	PrivacyKey                                                []byte
	bound                                                     time.Time
	initializing, jobsChecked                                 bool
	Store                                                     Store
	Issuer, History, DefaultDisplayName                       string
	Now                                                       func() time.Time
	CodeTTL, FlowTTL, IDTokenTTL, AccessTokenTTL              time.Duration
	Idle, Lifetime, LinkTTL, GrantTTL, ChallengeTTL, ProofTTL time.Duration
	AuditTTL, ReceiptTTL, NotificationTTL, RateWindow         time.Duration
	RateLimit, MaxKeys                                        int
	Auth                                                      Authenticator
}

type Account struct {
	Staff          string   `json:",omitempty"`
	ExternalKey    string   `json:",omitempty"`
	RecoveryCodes  []string `json:",omitempty"`
	ID             string
	Email          string       `json:",omitempty"`
	Status         string       `json:",omitempty"`
	Epoch          uint64       `json:",omitempty"`
	Admin          bool         `json:",omitempty"`
	RecoveryLocked bool         `json:",omitempty"`
	Revision       string       `json:",omitempty"`
	Keys           []Credential `json:",omitempty"`
}
type Credential struct {
	ID        string
	Data      json.RawMessage
	Label     string    `json:",omitempty"`
	CreatedAt time.Time `json:",omitzero"`
}
type Session struct {
	ID, AccountID, History string
	Epoch                  uint64
	AuthTime, LastActivity time.Time
	Idle, Lifetime         time.Duration
}

func (tx *Tx) activeAccount(id string) (*Account, error) {
	var a Account
	ok, err := tx.Get(Key("account", id), &a)
	if err != nil {
		return nil, err
	}
	if !ok || id == "" || a.ID != id || a.Status != "active" {
		return nil, ErrUnauthorized
	}
	return &a, nil
}

// RequireActiveAccount guards the registration owner on an administrative re-enable.
func (tx *Tx) RequireActiveAccount(id string) error {
	_, err := tx.activeAccount(id)
	return err
}

func (s *Service) Account(tx *Tx, id string, epoch uint64) (*Account, error) {
	a, err := tx.activeAccount(id)
	if err != nil {
		return nil, err
	}
	if a.Epoch != epoch {
		return nil, ErrUnauthorized
	}
	return a, nil
}

func (s *Service) Session(tx *Tx, raw string) (*Session, *Account, error) {
	if raw == "" {
		return nil, nil, ErrUnauthorized
	}
	var sess Session
	k := Key("session", raw)
	found, err := tx.Get(k, &sess)
	if err != nil {
		return nil, nil, err
	}
	now := s.Now().UTC()
	if !found || sess.ID != k || sess.History != s.History || sess.AuthTime.After(sess.LastActivity) || sess.LastActivity.After(now) {
		return nil, nil, ErrUnauthorized
	}
	expiry := sess.deadline()
	if !now.Before(expiry) {
		return nil, nil, ErrUnauthorized
	}
	a, err := s.Account(tx, sess.AccountID, sess.Epoch)
	if err != nil {
		return nil, nil, err
	}
	tx.Before(expiry)
	if now.After(sess.LastActivity) {
		sess.LastActivity = now
		if err := tx.Put(k, sess, sess.deadline()); err != nil {
			return nil, nil, err
		}
	}
	return &sess, a, nil
}
func (s Session) deadline() time.Time {
	idle := s.LastActivity.Add(s.Idle)
	if max := s.AuthTime.Add(s.Lifetime); max.Before(idle) {
		return max
	}
	return idle
}
func (s *Service) newSession(tx *Tx, a *Account, prior string) (string, error) {
	if prior != "" {
		old := Key("session", prior)
		found, err := tx.Get(old, nil)
		if err != nil {
			return "", err
		}
		if found {
			if err = tx.Delete(old); err != nil {
				return "", err
			}
		}
	}
	if s.LoginAlerts {
		if err := s.notifySecurity(tx, a, "login"); err != nil {
			return "", err
		}
	}
	raw, err := tx.Handle("session")
	if err != nil {
		return "", err
	}
	now := s.Now().UTC()
	sess := Session{Key("session", raw), a.ID, s.History, a.Epoch, now, now, s.Idle, s.Lifetime}
	tx.disclosureSession = raw
	tx.Before(sess.deadline())
	return raw, tx.Create(sess.ID, sess, sess.deadline())
}
func (s *Service) Logout(ctx context.Context, raw string) error {
	if raw == "" {
		return nil
	}
	tx := s.Begin(ctx)
	k := Key("session", raw)
	ok, err := tx.Get(k, nil)
	if err != nil || !ok {
		return err
	}
	if err = tx.Delete(k); err != nil {
		return err
	}
	return tx.Commit()
}

// Limit is an issuer-wide fixed window per opaque throttle bucket.
func (s *Service) Limit(ctx context.Context, group, label string) (result error) {
	defer func() {
		if errors.Is(result, ErrLimited) && s.OnLimited != nil {
			s.OnLimited()
		}
	}()
	type bucket struct {
		Count int
		End   time.Time
	}
	k := Key("rate", s.History, group, label)
	if r := request(ctx); r != nil {
		q := Charge{Key: k, Limit: s.RateLimit, Window: s.RateWindow}
		if err := q.take(s.Begin(ctx), s.Now().UTC()); err != nil {
			return err
		}
		r.charges = append(r.charges, q)
		return nil
	}
	for range 3 {
		tx := s.Begin(ctx)
		var b bucket
		_, err := tx.Get(k, &b)
		if err != nil {
			return err
		}
		now := s.Now()
		if !now.Before(b.End) {
			b = bucket{End: now.Add(s.RateWindow)}
		}
		if b.Count >= s.RateLimit {
			return ErrLimited
		}
		b.Count++
		if err = tx.Put(k, b, b.End); err != nil {
			return err
		}
		err = tx.Commit()
		if !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrLimited
}
