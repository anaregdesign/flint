package identity

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/language"
)

// Self is the browser projection. Never serialize credential material or grants.
type Self struct {
	ID       string              `json:"id"`
	Email    string              `json:"email"`
	Admin    bool                `json:"admin"`
	Profile  map[string]string   `json:"profile"`
	Passkeys []map[string]string `json:"passkeys"`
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
	self := Self{ID: a.ID, Email: a.Email, Admin: a.Admin, Profile: map[string]string{}}
	for _, k := range a.Keys {
		self.Passkeys = append(self.Passkeys, map[string]string{"id": k.ID})
	}
	if _, err = tx.Get(Key("profile", a.ID), &self.Profile); err != nil {
		return Self{}, err
	}
	if err = tx.Commit(); err != nil {
		return Self{}, err
	}
	return self, nil
}

func validateField(k, v string) bool {
	if !utf8.ValidString(v) || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return false
	}
	switch k {
	case "nickname", "preferred_username":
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
	if len(clean) == 0 {
		err = tx.Delete(k)
	} else {
		err = tx.Put(k, clean, time.Time{})
	}
	if err != nil {
		return err
	}
	if err = tx.Audit(a.ID, a.ID, "profile"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Service) Withdraw(ctx context.Context, raw, clientID string) error {
	if clientID == "" || len(clientID) > 512 {
		return ErrInvalid
	}
	tx := s.Begin(ctx)
	_, a, err := s.Session(tx, raw)
	if err != nil {
		return err
	}
	k := Key("consent", a.ID, clientID)
	if _, err = tx.Get(k, nil); err != nil {
		return err
	}
	if err = tx.Delete(k); err != nil {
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
	if j < 0 || len(a.Keys) < 2 {
		return ErrInvalid
	}
	a.Keys = slices.Delete(a.Keys, j, j+1)
	if err = s.save(tx, a, "remove-key"); err != nil {
		return err
	}
	return tx.Commit()
}
