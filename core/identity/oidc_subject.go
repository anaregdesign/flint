package identity

import "time"

// These permanent indexes are separate from live account data. They confer no
// authority. The transaction must also guard the active account and registration.
type subjectBinding struct {
	Account, Sector, Subject string
}

// Subject checks both directions on reuse. A gap in either direction of an
// existing reservation is a storage error. Never synthesize a replacement.
func (t *Tx) Subject(account, sector string, allocate bool) (string, error) {
	if account == "" || sector == "" {
		return "", ErrInvalid
	}
	forward := Key("subject", account, sector)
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
		if !found || owner != pair || pair.Account != account || pair.Sector != sector || pair.Subject == "" {
			return "", ErrUnavailable
		}
		return pair.Subject, nil
	}
	if !allocate {
		return "", ErrUnauthorized
	}
	pair = subjectBinding{account, sector, Random()}
	if err = t.Create(forward, pair, time.Time{}); err != nil {
		return "", err
	}
	if err = t.Create(Key("owner", pair.Subject), pair, time.Time{}); err != nil {
		return "", err
	}
	return pair.Subject, nil
}
