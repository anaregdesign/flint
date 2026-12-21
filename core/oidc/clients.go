package oidc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	privateJWT   = "private_key_jwt"
	secretBasic  = "client_secret_basic"
	publicNative = "none"
)

var (
	identifier = regexp.MustCompile(`^[a-zA-Z0-9._~-]{1,128}$`)
	dnsLabel   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	scopeNames = []string{"openid", "email", "profile"}
	claimNames = []string{"email", "email_verified", "nickname", "picture", "locale", "zoneinfo"}
	errClients = errors.New("invalid OIDC client registry")
)

// A supplied subject type must be a nonempty string.
type optionalString string

func (s *optionalString) UnmarshalJSON(raw []byte) error {
	var value string
	if json.Unmarshal(raw, &value) != nil || value == "" {
		return errClients
	}
	*s = optionalString(value)
	return nil
}

type client struct {
	ClientOptions
	ID          string         `json:"client_id"`
	Name        string         `json:"client_name"`
	Redirects   []string       `json:"redirect_uris"`
	SubjectType optionalString `json:"subject_type,omitempty"`
	Owner       string         `json:"owner,omitempty"`
	Scope       string         `json:"scope"`
	Claims      []string       `json:"claims"`
	FirstParty  bool           `json:"first_party"`
	AuthMethod  string         `json:"token_endpoint_auth_method"`
	SecretHash  string         `json:"client_secret_sha256,omitempty"`
	JWKS        keySet         `json:"jwks,omitempty"`
	Enabled     bool           `json:"enabled"`
	selfOwner   string         // projected from the guarded approval, never supplied by file or API
	scopes      []string
	version     uint64
	epoch       uint64
}

type clientFile struct {
	Revision uint64    `json:"revision"`
	Clients  []*client `json:"clients"`
}

func readFile(path string, out any) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		return false
	}
	return StrictJSON(raw, out)
}

// StrictJSON decodes a single UTF-8 JSON value, rejecting unknown struct
// fields and duplicate keys including case-insensitive aliases.
func StrictJSON(raw []byte, out any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return utf8.Valid(raw) && dec.Decode(out) == nil && dec.Decode(new(any)) == io.EOF &&
		uniqueFields(json.NewDecoder(bytes.NewReader(raw)))
}

// encoding/json accepts repeated fields and matches struct names without
// regard to case. Reject ambiguous policy files and consent decisions.
func uniqueFields(dec *json.Decoder) bool {
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	if tok != json.Delim('{') && tok != json.Delim('[') {
		return true
	}
	names := make(map[string]bool)
	for dec.More() {
		if tok == json.Delim('{') {
			key, err := dec.Token()
			name, ok := key.(string)
			folded := strings.ToLower(strings.ToUpper(name))
			if err != nil || !ok || names[folded] {
				return false
			}
			names[folded] = true
		}
		if !uniqueFields(dec) {
			return false
		}
	}
	_, err = dec.Token()
	return err == nil
}

func readClients(path string) (clientFile, error) {
	var f clientFile
	if !readFile(path, &f) || f.Revision == 0 || f.Clients == nil {
		return f, errClients
	}
	seen := map[string]bool{}
	for _, c := range f.Clients {
		if c == nil || !c.valid() || seen[c.ID] {
			return f, errClients
		}
		seen[c.ID] = true
	}
	return f, nil
}

func claimScope(claim string) string {
	switch claim {
	case "email", "email_verified":
		return "email"
	case "nickname", "picture", "locale", "zoneinfo":
		return "profile"
	default:
		return ""
	}
}

func subset(values, allowed []string) bool {
	for _, s := range values {
		if !slices.Contains(allowed, s) {
			return false
		}
	}
	return true
}

func (c *client) valid() bool {
	c.scopes = strings.Split(c.Scope, " ")
	if c.selfOwner == "" && !identifier.MatchString(c.Owner) {
		return false
	}
	if !c.validOptions() || !identifier.MatchString(c.ID) || strings.TrimSpace(c.Name) == "" ||
		c.SubjectType != "" && c.SubjectType != "public" || len(c.Redirects) == 0 ||
		!slices.Contains(c.scopes, "openid") || !subset(c.scopes, scopeNames) || !subset(c.Claims, claimNames) {
		return false
	}
	for _, claim := range c.Claims {
		if !slices.Contains(c.scopes, claimScope(claim)) {
			return false
		}
	}
	for _, target := range c.Redirects {
		if approvedHost(target, true) == "" {
			return false
		}
	}
	switch c.AuthMethod {
	case publicNative:
		// Only platform-claimed HTTPS links are supported. The native
		// application cannot keep a client secret or inspect tokens.
		return c.SecretHash == "" && len(c.JWKS.Keys) == 0 && !c.CheckRecovery
	case secretBasic:
		b, ok := decoded(c.SecretHash)
		return ok && len(b) == 32 && len(c.JWKS.Keys) == 0
	case privateJWT:
		if c.SecretHash != "" || len(c.JWKS.Keys) == 0 {
			return false
		}
		seen := map[string]bool{}
		for _, j := range c.JWKS.Keys {
			if !identifier.MatchString(j.Kid) || seen[j.Kid] || j.rsaKey() == nil {
				return false
			}
			seen[j.Kid] = true
		}
		return true
	}
	return false
}

// ClientOptions are optional for file and administrator registrations alike.
type ClientOptions struct {
	ManagementURI          string   `json:"management_uri,omitempty"`
	SupportURI             string   `json:"support_uri,omitempty"`
	EventsURI              string   `json:"events_uri,omitempty"`
	BackchannelLogoutURI   string   `json:"backchannel_logout_uri,omitempty"`
	PostLogoutRedirectURIs []string `json:"post_logout_redirect_uris,omitempty"`
	ResourceClientID       string   `json:"resource_client_id,omitempty"`
	AllowRefresh           bool     `json:"allow_refresh,omitempty"`
	CheckRecovery          bool     `json:"check_recovery,omitempty"`
}

func (c *client) validOptions() bool {
	for _, u := range []string{c.ManagementURI, c.SupportURI, c.EventsURI, c.BackchannelLogoutURI} {
		if u != "" && approvedHost(u, false) == "" {
			return false
		}
	}
	for _, u := range c.PostLogoutRedirectURIs {
		if approvedHost(u, true) == "" {
			return false
		}
	}
	if c.ResourceClientID != "" && (!identifier.MatchString(c.ResourceClientID) || c.ResourceClientID == "." || c.ResourceClientID == "..") {
		return false
	}
	return !c.CheckRecovery || c.FirstParty
}

func (c *client) permits(scopes []string) bool {
	for i, scope := range scopes {
		if slices.Contains(scopes[:i], scope) {
			return false
		}
		switch scope {
		case "offline_access":
			if !c.AllowRefresh {
				return false
			}
		case "api":
			if c.ResourceClientID == "" {
				return false
			}
		default:
			if !slices.Contains(c.scopes, scope) {
				return false
			}
		}
	}
	return slices.Contains(scopes, "openid")
}

// Operators register HTTPS URLs using ASCII DNS names (A-labels for IDNs).
// Registration retains the exact redirect, including path, query, case and port.
func approvedHost(raw string, callback bool) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || strings.ContainsAny(raw, "#\\ \r\n\t") ||
		strings.HasSuffix(u.Host, ":") || len(raw) > 2048 {
		return ""
	}
	if u.Port() != "" {
		p, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || p == 0 {
			return ""
		}
	}
	if strings.IndexFunc(u.Hostname(), func(r rune) bool { return r > 127 }) >= 0 {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return ""
		}
	}
	if callback {
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil || q.Has("code") || q.Has("state") || q.Has("error") || q.Has("iss") {
			return ""
		}
	}
	return host
}
