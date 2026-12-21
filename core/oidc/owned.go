package oidc

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/anaregdesign/flint/core/identity"
)

// OwnClientRegistration is a closed set. No operator permissions, keys or
// ownership identifiers may enter through the self-service interface.
type OwnClientRegistration struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type OwnClientCommand struct {
	Action       string                 `json:"action"`
	ClientID     string                 `json:"client_id,omitempty"`
	Version      string                 `json:"version,omitempty"`
	Registration *OwnClientRegistration `json:"registration,omitempty"`
	Proof        string                 `json:"proof"`
}

// OwnClients uses the internal account ID from the guarded session.
func (srv *Server) OwnClients(tx *identity.Tx, accountID string) ([]ClientView, error) {
	if err := tx.RequireActiveAccount(accountID); err != nil {
		return nil, err
	}
	_, live, err := srv.current(tx)
	if err != nil {
		return nil, err
	}
	views := []ClientView{}
	for _, id := range live.ids() {
		if c := live[id]; c.selfOwner == accountID {
			views = append(views, c.view())
		}
	}
	return views, nil
}

// OwnClient stages one change for the authenticated account. The caller must
// consume the session-bound proof and audit in tx. Discard the entire result
// unless the commit is confirmed.
func (srv *Server) OwnClient(tx *identity.Tx, accountID string, cmd OwnClientCommand) (ClientResult, error) {
	if err := tx.RequireActiveAccount(accountID); err != nil {
		return ClientResult{}, err
	}
	p, live, err := srv.current(tx)
	if err != nil {
		return ClientResult{}, err
	}
	if cmd.Action == "create" {
		if cmd.ClientID != "" || cmd.Version != "" || cmd.Registration == nil {
			return ClientResult{}, identity.ErrInvalid
		}
		id, secret := identity.Random(), identity.Random()
		if live[id] != nil {
			return ClientResult{}, identity.ErrConflict
		}
		next := client{ID: id, selfOwner: accountID, Enabled: true, AuthMethod: secretBasic,
			SecretHash: digest(secret), Name: cmd.Registration.ClientName,
			Redirects: cmd.Registration.RedirectURIs, Scope: "openid", Claims: []string{}}
		if !next.valid() || !srv.validOwned(&next) {
			return ClientResult{}, identity.ErrInvalid
		}
		return p.saveClient(tx, next, secret, false)
	}

	if cmd.Registration != nil || cmd.ClientID == "" || cmd.Version == "" ||
		cmd.Action != "rotate" && cmd.Action != "disable" && cmd.Action != "revoke" {
		return ClientResult{}, identity.ErrInvalid
	}
	c := live[cmd.ClientID]
	if c == nil || c.selfOwner != accountID {
		return ClientResult{}, identity.ErrUnauthorized
	}
	if cmd.Version != strconv.FormatUint(c.version, 10) {
		return ClientResult{}, identity.ErrConflict
	}
	if cmd.Action == "rotate" && !c.Enabled {
		return ClientResult{}, identity.ErrInvalid
	}
	return p.action(tx, *c, cmd.Action)
}

// Check the constrained profile both on creation and when loading stored
// policy. Exact HTTPS redirects are compared as strings and never fetched.
func (srv *Server) validOwned(c *client) bool {
	if c.selfOwner == "" || c.Owner != "" || c.AuthMethod != secretBasic || c.Scope != "openid" ||
		len(c.Claims) != 0 || c.FirstParty || c.AllowRefresh || c.CheckRecovery || c.ResourceClientID != "" ||
		c.EventsURI != "" || c.ManagementURI != "" || c.SupportURI != "" || c.BackchannelLogoutURI != "" ||
		len(c.PostLogoutRedirectURIs) != 0 || len(c.Redirects) != 1 || len(c.Name) > 80 ||
		!utf8.ValidString(c.Name) || strings.TrimSpace(c.Name) != c.Name {
		return false
	}
	for _, r := range c.Name {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return false
		}
	}
	raw := c.Redirects[0]
	host := approvedHost(raw, true)
	issuer, err := url.Parse(srv.s.Issuer)
	if err != nil || host == "" || strings.EqualFold(issuer.Hostname(), host) ||
		len(raw) > 512 || strings.ContainsAny(raw, "?*") {
		return false
	}
	// approvedHost already excludes IPv6. Exclude numeric final labels,
	// including browser interpretations of shortened or hex IPv4 hosts.
	last := host[strings.LastIndexByte(host, '.')+1:]
	if strings.HasPrefix(last, "0x") {
		return strings.Trim(last[2:], "0123456789abcdef") != ""
	}
	return strings.Trim(last, "0123456789") != ""
}

// Count disabled registrations as well. Leave room for operator-managed
// clients and future revocations even at the self-service admission limit.
func (p *policy) checkCapacity(owner string) error {
	var owned, total int
	for _, row := range p.Clients {
		if row.SelfOwner != "" {
			total++
			if row.SelfOwner == owner {
				owned++
			}
		}
	}
	if owned > 5 || total > 64 {
		return identity.ErrLimited
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > 128<<10 {
		return identity.ErrLimited
	}
	return nil
}

// The account status transaction guards the policy even when no matching
// clients exist. A concurrent registration must conflict with that write.
func (srv *Server) disableOwnedClients(tx *identity.Tx, accountID string) error {
	if accountID == "" {
		return identity.ErrInvalid
	}
	p, live, err := srv.current(tx)
	if err != nil {
		return err
	}
	changed := false
	for id, c := range live {
		if c.selfOwner != accountID || !c.Enabled {
			continue
		}
		row := p.Clients[id]
		if !row.advance(true) {
			return identity.ErrInvalid
		}
		row.Managed.Enabled = false
		p.Clients[id] = row
		changed = true
	}
	if !changed {
		return nil
	}
	return tx.Put(policyKey, p, time.Time{})
}
