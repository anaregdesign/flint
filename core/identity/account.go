package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// RetiredUsername remains recognizable only to migrate existing records.
const RetiredUsername = "preferred_username"

// WithoutRetiredClaim leaves file fingerprints and shared slices untouched.
func WithoutRetiredClaim(names []string) []string {
	if !slices.Contains(names, RetiredUsername) {
		return names
	}
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return name == RetiredUsername })
}

// Self is the browser projection. Never serialize credential material or grants.
type Self struct {
	Staff          string              `json:"staff,omitempty"`
	HasAvatar      bool                `json:"has_avatar,omitempty"`
	ID             string              `json:"id"`
	Email          string              `json:"email"`
	Admin          bool                `json:"admin"`
	RecoveryLocked bool                `json:"recovery_locked"`
	AvatarSeed     string              `json:"avatar_seed"`
	Profile        map[string]string   `json:"profile"`
	Passkeys       []map[string]string `json:"passkeys"`
}

// The random ID becomes permanent at activation. Derive the same private
// drawing seed for old and new accounts without adding a profile claim.
func (s *Service) avatarSeed(id string) string {
	mac := hmac.New(sha256.New, s.PrivacyKey)
	mac.Write([]byte("avatar\x00" + id))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

func (s *Service) Self(ctx context.Context, raw string) (Self, error) {
	// Parallel route loaders can advance the same idle deadline. Only a
	// definite guard conflict permits reading a fresh snapshot.
	for range 3 {
		result, err := s.readSelf(ctx, raw)
		if !errors.Is(err, ErrConflict) {
			return result, err
		}
	}
	return Self{}, ErrConflict
}

func (s *Service) readSelf(ctx context.Context, raw string) (Self, error) {
	tx := s.Begin(ctx)
	_, a, err := s.Session(tx, raw)
	if err != nil {
		return Self{}, err
	}
	self := Self{ID: a.ID, Staff: a.Staff, Email: a.Email, Admin: a.Admin, RecoveryLocked: a.Admin || a.RecoveryLocked,
		AvatarSeed: s.avatarSeed(a.ID), Profile: map[string]string{}}
	if self.HasAvatar, err = tx.Get(Key("avatar", a.ID), nil); err != nil {
		return Self{}, err
	}
	for _, k := range a.Keys {
		item := map[string]string{"id": k.ID}
		if k.Label != "" {
			item["label"] = k.Label
		}
		if !k.CreatedAt.IsZero() {
			item["created_at"] = k.CreatedAt.UTC().Format(time.RFC3339Nano)
		}
		self.Passkeys = append(self.Passkeys, item)
	}
	k := Key("profile", a.ID)
	if _, err = tx.Get(k, &self.Profile); err != nil {
		return Self{}, err
	}
	// Retire the old value on first authenticated access, under the same
	// version guard as the session. Don't create an empty profile.
	if _, retired := self.Profile[RetiredUsername]; retired {
		delete(self.Profile, RetiredUsername)
		if err = saveProfile(tx, k, self.Profile); err != nil {
			return Self{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Self{}, err
	}
	return self, nil
}

// InitialProfile contains only hints from the browser that completed signup.
// A missing or unsupported preference must not block the other one or signup.
type InitialProfile struct {
	Locale, Zoneinfo string
}

func (p InitialProfile) create(tx *Tx, id string) error {
	fields := make(map[string]string, 2)
	if p.Locale != "" && len(p.Locale) <= 64 {
		if tag, err := language.Parse(p.Locale); err == nil && len(tag.String()) <= 64 {
			fields["locale"] = tag.String()
		}
	}
	if p.Zoneinfo != "" && validateField("zoneinfo", p.Zoneinfo) {
		fields["zoneinfo"] = p.Zoneinfo
	}
	if len(fields) == 0 {
		return nil
	}
	return tx.Create(Key("profile", id), fields, time.Time{})
}

func validateField(k, v string) bool {
	if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return false
	}
	switch k {
	case "nickname":
		return len(v) <= 256
	case "locale":
		_, e := language.Parse(v)
		return v == "" || len(v) <= 64 && e == nil
	case "zoneinfo":
		if v == "Local" || len(v) > 128 {
			return false
		}
		_, e := time.LoadLocation(v)
		return e == nil
	case "picture":
		u, e := url.Parse(v)
		return v == "" || len(v) <= 2048 && e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
	default:
		return false
	}
}
func (s *Service) EditProfile(ctx context.Context, raw string, fields map[string]string) error {
	clean := map[string]string{}
	for k, v := range fields {
		if !validateField(k, v) {
			return ErrInvalid
		}
		if v != "" {
			clean[k] = v
		}
	}
	tx := s.Begin(ctx)
	_, a, err := s.Session(tx, raw)
	if err != nil {
		return err
	}
	k := Key("profile", a.ID)
	if _, err = tx.Get(k, nil); err != nil {
		return err
	}
	if err = saveProfile(tx, k, clean); err != nil {
		return err
	}
	if err = tx.Audit(a.ID, a.ID, "profile"); err != nil {
		return err
	}
	return tx.Commit()
}

func saveProfile(tx *Tx, key string, profile map[string]string) error {
	if len(profile) == 0 {
		return tx.Delete(key)
	}
	return tx.Put(key, profile, time.Time{})
}

func (s *Service) Withdraw(ctx context.Context, raw, clientID string) error {
	return s.WithdrawClaims(ctx, raw, clientID, nil)
}

func (s *Service) WithdrawClaims(ctx context.Context, raw, clientID string, claims []string) error {
	if clientID == "" || len(clientID) > 512 {
		return ErrInvalid
	}
	tx := s.Begin(ctx)
	_, a, err := s.Session(tx, raw)
	if err != nil {
		return err
	}
	if err = tx.withdrawClaims(a.ID, clientID, claims); err != nil {
		return err
	}
	if err = tx.Audit(a.ID, a.ID, "withdraw"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Service) RemoveKey(ctx context.Context, raw, proof, id string) error {
	tx := s.Begin(ctx)
	_, a, err := s.authorizeEdit(tx, raw, proof)
	if err != nil {
		return err
	}
	j := slices.IndexFunc(a.Keys, func(c Credential) bool { return c.ID == id })
	if err = s.removeCredential(tx, a, j); err != nil {
		return err
	}
	if err = s.save(tx, a, "remove-key"); err != nil {
		return err
	}
	return tx.Commit()
}
