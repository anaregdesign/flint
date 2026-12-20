package identity

import (
	"time"
	"unicode"
	"unicode/utf8"
)

const termsKey = "terms"

// Terms holds one complete multilingual publication. An empty set selects
// the translations bundled with the Web app. A partial set falls back only
// to a translation of this publication, never to the bundled text.
type Terms struct {
	DefaultLanguage string            `json:"default_language"`
	Texts           map[string]string `json:"texts"`
}

type TermsView struct {
	Terms
	Version string `json:"version"`
}

type termsRecord struct {
	Terms
	Revision string
}

func (v Terms) valid() bool {
	if len(v.Texts) == 0 {
		return v.Texts != nil && v.DefaultLanguage == ""
	}
	if _, ok := v.Texts[v.DefaultLanguage]; !ok {
		return false
	}
	for lang, text := range v.Texts {
		if !SupportedLanguage(lang) || len(text) > 16<<10 || !utf8.ValidString(text) {
			return false
		}
		visible := false
		for _, r := range text {
			if r == utf8.RuneError || unicode.Is(unicode.Bidi_Control, r) ||
				(unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') {
				return false
			}
			if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
				visible = true
			}
		}
		if !visible {
			return false
		}
	}
	return true
}

func (s *Service) termsView(r termsRecord) TermsView {
	return TermsView{Terms: r.Terms, Version: Key(termsKey, s.Issuer, s.History, r.Revision)}
}

func (s *Service) Terms(tx *Tx) (TermsView, error) {
	var r termsRecord
	found, err := tx.Get(termsKey, &r)
	if err != nil {
		return TermsView{}, err
	}
	if !found {
		r.Texts = map[string]string{}
	} else if r.Revision == "" || !r.Terms.valid() {
		return TermsView{}, ErrUnavailable
	}
	return s.termsView(r), nil
}

func (a *Admin) SetTerms(change TermsView) (TermsView, error) {
	if !a.canChange || a.staff != "" {
		return TermsView{}, ErrForbidden
	}
	a.canChange = false
	if change.Version == "" || !change.Terms.valid() {
		return TermsView{}, ErrInvalid
	}
	s := a.tx.s
	previous, err := s.Terms(a.tx)
	if err != nil {
		return TermsView{}, err
	}
	if change.Version != previous.Version {
		return TermsView{}, ErrConflict
	}
	if err = a.tx.archive(previous); err != nil {
		return TermsView{}, err
	}
	// Reset also gets a fresh revision. A form from before the first
	// publication must never become valid again after a reset.
	next := termsRecord{Terms: change.Terms, Revision: Random()}
	if err = a.tx.archive(s.termsView(next)); err != nil {
		return TermsView{}, err
	}
	if err = a.tx.Put(termsKey, next, time.Time{}); err != nil {
		return TermsView{}, err
	}
	if err = a.tx.Audit(a.actor, termsKey, termsKey); err != nil {
		return TermsView{}, err
	}
	return s.termsView(next), nil
}
