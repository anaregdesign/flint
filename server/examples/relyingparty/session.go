// Package relyingparty shows how to keep local participation separate from SSO.
package relyingparty

import (
	"context"
	"net/http"
	"time"

	"github.com/anaregdesign/flint/server/client"
)

type Principal = client.Principal
type Session = client.Session

var ErrDenied = client.ErrDenied

func Begin(ctx context.Context, issuer string, user Principal, accessToken string, expires time.Time, transport http.RoundTripper) (*Session, error) {
	return client.Begin(ctx, issuer, user, accessToken, expires, transport)
}

// Membership is stored by the application independently of login.
type Membership uint8

const (
	Visitor Membership = iota
	Member
	Restricted
	Left
)

// Join and Leave apply to the local row indexed by Principal, after explicit
// user action. Login itself never writes this row. Keep local restrictions.
func (m Membership) Join(accepted bool) Membership {
	if accepted && (m == Visitor || m == Left) {
		return Member
	}
	return m
}

func (m Membership) Leave() Membership {
	if m == Member {
		return Left
	}
	return m
}
