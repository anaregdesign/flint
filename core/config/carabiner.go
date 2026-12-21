package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"
)

// ValidOrigin permits HTTPS authorities only. A product cannot override the
// listener, supply a path prefix, or select a plaintext loopback transport.
func ValidOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil &&
		"https://"+u.Host == origin && !strings.ContainsAny(origin, "?#\\ \t\n\r") &&
		!strings.HasSuffix(u.Host, ":") && ValidPort(u.Port(), true)
}

// ClientIdentity holds a validated snapshot. A worker compares URI SANs on
// these exact credentials before either transport is used.
type ClientIdentity struct {
	config *tls.Config
	uri    string
}

func (id ClientIdentity) URI() string { return id.uri }
func (id ClientIdentity) TLS() *tls.Config {
	if id.config == nil {
		return nil
	}
	return id.config.Clone()
}

func LoadClientIdentity(caFile, certFile, keyFile string) (ClientIdentity, error) {
	roots := x509.NewCertPool()
	raw, err := os.ReadFile(caFile)
	if err != nil || !roots.AppendCertsFromPEM(raw) {
		return ClientIdentity{}, errors.New("invalid Carabiner CA bundle")
	}
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	now := time.Now()
	if err != nil || pair.Leaf == nil || len(pair.Leaf.URIs) != 1 || now.Before(pair.Leaf.NotBefore) || !now.Before(pair.Leaf.NotAfter) {
		return ClientIdentity{}, errors.New("invalid Carabiner client certificate or key")
	}
	uri := pair.Leaf.URIs[0]
	if uri == nil || !uri.IsAbs() || uri.Hostname() == "" || uri.User != nil || uri.ForceQuery || uri.RawQuery != "" || uri.Fragment != "" || strings.ContainsAny(uri.Host+uri.Path, "*") {
		return ClientIdentity{}, errors.New("invalid Carabiner client URI SAN")
	}
	return ClientIdentity{uri: uri.String(), config: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}}}, nil
}
