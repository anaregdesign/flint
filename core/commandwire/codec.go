// Package commandwire seals Flint commands for the authenticated broker.
// It deliberately depends on neither the broker SDK nor the HTTP server.
package commandwire

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"

	"github.com/anaregdesign/flint/core/identity"
)

const MaxData = 262144

type Codec struct {
	aead                       cipher.AEAD
	issuer, history, namespace string
}

func New(key []byte, issuer, history, namespace string) (*Codec, error) {
	if len(key) != 32 || issuer == "" || history == "" || namespace == "" {
		return nil, identity.ErrInvalid
	}
	derived, err := hkdf.Key(sha256.New, key, nil, "flint.command.v1", 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(b)
	if err != nil {
		return nil, err
	}
	return &Codec{aead, issuer, history, namespace}, nil
}

func (c *Codec) scope(route, id string) []byte {
	aad, _ := json.Marshal([]string{"flint.command.v1", c.issuer, c.history, c.namespace, route, id})
	return aad
}

// Seal once per submission. Keep these exact bytes for ambiguity resolution.
func (c *Codec) Seal(v identity.Command) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil || len(b) > MaxData-c.aead.Overhead() || v.History != c.history || v.Issuer != c.issuer || v.ID == "" || v.Route() == "" {
		return nil, identity.ErrInvalid
	}
	return c.aead.Seal(nil, nil, b, c.scope(v.Route(), v.ID)), nil
}

func (c *Codec) Open(route, id string, data []byte) (identity.Command, error) {
	var v identity.Command
	if route == "" || id == "" || len(data) > MaxData {
		return v, identity.ErrInvalid
	}
	b, err := c.aead.Open(nil, nil, data, c.scope(route, id))
	if err != nil {
		return v, identity.ErrInvalid
	}
	defer clear(b)
	if json.Unmarshal(b, &v) != nil || v.History != c.history || v.Issuer != c.issuer || v.ID != id || v.Route() != route {
		return identity.Command{}, identity.ErrInvalid
	}
	canonical, err := json.Marshal(v)
	if err != nil || !bytes.Equal(canonical, b) {
		return identity.Command{}, identity.ErrInvalid
	}
	return v, nil
}
