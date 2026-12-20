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
	Family                                                 string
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
	if !q.Has("client_assertion_type") && !q.Has("client_assertion") && r.URL.Path != "/introspect" {
		c := live[q.Get("client_id")]
		if c != nil && c.Enabled && c.AuthMethod == publicNative {
			return c, nil
		}
		return nil, identity.ErrUnauthorized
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
	jti, expires, ok := a.verify(c, srv.s.Issuer+r.URL.Path, srv.s.Now())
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

type grantOperation func(*identity.Tx, registry, *client, url.Values) (map[string]any, error)

func (srv *Server) token(w http.ResponseWriter, r *http.Request) {
	srv.grantRequest(w, r, "token", srv.issue)
}

func (srv *Server) grantRequest(w http.ResponseWriter, r *http.Request, stage string, op grantOperation) {
	start := time.Now()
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
	success := false
	defer func() { srv.s.ObserveProtocol(c.ID, stage, success, start) }()
	if stage != "token" && q.Get("token") == "" {
		problem(w, 400, "invalid_request")
		return
	}
	if stage == "token" {
		switch q.Get("grant_type") {
		case "authorization_code":
			if q.Get("code") == "" || q.Get("redirect_uri") == "" || q.Get("code_verifier") == "" || q.Has("refresh_token") {
				problem(w, 400, "invalid_request")
				return
			}
			if !verifierPattern.MatchString(q.Get("code_verifier")) {
				problem(w, 400, "invalid_grant")
				return
			}
		case "refresh_token":
			if q.Get("refresh_token") == "" || q.Has("code") {
				problem(w, 400, "invalid_request")
				return
			}
		default:
			problem(w, 400, "unsupported_grant_type")
			return
		}
	}
	for range 3 {
		tx, live, err := srv.begin(r.Context())
		if err != nil {
			break
		}
		// Recheck the authenticated registration on every transaction attempt.
		if now := live[c.ID]; now == nil || !now.Enabled || now.version != c.version {
			problem(w, 401, "invalid_client")
			return
		}
		value, err := op(tx, live, c, q)
		if errors.Is(err, identity.ErrConflict) {
			continue
		}
		if errors.Is(err, identity.ErrUnauthorized) {
			if stage == "introspect" {
				reply(w, 200, map[string]bool{"active": false})
				return
			}
			problem(w, 400, "invalid_grant")
			return
		}
		if err != nil {
			break
		}
		success = true
		if stage == "revoke" {
			w.WriteHeader(200)
			return
		}
		reply(w, 200, value)
		return
	}
	unavailable(w)
}

func (srv *Server) issue(tx *identity.Tx, live registry, c *client, q url.Values) (map[string]any, error) {
	if q.Get("grant_type") == "refresh_token" {
		return srv.rotateRefresh(tx, live, c, q)
	}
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
		!c.permits(g.Scopes) || !subset(g.Claims, c.Claims) || !srv.binding(g, q) ||
		(g.Resource != "" || slices.Contains(g.Scopes, "offline_access")) && !code.Confirmed {
		return nil, identity.ErrUnauthorized
	}
	tx.Before(code.Expires)
	if err = srv.checkSession(tx, live, g); err != nil {
		return nil, err
	}
	need, err := tx.NeedsTerms(g.Account)
	if err != nil {
		return nil, err
	}
	if need {
		return nil, identity.ErrUnauthorized
	}
	if _, err = srv.s.Account(tx, g.Account, g.Epoch); err != nil {
		return nil, err
	}
	if err = g.checkSubject(tx); err != nil {
		return nil, err
	}
	if err = tx.Connect(g.Account, c.ID, g.Generation, g.Claims, code.Confirmed); err != nil {
		return nil, err
	}
	if err = tx.Subscribe(g.Account, c.ID, g.Subject, c.EventsURI, c.BackchannelLogoutURI); err != nil {
		return nil, err
	}
	if slices.Contains(g.Scopes, "offline_access") {
		g.Family = identity.Key("family", codeKey)
	}
	value, expires, err := srv.mint(tx, g, codeKey, true)
	if err != nil {
		return nil, err
	}
	raw := value["access_token"].(string)
	tokenKey := identity.Key("token", raw)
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
	if g.Family != "" {
		expires = g.Deadline
	}
	spent := spentCode{g.Issuer, g.History, g.Client, uri, challenge, tokenKey, expires, g.Family}
	if err = tx.Create(identity.Key("spent", codeKey), spent, expires); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	value["id_token"] = idToken
	return value, nil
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
	if spent.Family != "" {
		tx.Before(spent.Expires)
		if err := srv.revokeFamily(tx, spent.Family, clientID, codeKey); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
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
	start := time.Now()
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
	var token tokenRecord
	found, err := tx.Get(identity.Key("token", raw), &token)
	if err != nil {
		unavailable(w)
		return
	}
	if !found || live[token.Grant.Client] == nil {
		invalidToken(w)
		return
	}
	defer func() { srv.s.ObserveProtocol(token.Grant.Client, "userinfo", err == nil, start) }()
	value, err := srv.disclose(tx, live, token)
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

func (srv *Server) disclose(tx *identity.Tx, live registry, token tokenRecord) (map[string]any, error) {
	g := token.Grant
	if g.Resource != "" {
		return nil, identity.ErrUnauthorized
	}
	c := live[g.Client]
	account, connection, err := srv.checkAccess(tx, live, token)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"sub": g.Subject}
	if len(g.Claims) == 0 || g.Generation.Consent != connection.ConsentGeneration {
		return result, nil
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
			!slices.Contains(connection.Claims, name) {
			continue
		}
		switch name {
		case "email":
			result[name] = account.Email
		case "email_verified":
			result[name] = true
		case "picture":
			if profile[name] != "" {
				result[name] = profile[name]
			} else if uploaded, err := tx.Get(identity.Key("avatar", g.Account), nil); err != nil {
				return nil, err
			} else if uploaded {
				result[name] = srv.s.Issuer + "/avatar"
			}
		default:
			if profile[name] != "" {
				result[name] = profile[name]
			}
		}
	}
	return result, nil
}
