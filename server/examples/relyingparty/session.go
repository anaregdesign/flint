// Package relyingparty demonstrates the application half of Flint's shared
// issuer contract. It is a reference for a server-side RP, not an OIDC client.
// Keep a Session in server memory behind a separate local session cookie.
package relyingparty

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sync"
	"time"
	"unicode/utf8"
)

// ErrDenied indicates that the application must start a new authorization.
var ErrDenied = errors.New("sign-in required")

const freshness = 60 * time.Second

// Principal identifies an account within one application.
type Principal struct {
	Issuer  string
	Subject string
}

// Begin takes the trusted Flint origin from configuration and the principal
// from an already validated ID token. Bound expires by the token deadline
// and the RP's local session deadline. The first check always goes online.
func Begin(ctx context.Context, issuer string, user Principal, accessToken string, expires time.Time, transport http.RoundTripper) (*Session, error) {
	return begin(ctx, issuer, user, accessToken, expires, transport, time.Now)
}

// Session holds revalidation evidence for one local login.
type Session struct {
	mu                         sync.Mutex
	user                       Principal
	token                      string
	expires, checked, observed time.Time
	client                     *http.Client
	now                        func() time.Time
}

func begin(ctx context.Context, issuer string, user Principal, token string, expires time.Time, transport http.RoundTripper, now func() time.Time) (*Session, error) {
	u, err := url.Parse(issuer)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || issuer != "https://"+u.Host || issuer != user.Issuer || user.Subject == "" || token == "" {
		return nil, ErrDenied
	}
	s := &Session{user: user, token: token, expires: expires, now: now, client: &http.Client{
		Timeout: 5 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if _, ok := s.Authorize(ctx, true); !ok {
		return nil, ErrDenied
	}
	return s, nil
}

// Authorize returns identity only. A write (including joining or leaving)
// requires its own check. Independently enforce local permissions and CSRF.
func (s *Session) Authorize(ctx context.Context, write bool) (Principal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	start := s.now()
	if s.token != "" && start.Before(s.expires) && !start.Before(s.observed) && ctx.Err() == nil {
		s.observed = start
		if !write && start.Before(s.checked.Add(freshness)) {
			return s.user, true
		}
		if s.matches(ctx) {
			end := s.now()
			if !end.Before(start) && end.Before(start.Add(freshness)) && end.Before(s.expires) && ctx.Err() == nil {
				s.checked, s.observed = start, end
				return s.user, true
			}
		}
	}
	// Discard this local session on failure. A new authorization can replace it.
	s.token = ""
	return Principal{}, false
}

func (s *Session) matches(ctx context.Context) bool {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.user.Issuer+"/userinfo", nil)
	if err != nil {
		return false
	}
	r.Header.Set("Authorization", "Bearer "+s.token)
	r.Header.Set("Cache-Control", "no-cache")
	res, err := s.client.Do(r)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	kind, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || res.StatusCode != http.StatusOK || kind != "application/json" {
		return false
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) || !json.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if delim, err := d.Token(); err != nil || delim != json.Delim('{') {
		return false
	}
	seen := false
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return false
		}
		if name == "sub" {
			var subject string
			if seen || d.Decode(&subject) != nil || subject != s.user.Subject {
				return false
			}
			seen = true
		} else {
			var skip json.RawMessage
			if d.Decode(&skip) != nil {
				return false
			}
		}
	}
	return seen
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
