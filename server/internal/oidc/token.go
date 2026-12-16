package oidc

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

const assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

var verifierPattern = regexp.MustCompile(`^[a-zA-Z0-9._~-]{43,128}$`)

type tokenRecord struct {
	Grant   grant
	Source  string
	Expires time.Time
}

type spentCode struct {
	Issuer, History, Client, Redirect, Challenge, TokenKey string
	Expires                                                time.Time
}

func (srv *Server) authenticate(r *http.Request, q url.Values) (*client, error) {
	if q.Has("client_secret") || len(r.Header.Values("Authorization")) > 1 {
		return nil, identity.ErrUnauthorized
	}
	tx, live, err := srv.begin(r.Context())
	if err != nil {
		return nil, err
	}
	if len(r.Header.Values("Authorization")) == 1 {
		id, secret, ok := r.BasicAuth()
		id, errID := url.QueryUnescape(id)
		secret, errSecret := url.QueryUnescape(secret)
		c := live[id]
		if !ok || errID != nil || errSecret != nil || secret == "" || q.Has("client_assertion") || q.Has("client_assertion_type") ||
			q.Has("client_id") && q.Get("client_id") != id || c == nil || !c.Enabled || c.AuthMethod != secretBasic ||
			subtle.ConstantTimeCompare([]byte(c.SecretHash), []byte(digest(secret))) != 1 {
			return nil, identity.ErrUnauthorized
		}
		return c, nil
	}
	if q.Get("client_assertion_type") != assertionType {
		return nil, identity.ErrUnauthorized
	}
	a := parseAssertion(q.Get("client_assertion"))
	if a == nil {
		return nil, identity.ErrUnauthorized
	}
	id := jwtString(a.payload["iss"])
	c := live[id]
	if c == nil || !c.Enabled || c.AuthMethod != privateJWT || q.Has("client_id") && q.Get("client_id") != id {
		return nil, identity.ErrUnauthorized
	}
	jti, expires, ok := a.verify(c, srv.s.Issuer+"/token", srv.s.Now())
	if !ok {
		return nil, identity.ErrUnauthorized
	}
	// Authenticate exactly once even on rejected grants. Only a separate
	// authenticated request is eligible to revoke on confirmed code replay.
	tx.Before(expires)
	if err = tx.Create(identity.Key("assertion", id, jti), true, expires); err != nil {
		return nil, err
	}
	if err = tx.Commit(); errors.Is(err, identity.ErrConflict) {
		return nil, identity.ErrUnauthorized
	}
	return c, err
}

func (srv *Server) token(w http.ResponseWriter, r *http.Request) {
	q, ok := parameters(r)
	if !ok {
		problem(w, 400, "invalid_request")
		return
	}
	c, err := srv.authenticate(r, q)
	if errors.Is(err, identity.ErrUnauthorized) {
		if r.Header.Get("Authorization") != "" {
			w.Header().Set("WWW-Authenticate", `Basic realm="Flint"`)
		}
		problem(w, 401, "invalid_client")
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	if q.Get("grant_type") != "authorization_code" {
		problem(w, 400, "unsupported_grant_type")
		return
	}
	if q.Get("code") == "" || q.Get("redirect_uri") == "" || q.Get("code_verifier") == "" {
		problem(w, 400, "invalid_request")
		return
	}
	if !verifierPattern.MatchString(q.Get("code_verifier")) {
		problem(w, 400, "invalid_grant")
		return
	}
	for range 3 {
		tx, live, err := srv.begin(r.Context())
		if err != nil {
			break
		}
		// Pin client authentication to the registration observed in the
		// exchange or replay batch, even after a credential rotation.
		if now := live[c.ID]; now == nil || !now.Enabled || now.version != c.version {
			problem(w, 401, "invalid_client")
			return
		}
		value, err := srv.exchange(tx, c, q)
		if errors.Is(err, identity.ErrConflict) {
			continue
		}
		if errors.Is(err, identity.ErrUnauthorized) {
			problem(w, 400, "invalid_grant")
			return
		}
		if err != nil {
			break
		}
		reply(w, 200, value)
		return
	}
	unavailable(w)
}

func (srv *Server) exchange(tx *identity.Tx, c *client, q url.Values) (map[string]any, error) {
	codeKey := identity.Key("code", q.Get("code"))
	challenge := digest(q.Get("code_verifier"))
	uri := q.Get("redirect_uri")
	var code codeRecord
	ok, err := tx.Get(codeKey, &code)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, srv.replay(tx, c.ID, codeKey, uri, challenge)
	}
	g := code.Grant
	now := srv.s.Now().UTC().Truncate(time.Second)
	if !now.Before(code.Expires) || g.History != srv.s.History || g.Issuer != srv.s.Issuer ||
		g.Client != c.ID || code.Version != c.version || g.ClientEpoch != c.epoch || g.Sector != c.sector ||
		code.Redirect != uri || !slices.Contains(c.Redirects, uri) || code.Challenge != challenge ||
		!slices.Contains(g.Scopes, "openid") || !subset(g.Scopes, c.scopes) || !subset(g.Claims, c.Claims) {
		return nil, identity.ErrUnauthorized
	}
	tx.Before(code.Expires)
	if _, err = srv.s.Account(tx, g.Account, g.Epoch); err != nil {
		return nil, err
	}
	if err = g.checkSubject(tx); err != nil {
		return nil, err
	}
	if g.ConsentRequired || !c.FirstParty {
		var approved []string
		if _, err = tx.Get(identity.Key("consent", g.Account, g.Client), &approved); err != nil {
			return nil, err
		}
		if !subset(g.Claims, approved) {
			return nil, identity.ErrUnauthorized
		}
	}
	raw, err := tx.Handle("token")
	if err != nil {
		return nil, err
	}
	tokenKey := identity.Key("token", raw)
	expires := now.Add(srv.s.AccessTokenTTL)
	idExpires := now.Add(srv.s.IDTokenTTL)
	tx.Before(expires)
	tx.Before(idExpires)
	hash := sha256.Sum256([]byte(raw))
	claims := map[string]any{"iss": g.Issuer, "sub": g.Subject, "aud": g.Client, "exp": idExpires.Unix(),
		"iat": now.Unix(), "auth_time": code.AuthTime.Unix(), "at_hash": b64.EncodeToString(hash[:16])}
	if code.Nonce != "" {
		claims["nonce"] = code.Nonce
	}
	idToken, err := srv.keys.sign(claims)
	if err != nil {
		return nil, err
	}
	if err = tx.Delete(codeKey); err != nil {
		return nil, err
	}
	if err = tx.Create(tokenKey, tokenRecord{g, codeKey, expires}, expires); err != nil {
		return nil, err
	}
	spent := spentCode{g.Issuer, g.History, g.Client, uri, challenge, tokenKey, expires}
	if err = tx.Create(identity.Key("spent", codeKey), spent, expires); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"access_token": raw, "token_type": "Bearer", "expires_in": int64(srv.s.AccessTokenTTL / time.Second),
		"id_token": idToken, "scope": strings.Join(g.Scopes, " ")}, nil
}

func (g grant) checkSubject(tx *identity.Tx) error {
	sub, err := tx.Subject(g.Account, g.Sector, false)
	if err != nil {
		return err
	}
	if sub != g.Subject {
		return identity.ErrUnauthorized
	}
	return nil
}

func (srv *Server) replay(tx *identity.Tx, clientID, codeKey, uri, challenge string) error {
	var spent spentCode
	ok, err := tx.Get(identity.Key("spent", codeKey), &spent)
	if err != nil {
		return err
	}
	if !ok || spent.Issuer != srv.s.Issuer || spent.History != srv.s.History || spent.Client != clientID ||
		spent.Redirect != uri || spent.Challenge != challenge || !srv.s.Now().Before(spent.Expires) {
		return identity.ErrUnauthorized
	}
	var token tokenRecord
	found, err := tx.Get(spent.TokenKey, &token)
	if err != nil {
		return err
	}
	if !found || token.Source != codeKey || token.Grant.Client != clientID || !token.Expires.Equal(spent.Expires) ||
		token.Grant.Issuer != spent.Issuer || token.Grant.History != spent.History {
		return identity.ErrUnauthorized
	}
	tx.Before(token.Expires)
	if err = tx.Delete(spent.TokenKey); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return identity.ErrUnauthorized
}

func (srv *Server) userInfo(w http.ResponseWriter, r *http.Request) {
	scheme, raw, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(r.Header.Values("Authorization")) != 1 ||
		len(raw) != 43 || r.URL.Query().Has("access_token") || r.ContentLength != 0 {
		invalidToken(w)
		return
	}
	tx, live, err := srv.begin(r.Context())
	if err != nil {
		unavailable(w)
		return
	}
	value, err := srv.disclose(tx, live, raw)
	if err == nil {
		err = tx.Commit()
	}
	if errors.Is(err, identity.ErrUnauthorized) {
		invalidToken(w)
		return
	}
	if err != nil {
		unavailable(w)
		return
	}
	reply(w, 200, value)
}

func invalidToken(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	problem(w, 401, "invalid_token")
}

func (srv *Server) disclose(tx *identity.Tx, live registry, raw string) (map[string]any, error) {
	var token tokenRecord
	found, err := tx.Get(identity.Key("token", raw), &token)
	if err != nil {
		return nil, err
	}
	g := token.Grant
	c := live[g.Client]
	if !found || g.Issuer != srv.s.Issuer || g.History != srv.s.History || !srv.s.Now().Before(token.Expires) ||
		c == nil || !c.Enabled || c.epoch != g.ClientEpoch || c.sector != g.Sector ||
		!slices.Contains(c.scopes, "openid") || !slices.Contains(g.Scopes, "openid") {
		return nil, identity.ErrUnauthorized
	}
	tx.Before(token.Expires)
	account, err := srv.s.Account(tx, g.Account, g.Epoch)
	if err != nil {
		return nil, err
	}
	if err = g.checkSubject(tx); err != nil {
		return nil, err
	}
	result := map[string]any{"sub": g.Subject}
	if len(g.Claims) == 0 {
		return result, nil
	}
	var consent []string
	requires := g.ConsentRequired || !c.FirstParty
	if requires {
		if _, err = tx.Get(identity.Key("consent", g.Account, c.ID), &consent); err != nil {
			return nil, err
		}
	}
	var profile map[string]string
	if slices.Contains(g.Scopes, "profile") && slices.Contains(c.scopes, "profile") {
		if _, err = tx.Get(identity.Key("profile", g.Account), &profile); err != nil {
			return nil, err
		}
	}
	for _, name := range g.Claims {
		scope := claimScope(name)
		if scope == "" || !slices.Contains(c.scopes, scope) || !slices.Contains(g.Scopes, scope) || !slices.Contains(c.Claims, name) ||
			requires && !slices.Contains(consent, name) {
			continue
		}
		switch name {
		case "email":
			result[name] = account.Email
		case "email_verified":
			result[name] = true
		default:
			if profile[name] != "" {
				result[name] = profile[name]
			}
		}
	}
	return result, nil
}
