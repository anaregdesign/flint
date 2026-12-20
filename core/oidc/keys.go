package oidc

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding.Strict()

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return b64.EncodeToString(h[:])
}

func decoded(s string) ([]byte, bool) {
	data, err := b64.DecodeString(s)
	return data, err == nil && b64.EncodeToString(data) == s
}

type jwk struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Use string `json:"use,omitempty"`
	Alg string `json:"alg,omitempty"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type keySet struct {
	Keys []jwk `json:"keys"`
}

func public(kid string, k *rsa.PublicKey) jwk {
	return jwk{kid, "RSA", "sig", "RS256", b64.EncodeToString(k.N.Bytes()), b64.EncodeToString(big.NewInt(int64(k.E)).Bytes())}
}

func (j jwk) rsaKey() *rsa.PublicKey {
	n, ok := decoded(j.N)
	if !ok || len(n) < 256 || len(n) > 1024 || n[0] < 128 || n[len(n)-1]%2 == 0 ||
		j.E != "AQAB" || j.Kty != "RSA" || j.Alg != "" && j.Alg != "RS256" || j.Use != "" && j.Use != "sig" {
		return nil
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
}

type signingKeys struct {
	revision uint64
	active   string
	private  *rsa.PrivateKey
	public   keySet
}

func loadKeys(path string) (signingKeys, error) {
	var doc struct {
		Revision uint64 `json:"revision"`
		Active   string `json:"active_kid"`
		Keys     []struct {
			Kid string `json:"kid"`
			PEM string `json:"pem"`
		} `json:"keys"`
	}
	invalid := errors.New("invalid OIDC signing keys")
	if !readFile(path, &doc) || doc.Revision == 0 || len(doc.Keys) > 16 {
		return signingKeys{}, invalid
	}
	ring := signingKeys{revision: doc.Revision, active: doc.Active}
	seen := map[string]bool{}
	for _, entry := range doc.Keys {
		block, tail := pem.Decode([]byte(entry.PEM))
		if block == nil || len(bytes.TrimSpace(tail)) != 0 || !identifier.MatchString(entry.Kid) || seen[entry.Kid] {
			return signingKeys{}, invalid
		}
		var pub *rsa.PublicKey
		if entry.Kid == doc.Active {
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			k, ok := key.(*rsa.PrivateKey)
			if block.Type != "PRIVATE KEY" || err != nil || !ok || k.Validate() != nil {
				return signingKeys{}, invalid
			}
			ring.private = k
			pub = &k.PublicKey
		} else {
			key, err := x509.ParsePKIXPublicKey(block.Bytes)
			var ok bool
			pub, ok = key.(*rsa.PublicKey)
			if block.Type != "PUBLIC KEY" || err != nil || !ok {
				return signingKeys{}, invalid
			}
		}
		j := public(entry.Kid, pub)
		if j.rsaKey() == nil || seen[j.N] {
			return signingKeys{}, invalid
		}
		seen[entry.Kid], seen[j.N] = true, true
		ring.public.Keys = append(ring.public.Keys, j)
	}
	if ring.private == nil {
		return signingKeys{}, invalid
	}
	return ring, nil
}

func (ring signingKeys) sign(claims any) (string, error) {
	return ring.signAs("JWT", claims)
}

func (ring signingKeys) signAs(kind string, claims any) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": ring.active, "typ": kind})
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	input := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	h := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, ring.private, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64.EncodeToString(sig), nil
}

// Reject duplicate JOSE header parameters or assertion claims before selecting
// a key. Decode the exact registered names, ignoring unknown noncritical claims.
func jwtFields(segment string) map[string]json.RawMessage {
	b, ok := decoded(segment)
	if !ok {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return nil
	}
	out := make(map[string]json.RawMessage)
	for dec.More() {
		field, err := dec.Token()
		name, ok := field.(string)
		var value json.RawMessage
		if err != nil || !ok || out[name] != nil || dec.Decode(&value) != nil {
			return nil
		}
		out[name] = value
	}
	if _, err = dec.Token(); err != nil || dec.InputOffset() != int64(len(bytes.TrimSpace(b))) {
		return nil
	}
	return out
}

func jwtString(field json.RawMessage) string {
	var v string
	if json.Unmarshal(field, &v) != nil {
		return ""
	}
	return v
}

type assertion struct {
	header, payload map[string]json.RawMessage
	signature       []byte
	hash            [32]byte
}

func parseAssertion(token string) *assertion {
	p := strings.Split(token, ".")
	if len(p) != 3 {
		return nil
	}
	sig, ok := decoded(p[2])
	h := jwtFields(p[0])
	claims := jwtFields(p[1])
	if !ok || claims == nil || jwtString(h["alg"]) != "RS256" || h["crit"] != nil || h["b64"] != nil {
		return nil
	}
	return &assertion{h, claims, sig, sha256.Sum256([]byte(p[0] + "." + p[1]))}
}

// The client must create a new JWT ID for each request, including retries.
func (a *assertion) verify(c *client, audience string, now time.Time) (string, time.Time, bool) {
	p := a.payload
	var exp int64
	var auds []string
	jti := jwtString(p["jti"])
	if jwtString(p["iss"]) != c.ID || jwtString(p["sub"]) != c.ID || jti == "" ||
		json.Unmarshal(p["exp"], &exp) != nil || exp <= now.Unix() || exp > now.Add(5*time.Minute).Unix() ||
		(jwtString(p["aud"]) != audience && (json.Unmarshal(p["aud"], &auds) != nil || len(auds) != 1 || auds[0] != audience)) {
		return "", time.Time{}, false
	}
	for _, k := range []string{"iat", "nbf"} {
		var v *int64
		if p[k] != nil && (json.Unmarshal(p[k], &v) != nil || v == nil || *v > now.Unix()) {
			return "", time.Time{}, false
		}
	}
	for _, j := range c.JWKS.Keys {
		if jwtString(a.header["kid"]) != j.Kid && !(a.header["kid"] == nil && len(c.JWKS.Keys) == 1) {
			continue
		}
		if key := j.rsaKey(); key != nil && rsa.VerifyPKCS1v15(key, crypto.SHA256, a.hash[:], a.signature) == nil {
			return jti, time.Unix(exp, 0), true
		}
	}
	return "", time.Time{}, false
}
