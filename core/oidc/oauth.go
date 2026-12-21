package oidc

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
)

// Only operator registrations with the same verified owner may share an
// API grant. A self-service registration cannot act as either endpoint.
func (c *client) canTarget(api *client) bool {
	return api != nil && api.ID == c.ResourceClientID && api.Enabled && api.AuthMethod != publicNative &&
		c.selfOwner == "" && api.selfOwner == "" && c.Owner != "" && api.Owner == c.Owner
}

func (srv *Server) resourceURI(id string) string { return srv.s.Issuer + "/resources/" + id }

// Neither code exchange nor refresh can expand or redirect the grant.
func (srv *Server) binding(g grant, q url.Values) bool {
	return (!q.Has("scope") || q.Get("scope") == strings.Join(g.Scopes, " ")) &&
		(!q.Has("resource") || g.Resource != "" && q.Get("resource") == srv.resourceURI(g.Resource))
}

// RP-initiated end_session inserts a marker until the immutable lifetime
// ceiling. Ordinary issuer session expiry and local sign-out are independent.
func (srv *Server) checkSession(tx *identity.Tx, live registry, g grant) error {
	c := live[g.Client]
	if c == nil || !c.Enabled || c.epoch != g.ClientEpoch ||
		g.Session == "" || !srv.s.Now().Before(g.Deadline) || g.Issuer != srv.s.Issuer || g.History != srv.s.History ||
		!slices.Contains(c.scopes, "openid") || !slices.Contains(g.Scopes, "openid") ||
		(g.Resource != "") != slices.Contains(g.Scopes, "api") ||
		(g.Resource != "" || g.Family != "") && (c.version != g.ClientVersion || !c.permits(g.Scopes)) {
		return identity.ErrUnauthorized
	}
	if g.Resource != "" && (!c.canTarget(live[g.Resource]) || live[g.Resource].version != g.ResourceVersion) {
		return identity.ErrUnauthorized
	}
	ended, err := tx.Get(identity.Key("ended", g.Session), nil)
	if err != nil {
		return err
	}
	if ended {
		return identity.ErrUnauthorized
	}
	tx.Before(g.Deadline)
	return nil
}

func (srv *Server) active(tx *identity.Tx, live registry, g grant) (*identity.Account, identity.Connection, error) {
	var none identity.Connection
	if err := srv.checkSession(tx, live, g); err != nil {
		return nil, none, err
	}
	account, err := srv.s.Account(tx, g.Account, g.Epoch)
	if err != nil {
		return nil, none, err
	}
	if err := g.checkSubject(tx); err != nil {
		return nil, none, err
	}
	connection, err := tx.Connection(g.Account, g.Client)
	if err != nil {
		return nil, none, err
	}
	if !connection.Connected || connection.GrantGeneration != g.Generation.Grant || g.Generation.Consent == 0 {
		return nil, none, identity.ErrUnauthorized
	}
	return account, connection, nil
}

func (srv *Server) checkAccess(tx *identity.Tx, live registry, token tokenRecord) (*identity.Account, identity.Connection, error) {
	g := token.Grant
	var none identity.Connection
	if !srv.s.Now().Before(token.Expires) || (g.Family != "") != slices.Contains(g.Scopes, "offline_access") {
		return nil, none, identity.ErrUnauthorized
	}
	tx.Before(token.Expires)
	if g.Family != "" {
		family, ok, err := srv.family(tx, g.Family, g.Client, token.Source)
		if err != nil {
			return nil, none, err
		}
		if !ok || family.Grant.Account != g.Account {
			return nil, none, identity.ErrUnauthorized
		}
	}
	return srv.active(tx, live, g)
}

// A single family record is the revocation guard shared by all access
// and refresh tokens descended from one code. Never store a bearer secret.
type refreshFamily struct {
	Grant           grant
	Source, Current string
}

type refreshRef struct {
	Family, Source, Client string
}

func (srv *Server) family(tx *identity.Tx, key, clientID, source string) (refreshFamily, bool, error) {
	var f refreshFamily
	ok, err := tx.Get(key, &f)
	g := f.Grant
	return f, ok && key == identity.Key("family", source) && g.Family == key && f.Source == source &&
		g.Issuer == srv.s.Issuer && g.History == srv.s.History && g.Client == clientID && srv.s.Now().Before(g.Deadline), err
}

func (srv *Server) revokeFamily(tx *identity.Tx, key, clientID, source string) error {
	_, ok, err := srv.family(tx, key, clientID, source)
	if err != nil || !ok {
		return err
	}
	return tx.Delete(key)
}

// Mint runs inside the caller's transaction, including the first exchange
// and every rotation. The caller discloses the result only after commit.
func (srv *Server) mint(tx *identity.Tx, g grant, source string, first bool) (map[string]any, time.Time, error) {
	now := srv.s.Now().UTC().Truncate(time.Second)
	expires := now.Add(srv.s.AccessTokenTTL)
	if g.Deadline.Before(expires) {
		expires = g.Deadline.Truncate(time.Second)
	}
	tx.Before(expires)
	access, err := tx.Handle("token")
	if err != nil {
		return nil, time.Time{}, err
	}
	if err = tx.Create(identity.Key("token", access), tokenRecord{g, source, expires}, expires); err != nil {
		return nil, time.Time{}, err
	}
	result := map[string]any{"access_token": access, "token_type": "Bearer", "scope": strings.Join(g.Scopes, " "), "expires_in": expires.Unix() - now.Unix()}
	if g.Family != "" {
		refresh, err := tx.Handle("refresh")
		if err != nil {
			return nil, time.Time{}, err
		}
		key := identity.Key("refresh", refresh)
		if err = tx.Create(key, refreshRef{g.Family, source, g.Client}, g.Deadline); err != nil {
			return nil, time.Time{}, err
		}
		save := tx.Put
		if first {
			save = tx.Create
		}
		if err = save(g.Family, refreshFamily{g, source, key}, g.Deadline); err != nil {
			return nil, time.Time{}, err
		}
		result["refresh_token"] = refresh
	}
	return result, expires, nil
}

func (srv *Server) rotateRefresh(tx *identity.Tx, live registry, c *client, q url.Values) (map[string]any, error) {
	key := identity.Key("refresh", q.Get("refresh_token"))
	var link refreshRef
	found, err := tx.Get(key, &link)
	if err != nil {
		return nil, err
	}
	if !found || link.Client != c.ID || !c.AllowRefresh {
		return nil, identity.ErrUnauthorized
	}
	family, ok, err := srv.family(tx, link.Family, c.ID, link.Source)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, identity.ErrUnauthorized
	}
	if family.Current != key {
		// The handle belongs to this client but was already rotated.
		// Retire the entire family, including all access tokens, atomically.
		if err = tx.Delete(link.Family); err != nil {
			return nil, err
		}
		if err = tx.Audit(c.ID, c.ID, "refresh-replay"); err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return nil, identity.ErrUnauthorized
	}
	g := family.Grant
	if !srv.binding(g, q) {
		return nil, identity.ErrUnauthorized
	}
	_, connection, err := srv.active(tx, live, g)
	if err != nil {
		return nil, err
	}
	if connection.Generation() != g.Generation || !subset(g.Claims, connection.Claims) {
		return nil, identity.ErrUnauthorized
	}
	need, err := tx.NeedsTerms(g.Account)
	if err != nil {
		return nil, err
	}
	if need {
		return nil, identity.ErrUnauthorized
	}
	value, _, err := srv.mint(tx, g, link.Source, false)
	if err != nil {
		return nil, err
	}
	return value, tx.Commit()
}

func (srv *Server) introspect(w http.ResponseWriter, r *http.Request) {
	srv.grantRequest(w, r, "introspect", srv.inspect)
}

func (srv *Server) inspect(tx *identity.Tx, live registry, c *client, q url.Values) (map[string]any, error) {
	var token tokenRecord
	found, err := tx.Get(identity.Key("token", q.Get("token")), &token)
	if err != nil {
		return nil, err
	}
	g := token.Grant
	aud := g.Resource
	if aud == "" {
		aud = g.Client
	}
	if !found || c.ID != aud || c.AuthMethod == publicNative {
		return nil, identity.ErrUnauthorized
	}
	a, _, err := srv.checkAccess(tx, live, token)
	if err != nil {
		return nil, err
	}
	value := map[string]any{"active": true, "client_id": g.Client, "iss": g.Issuer, "sub": g.Subject,
		"aud": aud, "exp": token.Expires.Unix(), "scope": strings.Join(g.Scopes, " "), "token_type": "Bearer"}
	if g.CheckRecovery && c.CheckRecovery && c.FirstParty && g.Resource == "" {
		value["recovery_locked"] = a.Admin || a.RecoveryLocked
	}
	return value, tx.Commit()
}

func (srv *Server) revoke(w http.ResponseWriter, r *http.Request) {
	srv.grantRequest(w, r, "revoke", srv.retire)
}

// Unknown tokens and tokens owned by another client produce the same
// empty success. Revoking any member retires its entire refresh family.
func (srv *Server) retire(tx *identity.Tx, _ registry, c *client, q url.Values) (map[string]any, error) {
	raw := q.Get("token")
	key := identity.Key("token", raw)
	var token tokenRecord
	ok, err := tx.Get(key, &token)
	if err != nil {
		return nil, err
	}
	if g := token.Grant; ok && g.Client == c.ID && g.History == srv.s.History && g.Issuer == srv.s.Issuer {
		if g.Family != "" {
			if err = srv.revokeFamily(tx, g.Family, c.ID, token.Source); err != nil {
				return nil, err
			}
		}
		if err = tx.Delete(key); err != nil {
			return nil, err
		}
	} else {
		var ref refreshRef
		ok, err := tx.Get(identity.Key("refresh", raw), &ref)
		if err != nil {
			return nil, err
		}
		if ok && ref.Client == c.ID {
			if err = srv.revokeFamily(tx, ref.Family, c.ID, ref.Source); err != nil {
				return nil, err
			}
		}
	}
	return nil, tx.Commit()
}
