// Package oidc serves Flint's Authorization Code profile.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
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
	// Hash and Enabled pin the original file entry. A Web-created client
	// has no source file row. Live edits never overwrite the baseline.
	Owner, Sector, Hash string
	Enabled             bool
	Public              bool
	Version             uint64
	Epoch               uint64
	Managed             *client `json:",omitempty"`
}

type publishedKey struct {
	Hash      string
	KeepUntil time.Time
}

// The encrypted policy holds file fingerprints, ownership and Web-managed
// registrations. Every transaction checks that its approved files are current.
type policy struct {
	policyID
	Clients map[string]approval
	Keys    map[string]publishedKey
	Active  string
	MaxTTL  time.Duration
}

const policyKey = "oidc-policy"

// Fence older replicas that cannot enforce audience, family or logout.
const registryFormat = "registry-v3:"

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

func loadServer(s *identity.Service, clientsFile, keysFile string) (*Server, error) {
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
		policy: policyID{s.Issuer, doc.Revision, ring.revision, registryFormat + fingerprint(doc), fingerprint([]any{ring.active, ring.public})},
	}
	for _, c := range doc.Clients {
		srv.clients[c.ID] = c
	}
	return srv, nil
}

// New reconciles registration and signing material during offline
// initialization. Replica startup can never create or update policy.
func New(s *identity.Service, clientsFile, keysFile string) (*Server, error) {
	if !s.Initializing() {
		return nil, identity.ErrUnavailable
	}
	srv, err := loadServer(s, clientsFile, keysFile)
	if err != nil {
		return nil, err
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
	srv.filterClaims()
	s.ClientIDsTx = srv.ClientIDsTx
	return srv, nil
}

// OpenReplica verifies the published policy and signing ring without
// reconciling, fetching manifests, or extending key lifetimes.
func OpenReplica(ctx context.Context, s *identity.Service, clientsFile, keysFile string) (*Server, error) {
	if err := s.Ready(ctx); err != nil {
		return nil, err
	}
	srv, err := loadServer(s, clientsFile, keysFile)
	if err != nil {
		return nil, err
	}
	srv.filterClaims()
	tx := s.Begin(ctx)
	p, _, err := srv.current(tx)
	if err != nil {
		return nil, err
	}
	if p.Active != srv.keys.active || p.MaxTTL < s.IDTokenTTL || p.Keys == nil {
		return nil, errPolicy
	}
	for _, key := range srv.keys.public.Keys {
		if p.Keys[key.Kid].Hash != digest(key.N) {
			return nil, errPolicy
		}
	}
	if err := srv.rotate(p); err != nil {
		return nil, err
	}
	for id := range srv.clients {
		if p.Clients[id].Hash == "" {
			return nil, errPolicy
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return srv, nil
}

func (srv *Server) filterClaims() {
	for _, c := range srv.clients {
		c.Claims = identity.WithoutRetiredClaim(c.Claims)
	}
}

// The old file-only policy recorded the file revision of each last change,
// with no disablement history. Only an enabled revision-one registration is
// known to have been uninterrupted. Preserve the subject in every case.
func (p *policy) upgrade(tx *identity.Tx, files map[string]*client) error {
	raw, managed := strings.CutPrefix(p.ClientsHash, "registry-v1:")
	if !managed {
		raw, managed = strings.CutPrefix(p.ClientsHash, "registry-v2:")
	}
	if hash, ok := decoded(raw); !ok || len(hash) != 32 {
		return errPolicy
	}
	for id, row := range p.Clients {
		if !managed && (row.Managed != nil || row.Epoch != 0 || row.Version == 0 || row.Version > p.ClientRevision) {
			return errPolicy
		}
		revoke := !managed && (!row.Enabled || row.Version > 1)
		source := row.Managed
		if source == nil {
			source = files[id]
		}
		// Invalidate pending flows and codes that may request the old claim.
		// Existing tokens still pass through the current UserInfo allowlist.
		if revoke || source != nil && slices.Contains(source.Claims, identity.RetiredUsername) {
			if row.Managed != nil {
				row.Managed.Claims = identity.WithoutRetiredClaim(row.Managed.Claims)
			}
			if !row.advance(revoke) {
				return errPolicy
			}
			p.Clients[id] = row
		}
	}
	p.ClientsHash = registryFormat + raw
	return tx.Audit("operator", policyKey, "client-registration")
}

func (srv *Server) reconcile(ctx context.Context) error {
	tx := srv.s.Begin(ctx)
	var p policy
	found, err := tx.Get(policyKey, &p)
	if err != nil {
		return err
	}
	id := srv.policy
	upgrade := found && !strings.HasPrefix(p.ClientsHash, registryFormat)
	if upgrade {
		if err := p.upgrade(tx, srv.clients); err != nil {
			return err
		}
	}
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
	owners := map[string]string{}
	for name, old := range p.Clients {
		if owners[old.Sector] != "" && owners[old.Sector] != old.Owner {
			return errPolicy
		}
		owners[old.Sector] = old.Owner
		c := srv.clients[name]
		if old.Hash == "" {
			if c != nil || old.Managed == nil {
				return errPolicy
			}
			continue
		}
		if c == nil || c.sector != old.Sector || c.Owner != old.Owner {
			return errPolicy
		}
	}
	for name, c := range srv.clients {
		if owners[c.sector] != "" && owners[c.sector] != c.Owner {
			return errPolicy
		}
		old, exists := p.Clients[name]
		content := *c
		content.Enabled = false
		hash := fingerprint(content)
		if exists && old.Enabled == c.Enabled && old.Hash == hash {
			continue
		}
		if slices.Contains(c.Claims, identity.RetiredUsername) {
			return errClients
		}
		if old.Managed != nil || exists && (old.Public != (c.AuthMethod == publicNative) || old.Enabled != c.Enabled && old.Hash != hash) {
			return errPolicy
		}
		if !exists || old.Hash != hash || c.Enabled {
			if err := c.checkManifest(ctx, nil); err != nil {
				return err
			}
		}
		if !old.advance(exists && old.Enabled && !c.Enabled) {
			return errPolicy
		}
		old.Owner, old.Sector, old.Hash, old.Enabled = c.Owner, c.sector, hash, c.Enabled
		old.Public = c.AuthMethod == publicNative
		p.Clients[name] = old
		if err := tx.Audit("operator", name, "client-registration"); err != nil {
			return err
		}
	}
	for _, c := range srv.clients {
		if c.ResourceClientID == "" || p.Clients[c.ID].Managed != nil {
			continue
		}
		target := p.Clients[c.ResourceClientID]
		if target.Public || target.Sector != c.sector || target.Owner != c.Owner {
			return errPolicy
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
	if upgrade || p.policyID != id || p.MaxTTL < srv.s.IDTokenTTL {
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

func (a *approval) advance(revoke bool) bool {
	if a.Version == ^uint64(0) || revoke && a.Epoch == ^uint64(0) {
		return false
	}
	a.Version++
	if revoke {
		a.Epoch++
	}
	return true
}

type registry map[string]*client

// Build a transaction-local projection. A replica's immutable file inputs
// can be shared across requests, but its previous live decisions cannot.
func (srv *Server) current(tx *identity.Tx) (*policy, registry, error) {
	var p policy
	ok, err := tx.Get(policyKey, &p)
	if err != nil {
		return nil, nil, err
	}
	if !ok || p.policyID != srv.policy || p.Clients == nil {
		return nil, nil, errPolicy
	}
	live := make(registry, len(p.Clients))
	for id, row := range p.Clients {
		source := row.Managed
		if source == nil {
			source = srv.clients[id]
		} else if !source.valid() {
			return nil, nil, errPolicy
		}
		if source == nil || source.ID != id || source.sector != row.Sector || source.Owner != row.Owner || row.Version == 0 || (source.AuthMethod == publicNative) != row.Public {
			return nil, nil, errPolicy
		}
		c := *source
		c.version, c.epoch = row.Version, row.Epoch
		live[id] = &c
	}
	return &p, live, nil
}

func (srv *Server) begin(ctx context.Context) (*identity.Tx, registry, error) {
	tx := srv.s.Begin(ctx)
	_, live, err := srv.current(tx)
	return tx, live, err
}

func (srv *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /avatar", srv.avatar)
	for pattern, handler := range map[string]http.HandlerFunc{
		"GET /.well-known/openid-configuration": srv.discovery,
		"GET /jwks":                             srv.jwks,
		"GET /authorize":                        srv.authorize,
		"POST /authorize":                       srv.authorize,
		"POST /token":                           srv.token,
		"POST /introspect":                      srv.introspect,
		"POST /revoke":                          srv.revoke,
		"GET /end_session":                      srv.endSession,
		"POST /end_session":                     srv.endSession,
		"GET /userinfo":                         srv.userInfo,
		"POST /userinfo":                        srv.userInfo,
		"GET /api/flow":                         srv.requester,
		"POST /api/disconnect":                  srv.disconnect,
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
	tx, _, err := srv.begin(ctx)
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
		"revocation_endpoint": i + "/revoke", "introspection_endpoint": i + "/introspect",
		"revocation_endpoint_auth_methods_supported":    []string{privateJWT, secretBasic, publicNative},
		"introspection_endpoint_auth_methods_supported": []string{privateJWT, secretBasic},
		"end_session_endpoint":                          i + "/end_session", "backchannel_logout_supported": true,
		"backchannel_logout_session_supported": false,
		"response_types_supported":             []string{"code"}, "response_modes_supported": []string{"query"},
		"grant_types_supported": []string{"authorization_code", "refresh_token"}, "subject_types_supported": []string{"pairwise"},
		"code_challenge_methods_supported":                 []string{"S256"},
		"id_token_signing_alg_values_supported":            []string{"RS256"},
		"token_endpoint_auth_methods_supported":            []string{privateJWT, secretBasic, publicNative},
		"token_endpoint_auth_signing_alg_values_supported": []string{"RS256"},
		"claims_supported":                                 append([]string{"iss", "aud", "exp", "sub", "iat", "auth_time", "nonce"}, claimNames...),
		"scopes_supported":                                 append(slices.Clone(scopeNames), "api", "offline_access"), "request_parameter_supported": false, "request_uri_parameter_supported": false,
		"claims_parameter_supported": false,
	})
}
