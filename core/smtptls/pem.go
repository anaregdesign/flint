// Package smtptls validates administrator-supplied SMTP certificates at
// configuration time and again when opening a connection.
package smtptls

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"time"
)

const maxPEM = 32 << 10

// Never include parser diagnostics or uploaded data in an error.
var errInvalid = errors.New("invalid SMTP certificate or key")

// pem.Decode normally skips unrecognized text and malformed blocks. Require
// the entire input to consist of the expected blocks and whitespace.
func block(input string) (*pem.Block, string, error) {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, "-----BEGIN ") {
		return nil, "", errInvalid
	}
	b, rest := pem.Decode([]byte(input))
	if b == nil || len(b.Headers) != 0 || strings.Count(input[:len(input)-len(rest)], "-----BEGIN ") != 1 {
		return nil, "", errInvalid
	}
	return b, strings.TrimSpace(string(rest)), nil
}

func certificates(input string, now time.Time) ([]*x509.Certificate, error) {
	if input == "" || len(input) > maxPEM {
		return nil, errInvalid
	}
	var chain []*x509.Certificate
	for input != "" {
		b, rest, err := block(input)
		if err != nil || b.Type != "CERTIFICATE" {
			return nil, errInvalid
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil || now.Before(c.NotBefore) || !now.Before(c.NotAfter) || len(c.UnhandledCriticalExtensions) != 0 {
			return nil, errInvalid
		}
		chain = append(chain, c)
		input = rest
	}
	return chain, nil
}

// Roots replaces the trust pool for just this SMTP connection.
func Roots(input string, now time.Time) (*x509.CertPool, error) {
	certs, err := certificates(input, now)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	for _, c := range certs {
		if !c.BasicConstraintsValid || !c.IsCA || c.KeyUsage != 0 && c.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, errInvalid
		}
		pool.AddCert(c)
	}
	return pool, nil
}

// Client accepts a leaf followed by its optional issuers and one matching
// unencrypted key. The relay decides which client issuers it trusts.
func Client(certPEM, keyPEM string, now time.Time) (tls.Certificate, error) {
	if len(keyPEM) > maxPEM {
		return tls.Certificate{}, errInvalid
	}
	key, rest, err := block(keyPEM)
	if err != nil || rest != "" || (key.Type != "PRIVATE KEY" && key.Type != "EC PRIVATE KEY" && key.Type != "RSA PRIVATE KEY") {
		return tls.Certificate{}, errInvalid
	}
	chain, err := certificates(certPEM, now)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf := chain[0]
	if leaf.IsCA || leaf.KeyUsage != 0 && leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		(len(leaf.ExtKeyUsage)+len(leaf.UnknownExtKeyUsage) > 0 &&
			!slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageClientAuth) &&
			!slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny)) {
		return tls.Certificate{}, errInvalid
	}
	for i, issuer := range chain[1:] {
		if !bytes.Equal(chain[i].RawIssuer, issuer.RawSubject) || chain[i].CheckSignatureFrom(issuer) != nil {
			return tls.Certificate{}, errInvalid
		}
	}
	pair, err := tls.X509KeyPair([]byte(strings.TrimSpace(certPEM)), []byte(strings.TrimSpace(keyPEM)))
	if err != nil || len(pair.Certificate) != len(chain) {
		return tls.Certificate{}, errInvalid
	}
	return pair, nil
}
