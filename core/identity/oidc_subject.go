package identity

import (
	"strings"
	"time"
)

// These permanent indexes are separate from live account data. They confer no
// authority. The transaction must also guard the active account and registration.
type subjectBinding struct {
	Account, Subject string
}

// Subject returns the same opaque ID to every client of this issuer.
// Check both directions on reuse and fail closed on a damaged reservation.
func (t *Tx) Subject(account string, allocate bool) (string, error) {
	if account == "" {
		return "", ErrInvalid
	}
	forward := Key("subject", account)
	var pair subjectBinding
	exists, err := t.Get(forward, &pair)
	if err != nil {
		return "", err
	}
	if exists {
		var owner subjectBinding
		found, err := t.Get(Key("owner", pair.Subject), &owner)
		if err != nil {
			return "", err
		}
		if !found || owner != pair || pair.Account != account || pair.Subject == "" || len(pair.Subject) > 255 ||
			strings.IndexFunc(pair.Subject, func(r rune) bool { return r >= 128 }) >= 0 {
			return "", ErrUnavailable
		}
		return pair.Subject, nil
	}
	if !allocate {
		return "", ErrUnauthorized
	}
	pair = subjectBinding{account, Random()}
	if err = t.Create(forward, pair, time.Time{}); err != nil {
		return "", err
	}
	if err = t.Create(Key("owner", pair.Subject), pair, time.Time{}); err != nil {
		return "", err
	}
	return pair.Subject, nil
}
