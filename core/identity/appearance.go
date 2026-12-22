package identity

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const appearanceKey = "appearance"

// Appearance is the complete public projection. Its version is a comparison
// token only. It never authorizes a read or write of any other record.
type Appearance struct {
	DisplayName string `json:"display_name"`
	Theme       string `json:"theme"`
	Version     string `json:"version"`
}

type appearanceRecord struct {
	DisplayName, Theme string
	Revision           uint64
}

// NormalizeDisplayName also applies to the initial operator-provided RP name.
// Validate before trimming so that an injected newline cannot disappear.
func NormalizeDisplayName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", ErrInvalid
	}
	visible := false
	for _, r := range name {
		if r == utf8.RuneError || unicode.IsOneOf([]*unicode.RangeTable{unicode.Cc, unicode.Zl, unicode.Zp, unicode.Bidi_Control}, r) {
			return "", ErrInvalid
		}
		if r != '\u2800' && !unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) &&
			(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			visible = true
		}
	}
	name = strings.TrimSpace(name)
	if !visible || utf8.RuneCountInString(name) > 64 {
		return "", ErrInvalid
	}
	return name, nil
}

func validTheme(theme string) bool {
	switch theme {
	case "mono", "night", "dawn", "harbor", "sakura":
		return true
	}
	return false
}

// Revision zero represents observed absence. A restored history and a changed
// initial name both invalidate outstanding edit forms.
func (s *Service) appearanceView(r appearanceRecord) Appearance {
	return Appearance{
		DisplayName: r.DisplayName, Theme: r.Theme,
		Version: Key(appearanceKey, s.Issuer, s.History, r.DisplayName, r.Theme, strconv.FormatUint(r.Revision, 10)),
	}
}

func (s *Service) appearanceRecord(tx *Tx) (appearanceRecord, error) {
	var r appearanceRecord
	found, err := tx.Get(appearanceKey, &r)
	if err != nil {
		return appearanceRecord{}, err
	}
	if !found {
		r.DisplayName, r.Theme = s.DefaultDisplayName, "mono"
	}
	name, err := NormalizeDisplayName(r.DisplayName)
	if err != nil || name != r.DisplayName || !validTheme(r.Theme) || found && r.Revision == 0 {
		return appearanceRecord{}, ErrUnavailable
	}
	return r, nil
}

// Appearance must be used in the same transaction as the public response,
// registration challenge or outgoing notification that uses this name.
func (s *Service) Appearance(tx *Tx) (Appearance, error) {
	r, err := s.appearanceRecord(tx)
	if err != nil {
		return Appearance{}, err
	}
	return s.appearanceView(r), nil
}

// SetAppearance stages a single issuer-wide change. The caller commits the
// session, reauthentication proof, record and sanitized audit event together.
func (a *Admin) SetAppearance(change Appearance) (Appearance, error) {
	if !a.canChange {
		return Appearance{}, ErrForbidden
	}
	a.canChange = false
	name, err := NormalizeDisplayName(change.DisplayName)
	if err != nil || !validTheme(change.Theme) || change.Version == "" {
		return Appearance{}, ErrInvalid
	}
	s := a.tx.s
	r, err := s.appearanceRecord(a.tx)
	if err != nil {
		return Appearance{}, err
	}
	if s.appearanceView(r).Version != change.Version || r.Revision == math.MaxUint64 {
		return Appearance{}, ErrConflict
	}
	r.DisplayName, r.Theme = name, change.Theme
	r.Revision++
	if err = a.tx.Put(appearanceKey, r, time.Time{}); err != nil {
		return Appearance{}, err
	}
	if err = a.tx.Audit(a.actor, appearanceKey, appearanceKey); err != nil {
		return Appearance{}, err
	}
	return s.appearanceView(r), nil
}
