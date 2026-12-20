// Package events delivers signed notices to validated relying parties.
package events

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/outbound"
	"github.com/anaregdesign/flint/worker/internal/delivery"
)

type eventSigner interface {
	EventRoutes(*identity.Tx) (map[string]identity.EventRoute, error)
	SignLogout(clientID, subject, eventID string) (string, error)
	SignEvent(claims map[string]any) (string, error)
}
type eventSender struct {
	eventSigner
	s    *identity.Service
	http *http.Client
}

func New(s *identity.Service, signer eventSigner) identity.EventDispatcher {
	dialer := net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		addr, e := netip.ParseAddrPort(address)
		if e != nil || !outbound.Public(addr.Addr()) {
			return identity.ErrForbidden
		}
		return nil
	}}
	return &eventSender{signer, s, &http.Client{Transport: &http.Transport{DialContext: dialer.DialContext, MaxResponseHeaderBytes: 16 << 10, DisableKeepAlives: true}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (e *eventSender) Deliver(ctx context.Context, n identity.Notice, uri string) error {
	u, err := url.Parse(uri)
	if len(n.Targets) != 1 || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return identity.ErrInvalid
	}
	client, sub := n.Recipient()
	kind := "application/secevent+jwt"
	var body string
	if n.Logout {
		kind = "application/x-www-form-urlencoded"
		var signed string
		signed, err = e.SignLogout(client, sub, n.ID)
		body = url.Values{"logout_token": {signed}}.Encode()
	} else {
		body, err = e.SignEvent(map[string]any{"iss": e.s.Issuer, "aud": client, "sub": sub, "iat": e.s.Now().Unix(), "toe": n.At.Unix(), "jti": n.ID, "events": map[string]any{e.s.Issuer + "/events/" + n.Kind: struct{}{}}})
	}
	if err != nil {
		return err
	}
	work, cancel, err := delivery.Work(ctx, n.Deadline)
	if err != nil {
		return err
	}
	defer cancel()
	req, err := http.NewRequestWithContext(work, http.MethodPost, uri, strings.NewReader(body))
	if err != nil {
		return identity.ErrInvalid
	}
	req.Header.Set("Content-Type", kind)
	res, err := e.http.Do(req)
	if err != nil {
		return identity.ErrUnavailable
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return identity.ErrUnavailable
	}
	return nil
}
