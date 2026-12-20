// Package client implements a confidential, server-side OIDC relying party.
// Store transactions per browser and sessions behind opaque local cookies.
package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type Client struct {
	issuer   string
	config   oauth2.Config
	verifier *oidc.IDTokenVerifier
	http     *http.Client
	keys     *oidc.RemoteKeySet
}

// New discovers a pinned HTTPS Flint issuer using client_secret_basic.
func New(ctx context.Context, issuer, id, secret, callback string, transport http.RoundTripper) (*Client, error) {
	u, err := url.Parse(issuer)
	if err != nil || issuer != "https://"+u.Host || u.Hostname() == "" || id == "" || secret == "" {
		return nil, ErrDenied
	}
	cb, err := url.Parse(callback)
	if err != nil || cb.Scheme != "https" || cb.Hostname() == "" || cb.User != nil || cb.Fragment != "" || cb.RawQuery != "" {
		return nil, ErrDenied
	}
	h := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, h), issuer)
	if err != nil {
		return nil, ErrDenied
	}
	var m struct {
		Keys     string `json:"jwks_uri"`
		UserInfo string `json:"userinfo_endpoint"`
	}
	endpoints := p.Endpoint()
	if p.Claims(&m) != nil || m.Keys != issuer+"/jwks" || m.UserInfo != issuer+"/userinfo" || endpoints.AuthURL != issuer+"/authorize" || endpoints.TokenURL != issuer+"/token" {
		return nil, ErrDenied
	}
	endpoints.AuthStyle = oauth2.AuthStyleInHeader
	cfg := oauth2.Config{ClientID: id, ClientSecret: secret, RedirectURL: callback, Endpoint: endpoints, Scopes: []string{"openid"}}
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(ctx, h), m.Keys)
	verifier := oidc.NewVerifier(issuer, keys, &oidc.Config{ClientID: id, SupportedSigningAlgs: []string{"RS256"}})
	return &Client{issuer, cfg, verifier, h, keys}, nil
}

type Transaction struct {
	c                      *Client
	state, nonce, verifier string
	started                time.Time
	used                   atomic.Bool
	fresh                  bool
}

// Start creates one browser-bound login or fresh authentication transaction.
// Keep the returned transaction on the server and expire it in ten minutes.
func (c *Client) Start(fresh bool) (string, *Transaction) {
	t := &Transaction{c: c, state: oauth2.GenerateVerifier(), nonce: oauth2.GenerateVerifier(), verifier: oauth2.GenerateVerifier(), started: time.Now(), fresh: fresh}
	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(t.verifier), oidc.Nonce(t.nonce)}
	if fresh {
		options = append(options, oauth2.SetAuthURLParam("max_age", "0"), oauth2.SetAuthURLParam("prompt", "login"))
	}
	return c.config.AuthCodeURL(t.state, options...), t
}

// Complete validates an exact callback URL, issuer, audience, time, nonce,
// token signature and live UserInfo. Errors never contain codes or tokens.
func (t *Transaction) Complete(ctx context.Context, callback *url.URL) (*Session, error) {
	if t == nil || t.c == nil || t.used.Swap(true) || callback == nil || !time.Now().Before(t.started.Add(10*time.Minute)) {
		return nil, ErrDenied
	}
	c := t.c
	target := *callback
	target.RawQuery = ""
	params, err := url.ParseQuery(callback.RawQuery)
	if err != nil || target.String() != c.config.RedirectURL || len(params["state"]) != 1 || params.Get("state") != t.state || len(params["code"]) != 1 || params.Get("code") == "" || params.Has("error") || params.Has("iss") && (len(params["iss"]) != 1 || params.Get("iss") != c.issuer) {
		return nil, ErrDenied
	}
	start := time.Now()
	ctx = oidc.ClientContext(ctx, c.http)
	tok, err := c.config.Exchange(ctx, params.Get("code"), oauth2.VerifierOption(t.verifier))
	if err != nil || tok.Expiry.IsZero() || !strings.EqualFold(tok.TokenType, "Bearer") {
		return nil, ErrDenied
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := c.verifier.Verify(ctx, raw)
	if err != nil || id.Subject == "" || id.Nonce != t.nonce || len(id.Audience) != 1 || id.IssuedAt.After(time.Now()) || id.VerifyAccessToken(tok.AccessToken) != nil {
		return nil, ErrDenied
	}
	if t.fresh {
		var proof struct {
			Auth int64 `json:"auth_time"`
		}
		if id.Claims(&proof) != nil || proof.Auth < t.started.Unix() || proof.Auth > time.Now().Unix() {
			return nil, ErrDenied
		}
	}
	expires := start.Add(time.Until(tok.Expiry) - time.Second)
	return Begin(ctx, c.issuer, Principal{c.issuer, id.Subject}, tok.AccessToken, expires, c.http.Transport)
}

// RequireProtection checks an opt-in first-party policy at the moment of use.
func (c *Client) RequireProtection(ctx context.Context, s *Session) error {
	if s == nil {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.user.Issuer != c.issuer || s.token == "" || !time.Now().Before(s.expires) {
		return ErrDenied
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.issuer+"/introspect", strings.NewReader(url.Values{"token": {s.token}}.Encode()))
	if err != nil {
		return ErrDenied
	}
	req.SetBasicAuth(url.QueryEscape(c.config.ClientID), url.QueryEscape(c.config.ClientSecret))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http.Do(req)
	if err != nil {
		return ErrDenied
	}
	defer res.Body.Close()
	var v struct {
		Active   bool
		Iss, Sub string
		Locked   bool   `json:"recovery_locked"`
		Client   string `json:"client_id"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(data) > 65536 || res.StatusCode != 200 || json.Unmarshal(data, &v) != nil || !v.Active || !v.Locked || v.Client != c.config.ClientID || v.Iss != c.issuer || v.Sub != s.user.Subject || !time.Now().Before(s.expires) {
		return ErrDenied
	}
	return nil
}

// LogoutURL asks the issuer to end its own browser session. Drop local state first.
func (c *Client) LogoutURL(redirect, state string) string {
	v := url.Values{"client_id": {c.config.ClientID}}
	if redirect != "" {
		v.Set("post_logout_redirect_uri", redirect)
	}
	if state != "" {
		v.Set("state", state)
	}
	return c.issuer + "/end_session?" + v.Encode()
}

func (s *Session) Close() { s.mu.Lock(); defer s.mu.Unlock(); s.token = "" }

// Protect requires a live subject. The handler must still enforce CSRF and
// local authorization. Lookup must never create sessions from request claims.
func Protect(lookup func(*http.Request) *Session, next func(http.ResponseWriter, *http.Request, Principal)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s := lookup(r); s != nil {
			if p, ok := s.Authorize(r.Context(), r.Method != "GET" && r.Method != "HEAD"); ok {
				next(w, r, p)
				return
			}
		}
		http.Error(w, "sign-in required", 401)
	})
}
