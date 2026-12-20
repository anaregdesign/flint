package identity

import (
	"encoding/json"
	"math"
	"slices"
)

// Connection uses the original consent key. A disconnected record must
// survive so a new grant cannot revive a previously issued token.
type Connection struct {
	Connected                          bool
	GrantGeneration, ConsentGeneration uint64
	Claims                             []string
}

// ConnectionGeneration is the snapshot on paused consent, codes and tokens.
// Zero is reserved for records issued before connections were tracked.
type ConnectionGeneration struct {
	Grant, Consent uint64
}

func (c Connection) Generation() ConnectionGeneration {
	return ConnectionGeneration{c.GrantGeneration, c.ConsentGeneration}
}

func (c Connection) NeedsApproval(claims []string) bool {
	if !c.Connected && c.GrantGeneration > 1 {
		return true
	}
	for _, claim := range claims {
		if !slices.Contains(c.Claims, claim) {
			return true
		}
	}
	return false
}

func (t *Tx) Connection(account, client string) (Connection, error) {
	var raw json.RawMessage
	found, err := t.Get(Key("consent", account, client), &raw)
	if err != nil {
		return Connection{}, err
	}
	if !found {
		return Connection{GrantGeneration: 1, ConsentGeneration: 1}, nil
	}
	// A legacy array recorded approval before exchange. It provides no
	// evidence of a connection and cannot authorize automatic reuse.
	if len(raw) > 0 && raw[0] == '[' {
		return Connection{GrantGeneration: 2, ConsentGeneration: 1}, nil
	}
	var c Connection
	if json.Unmarshal(raw, &c) != nil || c.GrantGeneration == 0 || c.ConsentGeneration == 0 ||
		!c.Connected && (len(c.Claims) != 0 || c.GrantGeneration == 1) {
		return Connection{}, ErrUnavailable
	}
	c.Claims = WithoutRetiredClaim(c.Claims)
	if c.Claims == nil {
		c.Claims = []string{}
	}
	return c, nil
}

// Connect prepares a write in the same transaction as code redemption.
func (t *Tx) Connect(account, client string, generation ConnectionGeneration, claims []string, confirmed bool) error {
	c, err := t.Connection(account, client)
	if err != nil {
		return err
	}
	if generation != c.Generation() || !confirmed && c.NeedsApproval(claims) {
		return ErrUnauthorized
	}
	c.Connected = true
	for _, claim := range claims {
		if !slices.Contains(c.Claims, claim) {
			c.Claims = append(c.Claims, claim)
		}
	}
	return t.writeConnection(account, client, c, true)
}

// WithdrawConsent leaves the connection eligible for identifier-only use.
// The caller guards the user or administrator and records the audit event.
func (t *Tx) WithdrawConsent(account, client string) error {
	return t.withdrawClaims(account, client, nil)
}

func (t *Tx) withdrawClaims(account, client string, claims []string) error {
	c, err := t.Connection(account, client)
	if err != nil {
		return err
	}
	if !c.Connected || len(c.Claims) == 0 || c.ConsentGeneration == math.MaxUint64 {
		return ErrInvalid
	}
	if claims == nil {
		c.Claims = nil
	} else {
		if len(claims) == 0 {
			return ErrInvalid
		}
		for _, claim := range claims {
			i := slices.Index(c.Claims, claim)
			if i < 0 {
				return ErrInvalid
			}
			c.Claims = slices.Delete(c.Claims, i, i+1)
		}
	}
	c.ConsentGeneration++
	if err := t.ClientEvent(account, client, "consent.withdrawn"); err != nil {
		return err
	}
	return t.writeConnection(account, client, c, false)
}

func (t *Tx) Disconnect(raw, proof, client string) error {
	_, account, err := t.s.authorizeEdit(t, raw, proof)
	if err != nil {
		return err
	}
	c, err := t.Connection(account.ID, client)
	if err != nil {
		return err
	}
	if !c.Connected || c.GrantGeneration == math.MaxUint64 || c.ConsentGeneration == math.MaxUint64 {
		return ErrInvalid
	}
	c.Connected = false
	c.Claims = nil
	c.GrantGeneration++
	c.ConsentGeneration++
	if err = t.writeConnection(account.ID, client, c, false); err != nil {
		return err
	}
	if err := t.ClientEvent(account.ID, client, "connection.disconnected"); err != nil {
		return err
	}
	return t.Audit(account.ID, account.ID, "disconnect")
}
