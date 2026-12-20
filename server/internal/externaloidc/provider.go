// Package externaloidc adapts an operator-pinned OpenID provider. It never
// derives an issuer from an address, callback parameter or ID token claim.
package externaloidc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/oidc"
	core "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

type registration struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	Secret   string `json:"client_secret"`
	Method   string `json:"token_endpoint_auth_method"`
}

type provider struct {
	client   *http.Client
	reg      registration
	callback string
}

func (p *provider) Issuer() string   { return p.reg.Issuer }
func (p *provider) ClientID() string { return p.reg.ClientID }

func httpsEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.Contains(raw, "#")
}

// New validates local configuration only. A provider outage cannot block
// ordinary passkey login or prevent the issuer from starting.
func New(data []byte, issuer string) (identity.ExternalProvider, error) {
	var r registration
	if len(data) > 65536 || !oidc.StrictJSON(data, &r) || !httpsEndpoint(r.Issuer) || strings.Contains(r.Issuer, "?") ||
		strings.EqualFold(strings.TrimSuffix(r.Issuer, "/"), strings.TrimSuffix(issuer, "/")) ||
		strings.TrimSpace(r.ClientID) == "" || strings.TrimSpace(r.Secret) == "" ||
		(r.Method != "" && r.Method != "client_secret_basic" && r.Method != "client_secret_post") {
		return nil, errors.New("invalid external OIDC configuration")
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     boundedHTTP{http.DefaultTransport},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &provider{client: client, reg: r, callback: issuer + "/external/callback"}, nil
}

type boundedHTTP struct{ http.RoundTripper }

func (b boundedHTTP) RoundTrip(req *http.Request) (*http.Response, error) {
	if !httpsEndpoint(req.URL.String()) {
		return nil, identity.ErrUnavailable
	}
	res, err := b.RoundTripper.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, 1<<20), res.Body}
	return res, nil
}

func (p *provider) discover(ctx context.Context) (*core.Provider, *oauth2.Config, error) {
	op, err := core.NewProvider(ctx, p.Issuer())
	if err != nil {
		return nil, nil, identity.ErrUnavailable
	}
	var meta struct {
		JWKS string `json:"jwks_uri"`
	}
	endpoints := op.Endpoint()
	if op.Claims(&meta) != nil || !httpsEndpoint(meta.JWKS) || !httpsEndpoint(endpoints.AuthURL) || !httpsEndpoint(endpoints.TokenURL) {
		return nil, nil, identity.ErrUnavailable
	}
	endpoints.AuthStyle = oauth2.AuthStyleInHeader
	if p.reg.Method == "client_secret_post" {
		endpoints.AuthStyle = oauth2.AuthStyleInParams
	}
	cfg := &oauth2.Config{ClientID: p.ClientID(), ClientSecret: p.reg.Secret, Endpoint: endpoints, RedirectURL: p.callback, Scopes: []string{core.ScopeOpenID}}
	return op, cfg, nil
}

func (p *provider) Start(ctx context.Context, state, nonce, verifier string) (string, error) {
	_, cfg, err := p.discover(core.ClientContext(ctx, p.client))
	if err != nil {
		return "", err
	}
	return cfg.AuthCodeURL(state, core.Nonce(nonce), oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0")), nil
}

func (p *provider) Exchange(ctx context.Context, code, nonce, verifier string, start time.Time) (string, error) {
	ctx = core.ClientContext(ctx, p.client)
	op, cfg, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	token, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return "", identity.ErrUnauthorized
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := op.Verifier(&core.Config{ClientID: p.ClientID()}).Verify(ctx, raw)
	if err != nil || id.Issuer != p.Issuer() || id.Nonce != nonce || id.Subject == "" || len(id.Subject) > 255 || len(id.Audience) != 1 {
		return "", identity.ErrUnauthorized
	}
	var claims struct {
		AuthTime        int64  `json:"auth_time"`
		AuthorizedParty string `json:"azp"`
	}
	if id.Claims(&claims) != nil || claims.AuthorizedParty != "" && claims.AuthorizedParty != p.ClientID() ||
		claims.AuthTime < start.Unix() || claims.AuthTime > id.IssuedAt.Unix() || id.IssuedAt.Unix() > time.Now().Unix() ||
		id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return "", identity.ErrUnauthorized
	}
	return id.Subject, nil
}
