package identity

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const SessionCookie = "__Host-flint-session"

type Service struct {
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
	OnDelivery                 func(success bool)
	OnLogin                    func(success bool)
	OnLimited                  func()

	PrivacyKey                                                       []byte
	bound                                                            time.Time
	ClientIDs                                                        func() []string
	Store                                                            Store
	Issuer, History, DefaultDisplayName                              string
	Now                                                              func() time.Time
	CodeTTL, FlowTTL, IDTokenTTL, AccessTokenTTL                     time.Duration
	Idle, Lifetime, LinkTTL, GrantTTL, ChallengeTTL, ProofTTL        time.Duration
	AuditTTL, ReceiptTTL, NotificationTTL, RetryInterval, RateWindow time.Duration
	RateLimit, MaxKeys                                               int
	Auth                                                             Authenticator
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

func (s *Service) Account(tx *Tx, id string, epoch uint64) (*Account, error) {
	var a Account
	ok, err := tx.Get(Key("account", id), &a)
	if err != nil {
		return nil, err
	}
	if !ok || id == "" || a.ID != id || a.Status != "active" || a.Epoch != epoch {
		return nil, ErrUnauthorized
	}
	return &a, nil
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

// Validate deployment ownership once, then fence stale replicas on every
// transaction using the durable marker. History changes require an operator.
// Older history fields must be absent after upgrade. A v0.5 or v0.6
// writer then reads an empty history and cannot bind, even on restart.
type deployment struct {
	Issuer   string
	History  string `json:"HistoryV3"`
	Previous string `json:"HistoryV2,omitempty"`
	Legacy   string `json:"History,omitempty"`
}

func (s *Service) Bind(ctx context.Context) error {
	return s.BindAfterRestore(ctx, "")
}

// BindAfterRestore runs before accepting traffic, only after external
// fencing and reconciliation. An arbitrary history mismatch fails closed.
func (s *Service) BindAfterRestore(ctx context.Context, previous string) error {
	if s.History == "" || s.History == previous || s.Issuer == "" {
		return ErrUnavailable
	}
	if !s.bound.IsZero() {
		return s.Ready(ctx)
	}
	for range 3 {
		tx := s.Begin(ctx)
		var d deployment
		found, err := tx.Get("deployment", &d)
		if err != nil {
			return err
		}
		current := deployment{Issuer: s.Issuer, History: s.History}
		if found && d == current {
			s.bound = tx.ops["deployment"].Version
			return nil
		}
		if d.Previous != "" {
			if d.History != "" || d.Legacy != "" {
				return ErrUnavailable
			}
			d.Legacy = d.Previous
		}
		if found && (d.Issuer != s.Issuer || (d.History == "") == (d.Legacy == "")) || !found && previous != "" {
			return ErrUnavailable
		}
		if found && d.Legacy != "" {
			var reserved bool
			if _, err = tx.Get(Key("history", d.Legacy), &reserved); err != nil {
				return err
			}
			if !reserved {
				return ErrUnavailable
			}
			d.History = d.Legacy
		}
		if !found || d.History != s.History {
			if found && d.History != previous {
				return ErrUnavailable
			}
			if err = tx.Create(Key("history", current.History), true, time.Time{}); err != nil {
				return err
			}
		}
		if err = tx.Put("deployment", current, time.Time{}); err != nil {
			return err
		}
		err = tx.Commit()
		if err != nil && !errors.Is(err, ErrConflict) {
			return err
		}
	}
	return ErrConflict
}

// Ready also rejects a replica fenced by a restore.
func (s *Service) Ready(ctx context.Context) error {
	r, err := s.Store.Get(ctx, "deployment")
	if err != nil {
		return err
	}
	if s.bound.IsZero() || !r.Version.Equal(s.bound) {
		return ErrUnavailable
	}
	return nil
}
