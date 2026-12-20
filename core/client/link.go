package client

import (
	"context"
	"net/url"
	"sync/atomic"
)

// Link binds fresh Flint authentication to a previously authenticated local
// account. Store this object against the initiating browser's local session.
type Link struct {
	login   *Transaction
	localID string
	used    atomic.Bool
}

// StartLink must follow an explicit, CSRF-protected local account action.
func (c *Client) StartLink(localID string) (string, *Link, error) {
	if localID == "" {
		return "", nil, ErrDenied
	}
	redirect, login := c.Start(true)
	return redirect, &Link{login: login, localID: localID}, nil
}

// Complete consumes the attempt even if the signed-in local account changed.
// persist must enforce uniqueness of both the local ID and (issuer,subject)
// atomically and must never overwrite an existing association.
func (l *Link) Complete(ctx context.Context, callback *url.URL, currentLocalID string, persist func(context.Context, string, Principal) error) error {
	if l == nil || l.used.Swap(true) || l.localID == "" || currentLocalID != l.localID || persist == nil {
		return ErrDenied
	}
	session, err := l.login.Complete(ctx, callback)
	if err != nil {
		return err
	}
	defer session.Close()
	p, ok := session.Authorize(ctx, true)
	if !ok {
		return ErrDenied
	}
	return persist(ctx, l.localID, p)
}
