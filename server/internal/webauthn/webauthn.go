// Package webauthn adapts the WebAuthn implementation to Flint's account model.
package webauthn

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
)

type Authenticator struct{ rp *wa.WebAuthn }

func New(issuer, name string, ttl time.Duration) (*Authenticator, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return nil, err
	}
	t := wa.TimeoutConfig{Enforce: true, Timeout: ttl, TimeoutUVD: ttl}
	rp, err := wa.New(&wa.Config{RPID: u.Hostname(), RPDisplayName: name, RPOrigins: []string{issuer},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired},
		Timeouts:               wa.TimeoutsConfig{Login: t, Registration: t}})
	if err != nil {
		return nil, err
	}
	return &Authenticator{rp}, nil
}

type user struct {
	a    *identity.Account
	keys []wa.Credential
}

func (u user) WebAuthnID() []byte                   { return []byte(u.a.ID) }
func (u user) WebAuthnName() string                 { return u.a.Email }
func (u user) WebAuthnDisplayName() string          { return u.a.Email }
func (u user) WebAuthnCredentials() []wa.Credential { return u.keys }
func load(a *identity.Account) (user, error) {
	u := user{a: a}
	if a != nil {
		for _, item := range a.Keys {
			var c wa.Credential
			if json.Unmarshal(item.Data, &c) != nil || base64.RawURLEncoding.EncodeToString(c.ID) != item.ID {
				return u, identity.ErrUnavailable
			}
			u.keys = append(u.keys, c)
		}
	}
	return u, nil
}

func (a *Authenticator) Begin(mode string, account *identity.Account, displayName string) (json.RawMessage, json.RawMessage, error) {
	u, err := load(account)
	if err != nil {
		return nil, nil, err
	}
	var state *wa.SessionData
	var options any
	switch mode {
	case "login", "reauth":
		var req *protocol.CredentialAssertion
		if mode == "login" {
			req, state, err = a.rp.BeginDiscoverableLogin(wa.WithUserVerification(protocol.VerificationRequired))
		} else {
			req, state, err = a.rp.BeginLogin(u, wa.WithUserVerification(protocol.VerificationRequired))
		}
		if err != nil {
			return nil, nil, err
		}
		options = req.Response
	default:
		var req *protocol.CredentialCreation
		req, state, err = a.rp.BeginRegistration(u,
			wa.WithRegistrationRelyingPartyName(displayName),
			wa.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
			wa.WithExclusions(wa.Credentials(u.keys).CredentialDescriptors()))
		if err != nil {
			return nil, nil, err
		}
		options = req.Response
	}
	opts, err := json.Marshal(options)
	if err != nil {
		return nil, nil, err
	}
	data, err := json.Marshal(state)
	return opts, data, err
}
func (a *Authenticator) UserHandle(response json.RawMessage) (string, error) {
	p, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil || len(p.Response.UserHandle) == 0 || len(p.Response.UserHandle) > 64 {
		return "", identity.ErrUnauthorized
	}
	return string(p.Response.UserHandle), nil
}
func (a *Authenticator) Finish(mode string, account *identity.Account, data, response json.RawMessage) (identity.Credential, error) {
	var out identity.Credential
	var state wa.SessionData
	if json.Unmarshal(data, &state) != nil {
		return out, identity.ErrUnavailable
	}
	u, err := load(account)
	if err != nil {
		return out, err
	}
	var c *wa.Credential
	switch mode {
	case "login", "reauth":
		p, e := protocol.ParseCredentialRequestResponseBytes(response)
		if e != nil {
			return out, identity.ErrUnauthorized
		}
		if mode == "login" {
			_, c, err = a.rp.ValidatePasskeyLogin(func(_, handle []byte) (wa.User, error) {
				if string(handle) != account.ID {
					return nil, identity.ErrUnauthorized
				}
				return u, nil
			}, state, p)
		} else {
			c, err = a.rp.ValidateLogin(u, state, p)
		}
	default:
		p, e := protocol.ParseCredentialCreationResponseBytes(response)
		if e != nil {
			return out, identity.ErrUnauthorized
		}
		c, err = a.rp.CreateCredential(u, state, p)
	}
	if err != nil || c == nil || c.Authenticator.CloneWarning || !c.Flags.UserVerified || !c.Flags.UserPresent {
		return out, identity.ErrUnauthorized
	}
	// Attestation evidence is verified at registration and is not part of Flint's profile.
	c.Attestation = wa.CredentialAttestation{}
	out.ID = base64.RawURLEncoding.EncodeToString(c.ID)
	out.Data, err = json.Marshal(c)
	return out, err
}
