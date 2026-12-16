// Package oidc serves Flint's Authorization Code profile.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

type Server struct {
	s       *identity.Service
	clients map[string]*client
	keys    signingKeys
	policy  policyID
}

type policyID struct {
	Issuer                      string
	ClientRevision, KeyRevision uint64
	ClientsHash, KeysHash       string
}

type approval struct {
	Owner, Sector, Hash string
	Enabled             bool
	Version             uint64
}

type publishedKey struct {
	Hash      string
	KeepUntil time.Time
}

// Only fingerprints and immutable ownership records are shared with storage.
// Every transaction checks that the local approved files are still current.
type policy struct {
	policyID
	Clients map[string]approval
	Keys    map[string]publishedKey
	Active  string
	MaxTTL  time.Duration
}

const policyKey = "oidc-policy"

var errPolicy = errors.New("stale or inconsistent OIDC policy")

func fingerprint(v any) string {
	encoded, _ := json.Marshal(v)
	return identity.Digest(encoded)
}

// ValidateFiles checks the local syntax and cryptographic material before
// opening network resources. New repeats validation before reconciling policy.
func ValidateFiles(clientsFile, keysFile string) error {
	if _, err := readClients(clientsFile); err != nil {
		return err
	}
	_, err := loadKeys(keysFile)
	return err
}

func New(s *identity.Service, clientsFile, keysFile string) (*Server, error) {
	doc, err := readClients(clientsFile)
	if err != nil {
		return nil, err
	}
	ring, err := loadKeys(keysFile)
	if err != nil {
		return nil, err
	}
	srv := &Server{
		s: s, keys: ring, clients: map[string]*client{},
		policy: policyID{s.Issuer, doc.Revision, ring.revision, fingerprint(doc), fingerprint([]any{ring.active, ring.public})},
	}
	for _, c := range doc.Clients {
		srv.clients[c.ID] = c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for range 3 {
		err = srv.reconcile(ctx)
		if !errors.Is(err, identity.ErrConflict) {
			break
		}
	}
	if err != nil {
		return nil, err
	}
	return srv, nil
}

func (srv *Server) reconcile(ctx context.Context) error {
	tx := srv.s.Begin(ctx)
	var p policy
	found, err := tx.Get(policyKey, &p)
	if err != nil {
		return err
	}
	id := srv.policy
	if !found {
		p.Clients = map[string]approval{}
		p.Keys = map[string]publishedKey{}
	} else if p.Issuer != id.Issuer || id.ClientRevision < p.ClientRevision || id.KeyRevision < p.KeyRevision ||
		id.ClientRevision == p.ClientRevision && id.ClientsHash != p.ClientsHash ||
		id.KeyRevision == p.KeyRevision && id.KeysHash != p.KeysHash || p.Keys == nil || p.Clients == nil {
		return errPolicy
	}
	// Every client remains present after disablement. The ownership label
	// is the operator's attestation of continuous administrative control.
	for name, old := range p.Clients {
		c := srv.clients[name]
		if c == nil || c.sector != old.Sector || c.Owner != old.Owner {
			return errPolicy
		}
	}
	for name, c := range srv.clients {
		old, exists := p.Clients[name]
		content := *c
		content.Enabled = false
		hash := fingerprint(content)
		if exists && old.Enabled != c.Enabled && old.Hash != hash {
			return errPolicy
		}
		c.version = old.Version
		if !exists || old.Hash != hash || old.Enabled != c.Enabled {
			if !exists || old.Hash != hash || c.Enabled {
				if err := c.checkManifest(ctx, nil); err != nil {
					return err
				}
			}
			c.version = id.ClientRevision
			p.Clients[name] = approval{c.Owner, c.sector, hash, c.Enabled, c.version}
			if err := tx.Audit("operator", name, "client-registration"); err != nil {
				return err
			}
		}
	}
	if err := srv.rotate(&p); err != nil {
		return err
	}
	if p.KeyRevision != id.KeyRevision {
		if err := tx.Audit("operator", srv.keys.active, "signing-keys"); err != nil {
			return err
		}
	}
	if p.policyID != id || p.MaxTTL < srv.s.IDTokenTTL {
		p.policyID = id
		p.MaxTTL = max(p.MaxTTL, srv.s.IDTokenTTL)
		if err := tx.Put(policyKey, p, time.Time{}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (srv *Server) rotate(p *policy) error {
	now := srv.s.Now()
	if p.Active != "" && p.Active != srv.keys.active {
		k := p.Keys[p.Active]
		k.KeepUntil = now.Add(p.MaxTTL)
		p.Keys[p.Active] = k
		p.MaxTTL = 0
	}
	p.Active = srv.keys.active
	listed := map[string]bool{}
	for _, j := range srv.keys.public.Keys {
		fp := digest(j.N)
		k, exists := p.Keys[j.Kid]
		if exists && (k.Hash != fp || j.Kid == p.Active && !k.KeepUntil.IsZero()) {
			return errPolicy
		}
		for kid, prior := range p.Keys {
			if kid != j.Kid && prior.Hash == fp {
				return errPolicy
			}
		}
		k.Hash = fp
		p.Keys[j.Kid] = k
		listed[j.Kid] = true
	}
	for kid, k := range p.Keys {
		if !listed[kid] && now.Before(k.KeepUntil) {
			return errPolicy
		}
	}
	return nil
}

func (srv *Server) begin(ctx context.Context) (*identity.Tx, error) {
	tx := srv.s.Begin(ctx)
	var id policyID
	ok, err := tx.Get(policyKey, &id)
	if err != nil {
		return nil, err
	}
	if !ok || id != srv.policy {
		return nil, errPolicy
	}
	return tx, nil
}

func (srv *Server) Register(mux *http.ServeMux) {
	for pattern, handler := range map[string]http.HandlerFunc{
		"GET /.well-known/openid-configuration": srv.discovery,
		"GET /jwks":                             srv.jwks,
		"GET /authorize":                        srv.authorize,
		"POST /authorize":                       srv.authorize,
		"POST /token":                           srv.token,
		"GET /userinfo":                         srv.userInfo,
		"POST /userinfo":                        srv.userInfo,
		"POST /api/resume":                      srv.resume,
		"GET /api/consent":                      srv.consent,
		"POST /api/consent":                     srv.consent,
		"GET /api/consents":                     srv.consents,
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Referrer-Policy", "no-referrer")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			handler(w, r)
		})
	}
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"error": code})
}

func unavailable(w http.ResponseWriter) {
	problem(w, http.StatusServiceUnavailable, "temporarily_unavailable")
}

// Ready fences replicas still serving an older client or signing policy.
func (srv *Server) Ready(ctx context.Context) error {
	tx, err := srv.begin(ctx)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (srv *Server) jwks(w http.ResponseWriter, r *http.Request) {
	if srv.Ready(r.Context()) != nil {
		unavailable(w)
		return
	}
	reply(w, 200, srv.keys.public)
}

func (srv *Server) discovery(w http.ResponseWriter, r *http.Request) {
	i := srv.s.Issuer
	reply(w, 200, map[string]any{
		"issuer": i, "authorization_endpoint": i + "/authorize", "token_endpoint": i + "/token",
		"userinfo_endpoint": i + "/userinfo", "jwks_uri": i + "/jwks",
		"response_types_supported": []string{"code"}, "response_modes_supported": []string{"query"},
		"grant_types_supported": []string{"authorization_code"}, "subject_types_supported": []string{"pairwise"},
		"code_challenge_methods_supported":                 []string{"S256"},
		"id_token_signing_alg_values_supported":            []string{"RS256"},
		"token_endpoint_auth_methods_supported":            []string{privateJWT, secretBasic},
		"token_endpoint_auth_signing_alg_values_supported": []string{"RS256"},
		"claims_supported":                                 append([]string{"iss", "aud", "exp", "sub", "iat", "auth_time", "nonce"}, claimNames...),
		"scopes_supported":                                 scopeNames, "request_parameter_supported": false, "request_uri_parameter_supported": false,
		"claims_parameter_supported": false,
	})
}
