package oidc

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/outbound"
)

// ClientRegistration is the editable portion of a client. The API never
// accepts a stored digest, a caller-supplied Basic secret or a private JWK.
type ClientRegistration struct {
	ClientOptions
	ClientName              string         `json:"client_name"`
	RedirectURIs            []string       `json:"redirect_uris"`
	SectorOwner             string         `json:"sector_owner"`
	SectorIdentifierURI     optionalString `json:"sector_identifier_uri,omitempty"`
	Scopes                  []string       `json:"scopes"`
	Claims                  []string       `json:"claims"`
	FirstParty              bool           `json:"first_party"`
	TokenEndpointAuthMethod string         `json:"token_endpoint_auth_method"`
	JWKS                    *keySet        `json:"jwks,omitempty"`
	Approved                bool           `json:"approved"`
}

type ClientCommand struct {
	Action       string              `json:"action"`
	ClientID     string              `json:"client_id"`
	Version      string              `json:"version"`
	Registration *ClientRegistration `json:"registration,omitempty"`
	Proof        string              `json:"proof"`
}

type ClientView struct {
	ClientOptions
	ClientID                string   `json:"client_id"`
	Version                 string   `json:"version"`
	Enabled                 bool     `json:"enabled"`
	Sector                  string   `json:"sector"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	SectorOwner             string   `json:"sector_owner"`
	SectorIdentifierURI     string   `json:"sector_identifier_uri,omitempty"`
	Scopes                  []string `json:"scopes"`
	Claims                  []string `json:"claims"`
	FirstParty              bool     `json:"first_party"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	JWKS                    *keySet  `json:"jwks,omitempty"`
}

type KeyView struct {
	Kid       string     `json:"kid"`
	Alg       string     `json:"alg"`
	Active    bool       `json:"active"`
	KeepUntil *time.Time `json:"keep_until,omitempty"`
}

type ClientOverview struct {
	Clients []ClientView `json:"clients"`
	Keys    []KeyView    `json:"keys"`
}

type ClientResult struct {
	Client       ClientView `json:"client"`
	ClientSecret string     `json:"client_secret,omitempty"`
}

func (c *client) view() ClientView {
	v := ClientView{
		ClientOptions: c.ClientOptions,
		ClientID:      c.ID, Version: strconv.FormatUint(c.version, 10), Enabled: c.Enabled, Sector: c.sector,
		ClientName: c.Name, RedirectURIs: slices.Clone(c.Redirects), SectorOwner: c.Owner,
		SectorIdentifierURI: string(c.SectorURI), Scopes: slices.Clone(c.scopes), Claims: append([]string{}, c.Claims...),
		FirstParty: c.FirstParty, TokenEndpointAuthMethod: c.AuthMethod,
	}
	v.PostLogoutRedirectURIs = slices.Clone(c.PostLogoutRedirectURIs)
	if c.AuthMethod == privateJWT {
		v.JWKS = &keySet{Keys: slices.Clone(c.JWKS.Keys)}
	}
	return v
}

// AdminClients joins the caller's guarded administrator read.
func (srv *Server) AdminClients(tx *identity.Tx) (ClientOverview, error) {
	p, live, err := srv.current(tx)
	if err != nil {
		return ClientOverview{}, err
	}
	out := ClientOverview{Clients: make([]ClientView, 0, len(live)), Keys: make([]KeyView, 0, len(srv.keys.public.Keys))}
	for _, id := range live.ids() {
		out.Clients = append(out.Clients, live[id].view())
	}
	for _, j := range srv.keys.public.Keys {
		meta := KeyView{Kid: j.Kid, Alg: j.Alg, Active: j.Kid == p.Active}
		if until := p.Keys[j.Kid].KeepUntil; !until.IsZero() {
			meta.KeepUntil = &until
		}
		out.Keys = append(out.Keys, meta)
	}
	return out, nil
}

// AdminClient stages a change after the caller has verified and consumed the
// administrator's proof in tx. Audit and commit the same tx before disclosing
// the result. On any error, including an uncertain commit, discard the result.
func (srv *Server) AdminClient(ctx context.Context, tx *identity.Tx, cmd ClientCommand) (ClientResult, error) {
	p, live, err := srv.current(tx)
	if err != nil {
		return ClientResult{}, err
	}
	old := live[cmd.ClientID]
	if cmd.Action == "create" {
		if old != nil || cmd.Version != "" {
			return ClientResult{}, identity.ErrConflict
		}
	} else if old == nil || cmd.Version != strconv.FormatUint(old.version, 10) {
		return ClientResult{}, identity.ErrConflict
	}
	if (cmd.Action == "create" || cmd.Action == "edit") != (cmd.Registration != nil) {
		return ClientResult{}, identity.ErrInvalid
	}
	row := p.Clients[cmd.ClientID]
	var next client
	var secret string
	if old != nil {
		next = *old
	}
	switch cmd.Action {
	case "create", "edit":
		r := cmd.Registration
		if !r.Approved || !subset(r.Scopes, scopeNames) || strings.IndexFunc(r.ClientName, unicode.IsControl) >= 0 {
			return ClientResult{}, identity.ErrInvalid
		}
		next = client{ClientOptions: r.ClientOptions, ID: cmd.ClientID, Name: r.ClientName, Redirects: r.RedirectURIs, Owner: r.SectorOwner, SectorURI: r.SectorIdentifierURI,
			Scope: strings.Join(r.Scopes, " "), Claims: r.Claims, FirstParty: r.FirstParty, AuthMethod: r.TokenEndpointAuthMethod,
			Enabled: old == nil || old.Enabled}
		if next.AuthMethod == secretBasic {
			if r.JWKS != nil {
				return ClientResult{}, identity.ErrInvalid
			}
			if old != nil && old.AuthMethod == secretBasic {
				next.SecretHash = old.SecretHash
			} else {
				secret = identity.Random()
				next.SecretHash = digest(secret)
			}
		} else if r.JWKS != nil {
			next.JWKS = *r.JWKS
		}
		if !next.valid() || old != nil && (next.sector != old.sector || next.Owner != old.Owner || (next.AuthMethod == publicNative) != (old.AuthMethod == publicNative)) {
			return ClientResult{}, identity.ErrInvalid
		}
		if next.ResourceClientID != "" && !next.canTarget(live[next.ResourceClientID]) {
			return ClientResult{}, identity.ErrInvalid
		}
		for _, member := range live {
			if member.sector == next.sector && member.Owner != next.Owner {
				return ClientResult{}, identity.ErrInvalid
			}
		}
		row.Owner, row.Sector, row.Public = next.Owner, next.sector, next.AuthMethod == publicNative
	case "disable":
		if !next.Enabled {
			return ClientResult{}, identity.ErrInvalid
		}
		next.Enabled = false
	case "enable":
		if next.Enabled {
			return ClientResult{}, identity.ErrInvalid
		}
		next.Enabled = true
	case "rotate":
		if next.AuthMethod != secretBasic {
			return ClientResult{}, identity.ErrInvalid
		}
		secret = identity.Random()
		next.SecretHash = digest(secret)
	case "revoke":
		// Invalidate prior grants without changing the enabled state.
	default:
		return ClientResult{}, identity.ErrInvalid
	}
	if cmd.Registration != nil || cmd.Action == "enable" {
		if next.checkManifest(ctx, publicManifestTransport) != nil {
			return ClientResult{}, identity.ErrInvalid
		}
	}
	if !row.advance(cmd.Action == "revoke" || cmd.Action == "disable") {
		return ClientResult{}, identity.ErrInvalid
	}
	next.version, next.epoch = row.Version, row.Epoch
	row.Managed = &next
	p.Clients[next.ID] = row
	if err := tx.Put(policyKey, p, time.Time{}); err != nil {
		return ClientResult{}, err
	}
	return ClientResult{Client: next.view(), ClientSecret: secret}, nil
}

// Admin-supplied URLs use a direct dial. The socket hook checks the exact
// destination after resolution, including each alternative address. TLS
// verifies the original host. No proxy, redirects or pooled connections.
var publicManifestTransport = &http.Transport{
	DisableKeepAlives: true,
	DialContext: (&net.Dialer{ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
		dest, err := netip.ParseAddrPort(address)
		if err != nil || !outbound.Public(dest.Addr()) {
			return identity.ErrInvalid
		}
		return nil
	}}).DialContext,
}
